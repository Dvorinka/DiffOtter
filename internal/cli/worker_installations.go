package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// applyInstallation reconciles an installation and its repositories from an
// authoritative created/modified/unsuspend event. A selected installation
// deactivates repositories removed from the selection and cancels their
// pending runs; an all-selection installation does not deactivate unknown
// repositories because the event does not list them.
func (w *postgresWorker) applyInstallation(ctx context.Context, deliveryID string, plan *forge.Plan) (int, error) {
	event := plan.Installation
	now := time.Now().UTC()
	existing, getErr := w.store.GetInstallation(ctx, event.InstallationID)
	installation := &store.Installation{
		ID:                  event.InstallationID,
		AccountLogin:        firstNonEmpty(event.AccountLogin, existingAccount(existing)),
		AccountType:         firstNonEmpty(event.AccountType, existingType(existing)),
		RepositorySelection: event.RepositorySelection,
		Permissions:         clonePermissions(event.Permissions),
		AccessState:         store.InstallationActive,
	}
	switch {
	case getErr == nil:
		installation.CreatedAt = existing.CreatedAt
		if event.RepositorySelection != "" {
			installation.RepositorySelection = event.RepositorySelection
		} else {
			installation.RepositorySelection = existing.RepositorySelection
		}
		if len(event.Permissions) > 0 {
			installation.Permissions = clonePermissions(event.Permissions)
		} else {
			installation.Permissions = clonePermissions(existing.Permissions)
		}
	case errors.Is(getErr, store.ErrNotFound):
		// New installation: account login falls back to "unknown" only if
		// the event omitted it.
	default:
		return 0, fmt.Errorf("get installation: %w", getErr)
	}
	if installation.RepositorySelection == "" {
		installation.RepositorySelection = "selected"
	}
	if installation.AccountLogin == "" {
		installation.AccountLogin = "unknown"
	}

	keep := make(map[store.ID]struct{}, len(event.Repositories))
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return 0, fmt.Errorf("ensure workspace: %w", err)
	}
	for _, repo := range event.Repositories {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		owner, name, _ := strings.Cut(repo.FullName, "/")
		record := &store.Repository{
			WorkspaceID:         ws.ID,
			InstallationID:      event.InstallationID,
			ProviderRepository:  providerID,
			Owner:               owner,
			Name:                name,
			FullName:            repo.FullName,
			RepositorySelection: installation.RepositorySelection,
			AccessState:         store.RepositoryActive,
			LastEventAt:         &now,
			LastEventAction:     event.Action,
			LastEventDeliveryID: deliveryID,
			LastError:           "",
		}
		if prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID); err == nil {
			record.ID = prior.ID
			record.WorkspaceID = prior.WorkspaceID
			record.LastSuccessAt = prior.LastSuccessAt
			record.PublishEnabled = prior.PublishEnabled && prior.AccessState == store.RepositoryActive
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, fmt.Errorf("get repository: %w", err)
		}
		if _, err := w.store.UpsertRepository(ctx, record); err != nil {
			return 0, fmt.Errorf("upsert repository: %w", err)
		}
		keep[providerID] = struct{}{}
	}
	if installation.RepositorySelection == "selected" {
		if _, err := w.store.DeactivateRepositories(ctx, event.InstallationID, keep, event.Action, deliveryID); err != nil {
			return 0, fmt.Errorf("deactivate repositories: %w", err)
		}
	} else if event.Action == "unsuspend" && len(event.Repositories) == 0 {
		// An all-selection unsuspend with no repository list reactivates the
		// installation's repositories; canceled runs are not resurrected.
		repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
		if err != nil {
			return 0, fmt.Errorf("list repositories: %w", err)
		}
		for _, repo := range repos {
			repo.AccessState = store.RepositoryActive
			repo.LastEventAt = &now
			repo.LastEventAction = event.Action
			repo.LastEventDeliveryID = deliveryID
			repo.LastError = ""
			if _, err := w.store.UpsertRepository(ctx, repo); err != nil {
				return 0, fmt.Errorf("reactivate repository: %w", err)
			}
		}
	}
	installation.LastEventAt = &now
	installation.LastEventAction = event.Action
	installation.LastEventDeliveryID = deliveryID
	installation.LastSuccessAt = &now
	installation.LastError = ""
	if err := w.store.UpsertInstallation(ctx, installation); err != nil {
		return 0, fmt.Errorf("upsert installation: %w", err)
	}
	repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
	if err != nil {
		return 0, fmt.Errorf("list repositories: %w", err)
	}
	return len(repos), nil
}

func existingAccount(installation *store.Installation) string {
	if installation == nil {
		return ""
	}
	return installation.AccountLogin
}

func existingType(installation *store.Installation) string {
	if installation == nil {
		return ""
	}
	return installation.AccountType
}

// applyCancel suspends or deletes an installation, cancels every pending run
// for its repositories, and deactivates those repositories. Canceled runs
// are terminal and are not reactivated by a later unsuspend or reinstall.
func (w *postgresWorker) applyCancel(ctx context.Context, deliveryID string, plan *forge.Plan) (int, error) {
	event := plan.Installation
	accessState := store.InstallationDeleted
	if event.Action == "suspend" {
		accessState = store.InstallationSuspended
	}
	canceled, err := w.store.CancelInstallationWork(ctx, event.InstallationID, event.Action, deliveryID)
	if err != nil {
		return 0, fmt.Errorf("cancel installation work: %w", err)
	}
	now := time.Now().UTC()
	existing, getErr := w.store.GetInstallation(ctx, event.InstallationID)
	installation := &store.Installation{
		ID:                  event.InstallationID,
		AccountLogin:        firstNonEmpty(event.AccountLogin, existingAccount(existing)),
		AccountType:         firstNonEmpty(event.AccountType, existingType(existing)),
		RepositorySelection: "selected",
		Permissions:         map[string]string{},
		AccessState:         accessState,
	}
	if getErr == nil {
		installation.CreatedAt = existing.CreatedAt
		installation.RepositorySelection = existing.RepositorySelection
		installation.Permissions = clonePermissions(existing.Permissions)
		if event.RepositorySelection != "" {
			installation.RepositorySelection = event.RepositorySelection
		}
		if len(event.Permissions) > 0 {
			installation.Permissions = clonePermissions(event.Permissions)
		}
	} else if !errors.Is(getErr, store.ErrNotFound) {
		return canceled, fmt.Errorf("get installation: %w", getErr)
	}
	if installation.AccountLogin == "" {
		installation.AccountLogin = "unknown"
	}
	installation.LastEventAt = &now
	installation.LastEventAction = event.Action
	installation.LastEventDeliveryID = deliveryID
	installation.LastSuccessAt = &now
	installation.LastError = ""
	if err := w.store.UpsertInstallation(ctx, installation); err != nil {
		return canceled, fmt.Errorf("upsert installation: %w", err)
	}
	return canceled, nil
}

// applyInstallationRepositories reconciles incremental repository additions
// and removals for an existing installation.
func (w *postgresWorker) applyInstallationRepositories(ctx context.Context, deliveryID string, plan *forge.Plan) (int, error) {
	event := plan.InstallationRepositories
	now := time.Now().UTC()
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return 0, fmt.Errorf("ensure workspace: %w", err)
	}
	selection := event.RepositorySelection
	if selection == "" {
		if inst, getErr := w.store.GetInstallation(ctx, event.InstallationID); getErr == nil && inst.RepositorySelection != "" {
			selection = inst.RepositorySelection
		} else {
			selection = "selected"
		}
	}
	for _, repo := range event.RepositoriesAdded {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		owner, name, _ := strings.Cut(repo.FullName, "/")
		record := &store.Repository{
			WorkspaceID:         ws.ID,
			InstallationID:      event.InstallationID,
			ProviderRepository:  providerID,
			Owner:               owner,
			Name:                name,
			FullName:            repo.FullName,
			RepositorySelection: selection,
			AccessState:         store.RepositoryActive,
			LastEventAt:         &now,
			LastEventAction:     event.Action,
			LastEventDeliveryID: deliveryID,
		}
		if prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID); err == nil {
			record.ID = prior.ID
			record.WorkspaceID = prior.WorkspaceID
			record.LastSuccessAt = prior.LastSuccessAt
			record.PublishEnabled = prior.PublishEnabled && prior.AccessState == store.RepositoryActive
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, fmt.Errorf("get repository: %w", err)
		}
		if _, err := w.store.UpsertRepository(ctx, record); err != nil {
			return 0, fmt.Errorf("upsert added repository: %w", err)
		}
	}
	for _, repo := range event.RepositoriesRemoved {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("get removed repository: %w", err)
		}
		if err := w.cancelPendingRunsForRepo(ctx, prior.ID); err != nil {
			return 0, err
		}
		prior.AccessState = store.RepositoryInactive
		prior.PublishEnabled = false
		prior.LastEventAt = &now
		prior.LastEventAction = event.Action
		prior.LastEventDeliveryID = deliveryID
		if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
			return 0, fmt.Errorf("deactivate removed repository: %w", err)
		}
	}
	repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
	if err != nil {
		return 0, fmt.Errorf("list repositories: %w", err)
	}
	return len(repos), nil
}

// applyRepositoryRename updates owner/name/full_name (and reactivates on
// unarchived or transfer) for an immutable provider repository ID without
// losing snapshot or run history.
func (w *postgresWorker) applyRepositoryRename(ctx context.Context, deliveryID string, plan *forge.Plan) error {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) && event.Action == "transferred" {
		// On a transfer across installations, look up the existing repository row
		// across all installations by immutable provider repository ID so history
		// stays intact instead of creating a duplicate row.
		if ws, wsErr := w.ensureWorkspace(ctx); wsErr == nil {
			if repos, listErr := w.store.ListRepositories(ctx, ws.ID); listErr == nil {
				for _, cand := range repos {
					if cand.ProviderRepository == providerID {
						prior = cand
						err = nil
						break
					}
				}
			}
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get %s repository: %w", event.Action, err)
	}
	now := time.Now().UTC()
	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	prior.Owner = owner
	prior.Name = name
	prior.FullName = event.Repository.FullName
	if event.InstallationID > 0 {
		prior.InstallationID = event.InstallationID
	}
	if event.Action == "unarchived" || event.Action == "transferred" {
		prior.AccessState = store.RepositoryActive
		prior.LastError = ""
	}
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return fmt.Errorf("update %s repository: %w", event.Action, err)
	}
	return nil
}

// applyRepositoryDelete deactivates one repository (deleted or archived) and
// cancels its pending runs.
func (w *postgresWorker) applyRepositoryDelete(ctx context.Context, deliveryID string, plan *forge.Plan) (int, error) {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get %s repository: %w", event.Action, err)
	}
	canceled, err := w.cancelPendingRunsForRepoCount(ctx, prior.ID)
	if err != nil {
		return canceled, err
	}
	now := time.Now().UTC()
	prior.AccessState = store.RepositoryInactive
	prior.PublishEnabled = false
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if event.Action == "archived" {
		prior.LastError = "repository archived"
	}
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return canceled, fmt.Errorf("deactivate %s repository: %w", event.Action, err)
	}
	return canceled, nil
}

func (w *postgresWorker) cancelPendingRunsForRepo(ctx context.Context, repoID store.ID) error {
	_, err := w.cancelPendingRunsForRepoCount(ctx, repoID)
	return err
}

func (w *postgresWorker) cancelPendingRunsForRepoCount(ctx context.Context, repoID store.ID) (int, error) {
	snaps, err := w.listSnapshotsMeta(ctx, repoID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	canceled := 0
	for _, s := range snaps {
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
	return canceled, nil
}

// cancelPendingPRRuns cancels pending runs for a PR that was closed or
// converted to draft so stale work does not stay pending indefinitely.
func (w *postgresWorker) cancelPendingPRRuns(ctx context.Context, event *forge.PullRequestEvent) (int, error) {
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get repository: %w", err)
	}
	snaps, err := w.listSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	canceled := 0
	for _, s := range snaps {
		if s.PullRequestNumber != int64(event.PullRequest.Number) {
			continue
		}
		runs, err := w.store.ListRunsBySnapshot(ctx, s.ID)
		if err != nil {
			return canceled, fmt.Errorf("list runs: %w", err)
		}
		for _, r := range runs {
			if r.State != review.StatePending {
				continue
			}
			if err := w.store.UpdateRunState(ctx, r.ID, review.StateCanceled, review.VerdictUnknown); err != nil {
				return canceled, fmt.Errorf("cancel pending PR run %s: %w", r.ID, err)
			}
			canceled++
		}
	}
	return canceled, nil
}
