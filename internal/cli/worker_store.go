package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const shadowWorkspaceName = "shadow"
const shadowPolicyRevision = "shadow-v1"

type postgresWorker struct {
	store  store.Store
	github *github.Client
}

func githubClientFromEnv(maxPatchBytes int64) (*github.Client, error) {
	baseURL := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_API_URL"))
	if baseURL == "" {
		baseURL = github.DefaultAPIBaseURL
	}
	if appID := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_APP_ID")); appID != "" {
		keyPEM := os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY")
		if keyPEM == "" {
			keyFile := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE"))
			if keyFile == "" {
				return nil, errors.New("DIFFOTTER_GITHUB_APP_PRIVATE_KEY or DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE is required when DIFFOTTER_GITHUB_APP_ID is set")
			}
			data, err := os.ReadFile(keyFile)
			if err != nil {
				return nil, fmt.Errorf("read GitHub App private key file: %w", err)
			}
			keyPEM = string(data)
		}
		key, err := github.ParseAppPrivateKey([]byte(keyPEM))
		if err != nil {
			return nil, err
		}
		source := &github.AppTokenSource{BaseURL: baseURL, AppID: appID, PrivateKey: key}
		return &github.Client{BaseURL: baseURL, Token: source.Token, MaxPatchBytes: maxPatchBytes}, nil
	}
	if token := os.Getenv("DIFFOTTER_GITHUB_TOKEN"); token != "" {
		return &github.Client{
			BaseURL:       baseURL,
			MaxPatchBytes: maxPatchBytes,
			Token: func(context.Context, int64) (string, error) {
				return token, nil
			},
		}, nil
	}
	return nil, nil
}

func (w *postgresWorker) ensureWorkspace(ctx context.Context) (*store.Workspace, error) {
	workspaces, err := w.store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	for _, ws := range workspaces {
		if ws.Name == shadowWorkspaceName {
			return ws, nil
		}
	}
	ws := &store.Workspace{Name: shadowWorkspaceName}
	if err := w.store.CreateWorkspace(ctx, ws); err != nil {
		return nil, err
	}
	return ws, nil
}

func (w *postgresWorker) ensureRepository(ctx context.Context, installationID int64, repo github.Repository, selection string) (*store.Repository, error) {
	providerID := store.ID(strconv.FormatInt(repo.ID, 10))
	found, err := w.store.GetRepositoryByProvider(ctx, installationID, providerID)
	if err == nil {
		return found, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	owner, name, _ := strings.Cut(repo.FullName, "/")
	if selection == "" {
		selection = "selected"
	}
	r := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      installationID,
		ProviderRepository:  providerID,
		Owner:               owner,
		Name:                name,
		FullName:            repo.FullName,
		RepositorySelection: selection,
	}
	if err := w.store.CreateRepository(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (w *postgresWorker) applyReview(ctx context.Context, delivery *github.Delivery, plan *github.Plan) (store.ID, store.ID, string, error) {
	event := plan.PullRequest
	repo, err := w.ensureRepository(ctx, event.InstallationID, event.Repository, "selected")
	if err != nil {
		return "", "", "", fmt.Errorf("ensure repository: %w", err)
	}
	existing, err := w.store.ListSnapshots(ctx, repo.ID)
	if err != nil {
		return "", "", "", fmt.Errorf("list snapshots: %w", err)
	}
	var snap *store.Snapshot
	for _, s := range existing {
		if s.PullRequestNumber == int64(event.PullRequest.Number) && s.Base == event.PullRequest.BaseSHA && s.Head == event.PullRequest.HeadSHA {
			snap = s
			break
		}
	}

	var fetchedPatch []byte
	var fetchErr error
	if w.github != nil {
		owner, name, _ := strings.Cut(event.Repository.FullName, "/")
		pull, fetchPullErr := w.github.FetchPull(ctx, event.InstallationID, owner, name, event.PullRequest.Number)
		switch {
		case fetchPullErr != nil:
			fetchErr = fetchPullErr
		case pull.HeadSHA != event.PullRequest.HeadSHA:
			return "", "", " stale=true", nil
		case pull.State != "open":
			return "", "", " current=" + pull.State, nil
		case pull.Draft:
			return "", "", " current=draft", nil
		default:
			fetchedPatch, fetchErr = w.github.FetchPullPatch(ctx, event.InstallationID, owner, name, event.PullRequest.Number)
		}
	}

	isNew := snap == nil
	if isNew {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.PullRequest.Number),
			Mode:              snapshot.ModeBase,
			Base:              event.PullRequest.BaseSHA,
			Head:              event.PullRequest.HeadSHA,
		}
		if fetchedPatch != nil {
			sum := sha256.Sum256(fetchedPatch)
			snap.Patch = fetchedPatch
			snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
			snap.Complete = true
		} else {
			sum := sha256.Sum256(delivery.Body)
			snap.PatchDigest = "delivery-sha256:" + hex.EncodeToString(sum[:])
			reason := "patch not fetched in shadow mode"
			if fetchErr != nil {
				reason = "patch not fetched: " + fetchErr.Error()
			}
			snap.IncompleteReasons = []string{reason}
		}
		if err := w.store.CreateSnapshot(ctx, snap); err != nil {
			return "", "", "", fmt.Errorf("create snapshot: %w", err)
		}
		for _, s := range existing {
			if s.PullRequestNumber != int64(event.PullRequest.Number) {
				continue
			}
			if err := w.supersedePending(ctx, s.ID); err != nil {
				return "", "", "", err
			}
		}
	} else if fetchedPatch != nil && !snap.Complete {
		sum := sha256.Sum256(fetchedPatch)
		snap.Patch = fetchedPatch
		snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
		snap.Complete = true
		snap.IncompleteReasons = nil
		if err := w.store.UpdateSnapshot(ctx, snap); err != nil {
			return "", "", "", fmt.Errorf("update snapshot: %w", err)
		}
	}
	run, err := w.ensureRun(ctx, snap, isNew)
	if err != nil {
		return "", "", "", err
	}
	return snap.ID, run.ID, "", nil
}

func (w *postgresWorker) ensureRun(ctx context.Context, snap *store.Snapshot, isNew bool) (*store.Run, error) {
	if !isNew {
		runs, err := w.store.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			return nil, fmt.Errorf("list runs: %w", err)
		}
		if len(runs) > 0 {
			return runs[len(runs)-1], nil
		}
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: shadowPolicyRevision,
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := w.store.CreateRun(ctx, run); err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}
	return run, nil
}

func (w *postgresWorker) supersedePending(ctx context.Context, snapshotID store.ID) error {
	runs, err := w.store.ListRunsBySnapshot(ctx, snapshotID)
	if err != nil {
		return fmt.Errorf("list runs: %w", err)
	}
	for _, r := range runs {
		if r.State != review.StatePending {
			continue
		}
		if err := w.store.UpdateRunState(ctx, r.ID, review.StateSuperseded, review.VerdictUnknown); err != nil {
			return fmt.Errorf("supersede run %s: %w", r.ID, err)
		}
	}
	return nil
}

func (w *postgresWorker) applyInstallation(ctx context.Context, plan *github.Plan) (int, error) {
	event := plan.Installation
	for _, repo := range event.Repositories {
		if _, err := w.ensureRepository(ctx, event.InstallationID, repo, event.RepositorySelection); err != nil {
			return 0, fmt.Errorf("ensure repository: %w", err)
		}
	}
	return len(event.Repositories), nil
}

func (w *postgresWorker) applyCancel(ctx context.Context, plan *github.Plan) (int, error) {
	event := plan.Installation
	canceled := 0
	for _, repo := range event.Repositories {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		found, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return canceled, fmt.Errorf("get repository: %w", err)
		}
		snapshots, err := w.store.ListSnapshots(ctx, found.ID)
		if err != nil {
			return canceled, fmt.Errorf("list snapshots: %w", err)
		}
		for _, s := range snapshots {
			runs, err := w.store.ListRunsBySnapshot(ctx, s.ID)
			if err != nil {
				return canceled, fmt.Errorf("list runs: %w", err)
			}
			for _, r := range runs {
				if r.State != review.StatePending {
					continue
				}
				if err := w.store.UpdateRunState(ctx, r.ID, review.StateCanceled, review.VerdictUnknown); err != nil {
					return canceled, fmt.Errorf("cancel run %s: %w", r.ID, err)
				}
				canceled++
			}
		}
	}
	return canceled, nil
}
