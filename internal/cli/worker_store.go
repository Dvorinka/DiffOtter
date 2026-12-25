package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/azuredevops"
	"github.com/Dvorinka/DiffOtter/internal/bitbucket"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/forgejo"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/gitlab"
	"github.com/Dvorinka/DiffOtter/internal/outbox"
	"github.com/Dvorinka/DiffOtter/internal/parcelot"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const shadowWorkspaceName = "shadow"

// errInstallationUnknown marks a delivery that arrived before its
// installation event was recorded. The worker retries it with backoff.
var errInstallationUnknown = errors.New("installation not registered")

type postgresWorker struct {
	store                  store.Store
	forge                  forge.Forge
	forges                 map[string]forge.Forge
	provider               engine.Provider
	policy                 *policy.Policy
	policySource           string
	sarifInput             []byte
	parcelotConfig         *parcelot.Config
	parcelotClient         *http.Client
	outboxDests            []configstore.OutboxDestination
	publishGloballyEnabled bool
	autoPublishMode        string
}

// forgeFor returns the forge client for the named forge, falling back to the
// default forge when the name is empty or unregistered.
func (w *postgresWorker) forgeFor(name string) forge.Forge {
	if name == "" {
		name = forge.GitHub
	}
	if w.forges != nil {
		if f, ok := w.forges[name]; ok && f != nil {
			return f
		}
	}
	if name == forge.GitHub {
		return w.forge
	}
	return nil
}

func forgeIfConfigured(client *github.Client) forge.Forge {
	if client == nil {
		return nil
	}
	return client
}

func githubClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*github.Client, error) {
	if err := configstore.Validate(cfg); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.GitHubAPIBaseURL)
	if baseURL == "" {
		baseURL = github.DefaultAPIBaseURL
	}
	if appID := strings.TrimSpace(cfg.GitHubAppID); appID != "" {
		keyPEM := cfg.GitHubAppPrivateKey
		if keyPEM == "" {
			return nil, errors.New("DIFFOTTER_GITHUB_APP_PRIVATE_KEY or DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE (or githubAppPrivateKey in config) is required when GitHub App ID is set")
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

// gitlabClientFromConfig builds a GitLab API client from operator config.
// Returns nil when no GitLab token is configured (shadow ingress still works).
func gitlabClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*gitlab.Client, error) {
	if err := configstore.Validate(cfg); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.GitLabAPIBaseURL)
	if baseURL == "" {
		baseURL = gitlab.DefaultAPIBaseURL
	}
	token := strings.TrimSpace(cfg.GitLabToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIFFOTTER_GITLAB_TOKEN"))
	}
	if token == "" {
		return nil, nil
	}
	return &gitlab.Client{
		BaseURL:       baseURL,
		MaxPatchBytes: maxPatchBytes,
		Token: func(context.Context, int64) (string, error) {
			return token, nil
		},
	}, nil
}

// forgejoClientFromConfig builds a Forgejo API client from operator config.
// Returns nil when no Forgejo API URL or token is configured (shadow ingress
// still works). Forgejo is always self-managed; both URL and token are
// required for API access.
func forgejoClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*forgejo.Client, error) {
	if err := configstore.Validate(cfg); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.ForgejoAPIBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("DIFFOTTER_FORGEJO_API_URL"))
	}
	token := strings.TrimSpace(cfg.ForgejoToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIFFOTTER_FORGEJO_TOKEN"))
	}
	if baseURL == "" || token == "" {
		return nil, nil
	}
	return &forgejo.Client{
		BaseURL:       baseURL,
		MaxPatchBytes: maxPatchBytes,
		Token: func(context.Context, int64) (string, error) {
			return token, nil
		},
	}, nil
}

// bitbucketClientFromConfig builds a Bitbucket Cloud API client from operator
// config. Returns nil when no Bitbucket token is configured (shadow ingress
// still works). The API base defaults to https://api.bitbucket.org/2.0 and can
// be overridden via DIFFOTTER_BITBUCKET_API_URL for tests or proxies.
func bitbucketClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*bitbucket.Client, error) {
	if err := configstore.Validate(cfg); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.BitbucketAPIBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("DIFFOTTER_BITBUCKET_API_URL"))
	}
	if baseURL == "" {
		baseURL = bitbucket.DefaultAPIBaseURL
	}
	token := strings.TrimSpace(cfg.BitbucketToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIFFOTTER_BITBUCKET_TOKEN"))
	}
	if token == "" {
		return nil, nil
	}
	return &bitbucket.Client{
		BaseURL:       baseURL,
		MaxPatchBytes: maxPatchBytes,
		Token: func(context.Context, int64) (string, error) {
			return token, nil
		},
	}, nil
}

// azureDevOpsClientFromConfig builds an Azure DevOps REST API client from
// operator config. Both DIFFOTTER_AZUREDEVOPS_API_URL (organization or
// collection root) and DIFFOTTER_AZUREDEVOPS_TOKEN (read-only PAT) are
// required for API access; otherwise nil keeps shadow ingress working.
func azureDevOpsClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*azuredevops.Client, error) {
	if err := configstore.Validate(cfg); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.AzureDevOpsAPIBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("DIFFOTTER_AZUREDEVOPS_API_URL"))
	}
	token := strings.TrimSpace(cfg.AzureDevOpsToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIFFOTTER_AZUREDEVOPS_TOKEN"))
	}
	if baseURL == "" || token == "" {
		return nil, nil
	}
	return &azuredevops.Client{
		BaseURL:       baseURL,
		MaxPatchBytes: maxPatchBytes,
		Token: func(context.Context, int64) (string, error) {
			return token, nil
		},
	}, nil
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

type reviewOutcome struct {
	snapshotID store.ID
	runID      store.ID
	suffix     string
	deferred   bool
}

func clonePermissions(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return "unknown"
}

// maxStoredPRBodyBytes bounds the pull request description persisted on a
// snapshot for deterministic pre-merge check evaluation and reruns.
const maxStoredPRBodyBytes = 64 * 1024

// boundedPRBody caps a fetched pull request body at the stored bound so an
// oversized forge response can never blow up snapshot rows.
func boundedPRBody(body string) string {
	if len(body) > maxStoredPRBodyBytes {
		return body[:maxStoredPRBodyBytes]
	}
	return body
}

// missingRequiredPermission reports the first required permission that is
// not recorded as read/write, or perms=unknown when no permissions are
// recorded. GitHub requires metadata, contents and pull_requests; GitLab
// requires api (or read_api) and read_repository; Forgejo requires repository
// read scope (recorded as "repository" or "repo"); Bitbucket Cloud requires
// pullrequest and repository read scopes (recorded as "pullrequest" or
// "repository", or a generic "read" scope).
func missingRequiredPermission(permissions map[string]string) string {
	if len(permissions) == 0 {
		return "perms=unknown"
	}
	forgeName := ""
	for k := range permissions {
		if k == "api" || k == "read_api" || k == "read_repository" {
			forgeName = forge.GitLab
			break
		}
		if k == "repository" || k == "repo" {
			forgeName = forge.Forgejo
			break
		}
		if k == "git" {
			forgeName = forge.AzureDevOps
			break
		}
		if k == "pullrequest" || k == "read" {
			forgeName = forge.Bitbucket
			break
		}
	}
	if forgeName == forge.GitLab {
		for _, name := range []string{"api", "read_repository"} {
			value := permissions[name]
			if value != "read" && value != "write" {
				// read_api is an acceptable alternative to api.
				if name == "api" && (permissions["read_api"] == "read" || permissions["read_api"] == "write") {
					continue
				}
				return "perms=missing:" + name
			}
		}
		return ""
	}
	if forgeName == forge.Forgejo {
		for _, name := range []string{"repository", "repo"} {
			value := permissions[name]
			if value == "read" || value == "write" {
				return ""
			}
		}
		return "perms=missing:repository"
	}
	if forgeName == forge.AzureDevOps {
		for _, name := range []string{"git", "code"} {
			value := permissions[name]
			if value == "read" || value == "write" {
				return ""
			}
		}
		return "perms=missing:git"
	}
	if forgeName == forge.Bitbucket {
		// Bitbucket Cloud access tokens carry scopes like "pullrequest:read"
		// and "repository:read"; accept either the scoped names or a generic
		// "read" scope recorded at auto-registration.
		for _, name := range []string{"pullrequest", "repository", "read"} {
			value := permissions[name]
			if value == "read" || value == "write" {
				return ""
			}
		}
		return "perms=missing:pullrequest"
	}
	for _, name := range []string{"metadata", "contents", "pull_requests"} {
		if value := permissions[name]; value != "read" && value != "write" {
			return "perms=missing:" + name
		}
	}
	return ""
}

// reviewTarget resolves the repository and installation for a review and
// applies the explicit allowed scope and recorded permission health. It
// returns a deferred suffix when the delivery is a scope decision and must not
// retry. A missing installation is retryable: the PR event can arrive before
// the installation event. For GitLab and Forgejo, which have no installation
// webhook events, the project is auto-registered from the merge request or
// pull request payload on first sight. Database errors are returned so the
// delivery retries.
func (w *postgresWorker) reviewTarget(ctx context.Context, event *forge.PullRequestEvent) (*store.Repository, *store.Installation, string, bool, error) {
	forgeName := store.ForgeFromContext(ctx)
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if forgeName == forge.GitLab || forgeName == forge.Forgejo || forgeName == forge.Bitbucket || forgeName == forge.AzureDevOps {
				inst, err = w.autoRegisterForgeProject(ctx, event, forgeName)
				if err != nil {
					return nil, nil, "", false, err
				}
			} else {
				return nil, nil, "", false, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
			}
		} else {
			return nil, nil, "", false, fmt.Errorf("get installation: %w", err)
		}
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if forgeName == forge.GitLab || forgeName == forge.Forgejo || forgeName == forge.Bitbucket || forgeName == forge.AzureDevOps {
				repo, err = w.autoRegisterForgeRepository(ctx, inst, event, forgeName)
				if err != nil {
					return nil, nil, "", false, err
				}
			} else {
				return nil, nil, " deferred=repository_not_in_installation", false, nil
			}
		} else {
			return nil, nil, "", false, fmt.Errorf("get repository: %w", err)
		}
	}
	if repo.AccessState != store.RepositoryActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if inst.AccessState != store.InstallationActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return nil, nil, " deferred=" + missing, false, nil
	}
	return repo, inst, "", true, nil
}

// autoRegisterForgeProject creates an installation row for a GitLab project or
// Forgejo repository seen for the first time in a merge/pul request webhook.
// Neither forge has installation lifecycle events; the presence of a verified
// webhook delivery is the registration signal. Permissions record the read
// scopes the shadow adapter needs.
func splitForgeNamespace(fullName string) (string, string) {
	idx := strings.LastIndex(fullName, "/")
	if idx < 0 {
		return fullName, fullName
	}
	return fullName[:idx], fullName[idx+1:]
}

func (w *postgresWorker) autoRegisterForgeProject(ctx context.Context, event *forge.PullRequestEvent, forgeName string) (*store.Installation, error) {
	owner, _ := splitForgeNamespace(event.Repository.FullName)
	now := time.Now().UTC()
	permissions := map[string]string{
		"api":             "read",
		"read_repository": "read",
	}
	accountType := "Project"
	if forgeName == forge.Forgejo {
		permissions = map[string]string{
			"repository": "read",
			"repo":       "read",
		}
		accountType = "Repository"
	}
	if forgeName == forge.Bitbucket {
		permissions = map[string]string{
			"pullrequest": "read",
			"repository":  "read",
			"read":        "read",
		}
		accountType = "Workspace"
	}
	if forgeName == forge.AzureDevOps {
		permissions = map[string]string{
			"git":  "read",
			"work": "read",
		}
		accountType = "Organization"
	}
	inst := &store.Installation{
		ID:                  event.InstallationID,
		Forge:               forgeName,
		AccountLogin:        owner,
		AccountType:         accountType,
		RepositorySelection: "all",
		Permissions:         permissions,
		AccessState:         store.InstallationActive,
		LastEventAt:         &now,
		LastEventAction:     event.Action,
		LastSuccessAt:       &now,
	}
	if err := w.store.UpsertInstallation(ctx, inst); err != nil {
		return nil, fmt.Errorf("auto-register %s project: %w", forgeName, err)
	}
	return inst, nil
}

// autoRegisterForgeRepository creates a repository row for a GitLab project or
// Forgejo repository seen for the first time in a merge/pul request webhook.
func (w *postgresWorker) autoRegisterForgeRepository(ctx context.Context, inst *store.Installation, event *forge.PullRequestEvent, forgeName string) (*store.Repository, error) {
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return nil, fmt.Errorf("ensure workspace: %w", err)
	}
	owner, name := splitForgeNamespace(event.Repository.FullName)
	now := time.Now().UTC()
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo := &store.Repository{
		Forge:               forgeName,
		WorkspaceID:         ws.ID,
		InstallationID:      event.InstallationID,
		ProviderRepository:  providerID,
		Owner:               owner,
		Name:                name,
		FullName:            event.Repository.FullName,
		RepositorySelection: "all",
		AccessState:         store.RepositoryActive,
		LastEventAt:         &now,
		LastEventAction:     event.Action,
	}
	stored, err := w.store.UpsertRepository(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("auto-register %s repository: %w", forgeName, err)
	}
	return stored, nil
}

func (w *postgresWorker) reviewSkipped(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID, suffix string) (reviewOutcome, error) {
	if err := w.store.RecordRepositoryEvent(ctx, repo.ID, action, deliveryID); err != nil {
		return reviewOutcome{}, fmt.Errorf("record repository event: %w", err)
	}
	if err := w.store.RecordInstallationEvent(ctx, inst.ID, action, deliveryID); err != nil {
		return reviewOutcome{}, fmt.Errorf("record installation event: %w", err)
	}
	return reviewOutcome{suffix: suffix}, nil
}

func (w *postgresWorker) recordReviewSuccess(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID string) error {
	if err := w.store.RecordRepositoryProgress(ctx, repo.ID, action, deliveryID, true, ""); err != nil {
		return fmt.Errorf("record repository progress: %w", err)
	}
	if err := w.store.RecordInstallationProgress(ctx, inst.ID, action, deliveryID, true, ""); err != nil {
		return fmt.Errorf("record installation progress: %w", err)
	}
	return nil
}

type snapshotMetaStore interface {
	ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
}

func (w *postgresWorker) listSnapshotsMeta(ctx context.Context, repoID store.ID) ([]*store.Snapshot, error) {
	if ml, ok := w.store.(snapshotMetaStore); ok {
		return ml.ListSnapshotsMeta(ctx, repoID)
	}
	return w.store.ListSnapshots(ctx, repoID)
}

func (w *postgresWorker) fetchLinkedIssues(ctx context.Context, inst *store.Installation, installationID int64, owner, name string, pull *forge.PullState) []store.IssueRef {
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil || inst == nil || pull == nil {
		return nil
	}
	if perm := inst.Permissions["issues"]; perm != "read" && perm != "write" {
		// GitLab uses different permission names; accept api read scope too.
		if perm := inst.Permissions["api"]; perm != "read" && perm != "write" {
			if perm := inst.Permissions["read_api"]; perm != "read" && perm != "write" {
				// Forgejo uses repository/repo scope names.
				if perm := inst.Permissions["repository"]; perm != "read" && perm != "write" {
					if perm := inst.Permissions["repo"]; perm != "read" && perm != "write" {
						// Bitbucket Cloud uses pullrequest/repository/read scopes.
						if perm := inst.Permissions["pullrequest"]; perm != "read" && perm != "write" {
							if perm := inst.Permissions["read"]; perm != "read" && perm != "write" {
								if perm := inst.Permissions["git"]; perm != "read" && perm != "write" {
									return nil
								}
							}
						}
					}
				}
			}
		}
	}
	nums := forge.ExtractLinkedIssueNumbers(pull.Title+"\n"+pull.Body, 3)
	if len(nums) == 0 {
		return nil
	}
	out := make([]store.IssueRef, 0, len(nums))
	for _, n := range nums {
		summary, err := f.FetchIssue(ctx, installationID, owner, name, n)
		if err != nil || summary == nil {
			continue
		}
		out = append(out, store.IssueRef{
			Number:      summary.Number,
			Title:       summary.Title,
			State:       summary.State,
			HTMLURL:     summary.HTMLURL,
			Labels:      summary.Labels,
			BodyExcerpt: summary.BodyExcerpt,
		})
	}
	return out
}

func toEngineIssueContext(issues []store.IssueRef) []engine.IssueContextItem {
	if len(issues) == 0 {
		return nil
	}
	out := make([]engine.IssueContextItem, 0, len(issues))
	for _, iss := range issues {
		out = append(out, engine.IssueContextItem{
			Number:      iss.Number,
			Title:       iss.Title,
			State:       iss.State,
			Labels:      iss.Labels,
			BodyExcerpt: iss.BodyExcerpt,
		})
	}
	return out
}

func (w *postgresWorker) applyReview(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan, attempt int) (reviewOutcome, error) {
	event := plan.PullRequest
	repo, inst, suffix, ok, err := w.reviewTarget(ctx, event)
	if err != nil {
		return reviewOutcome{}, err
	}
	if !ok {
		return reviewOutcome{suffix: suffix, deferred: true}, nil
	}
	existing, err := w.listSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("list snapshots: %w", err)
	}
	baseSHA := event.PullRequest.BaseSHA
	headSHA := event.PullRequest.HeadSHA

	var fetchedPatch []byte
	var fetchErr error
	patchFetched := false
	var issueCtx []store.IssueRef
	prTitle := event.PullRequest.Title
	prBody := ""
	prAuthor := event.PullRequest.Author
	prURL := event.PullRequest.HTMLURL
	baseRef := event.PullRequest.BaseRef
	headRef := event.PullRequest.HeadRef
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f != nil {
		owner, name, _ := strings.Cut(event.Repository.FullName, "/")
		pull, fetchPullErr := f.FetchPull(ctx, event.InstallationID, owner, name, event.PullRequest.Number)
		switch {
		case fetchPullErr != nil:
			fetchErr = fetchPullErr
		case pull.HeadSHA != event.PullRequest.HeadSHA || (event.PullRequest.BaseSHA != "" && pull.BaseSHA != event.PullRequest.BaseSHA):
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
		case pull.State != "open":
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current="+pull.State)
		case pull.Draft:
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current=draft")
		default:
			if pull.Title != "" {
				prTitle = pull.Title
			}
			if pull.Body != "" {
				prBody = boundedPRBody(pull.Body)
			}
			if pull.Author != "" {
				prAuthor = pull.Author
			}
			if pull.HTMLURL != "" {
				prURL = pull.HTMLURL
			}
			if pull.BaseRef != "" {
				baseRef = pull.BaseRef
			}
			if pull.HeadRef != "" {
				headRef = pull.HeadRef
			}
			if pull.BaseSHA != "" {
				baseSHA = pull.BaseSHA
			}
			if pull.HeadSHA != "" {
				headSHA = pull.HeadSHA
			}
			issueCtx = w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
			fetchedPatch, fetchErr = f.FetchPullPatch(ctx, event.InstallationID, owner, name, event.PullRequest.Number, baseSHA, headSHA)
			if errors.Is(fetchErr, forge.ErrPullChanged) {
				return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
			}
			patchFetched = fetchErr == nil
		}
	}

	var snap *store.Snapshot
	if headSHA != "" {
		for _, s := range existing {
			if s.PullRequestNumber != int64(event.PullRequest.Number) || s.Head != headSHA {
				continue
			}
			if baseSHA != "" && s.Base != "" && s.Base != baseSHA {
				continue
			}
			snap = s
			break
		}
	}

	fetchReason := "patch not fetched in shadow mode"
	if fetchErr != nil {
		fetchReason = "patch not fetched: " + fetchErr.Error()
	}
	isNew := snap == nil
	if isNew {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.PullRequest.Number),
			PRTitle:           prTitle,
			PRBody:            prBody,
			PRAuthor:          prAuthor,
			PRURL:             prURL,
			BaseRef:           baseRef,
			HeadRef:           headRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              baseSHA,
			Head:              headSHA,
		}
		if patchFetched {
			sum := sha256.Sum256(fetchedPatch)
			snap.Patch = fetchedPatch
			snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
			snap.Complete = true
		} else {
			sum := sha256.Sum256(delivery.Body)
			snap.PatchDigest = "delivery-sha256:" + hex.EncodeToString(sum[:])
			snap.IncompleteReasons = []string{fetchReason}
		}
		if err := w.store.CreateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("create snapshot: %w", err)
		}
		for _, s := range existing {
			if s.PullRequestNumber != int64(event.PullRequest.Number) {
				continue
			}
			if err := w.supersedePending(ctx, s.ID); err != nil {
				return reviewOutcome{}, err
			}
		}
	} else {
		dirty := false
		if snap.Base == "" && baseSHA != "" {
			snap.Base = baseSHA
			dirty = true
		}
		if snap.Head == "" && headSHA != "" {
			snap.Head = headSHA
			dirty = true
		}
		if prTitle != "" && snap.PRTitle == "" {
			snap.PRTitle = prTitle
			dirty = true
		}
		if prBody != "" && snap.PRBody == "" {
			snap.PRBody = prBody
			dirty = true
		}
		if prAuthor != "" && snap.PRAuthor == "" {
			snap.PRAuthor = prAuthor
			dirty = true
		}
		if prURL != "" && snap.PRURL == "" {
			snap.PRURL = prURL
			dirty = true
		}
		if baseRef != "" && snap.BaseRef == "" {
			snap.BaseRef = baseRef
			dirty = true
		}
		if headRef != "" && snap.HeadRef == "" {
			snap.HeadRef = headRef
			dirty = true
		}
		if len(issueCtx) > 0 && len(snap.IssueContext) == 0 {
			snap.IssueContext = issueCtx
			dirty = true
		}
		if patchFetched && !snap.Complete {
			sum := sha256.Sum256(fetchedPatch)
			snap.Patch = fetchedPatch
			snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
			snap.Complete = true
			snap.IncompleteReasons = nil
			dirty = true
		}
		if fetchErr != nil && !snap.Complete && (len(snap.IncompleteReasons) != 1 || snap.IncompleteReasons[0] != fetchReason) {
			snap.IncompleteReasons = []string{fetchReason}
			dirty = true
		}
		if dirty {
			if err := w.store.UpdateSnapshot(ctx, snap); err != nil {
				return reviewOutcome{}, fmt.Errorf("update snapshot: %w", err)
			}
		}
	}
	run, err := w.ensureRun(ctx, snap, isNew)
	if err != nil {
		return reviewOutcome{}, err
	}
	if fetchErr != nil {
		if errors.Is(fetchErr, forge.ErrPatchUnavailable) || errors.Is(fetchErr, forge.ErrPatchTooLarge) {
			if run.State == review.StatePending {
				if err := w.store.CompleteRun(ctx, run.ID, review.StateIncomplete, review.VerdictUnknown, review.Coverage{}, []string{fetchReason}, nil, nil, nil, nil, nil, nil); err != nil {
					return reviewOutcome{}, fmt.Errorf("complete run incomplete: %w", err)
				}
			}
			return reviewOutcome{
				snapshotID: snap.ID,
				runID:      run.ID,
				suffix:     " outcome=incomplete/unknown",
			}, nil
		}
		if attempt >= workerMaxAttempts && run.State == review.StatePending {
			if err := w.store.CompleteRun(ctx, run.ID, review.StateFailed, review.VerdictUnknown, review.Coverage{}, []string{fetchReason}, nil, nil, nil, nil, nil, nil); err != nil {
				return reviewOutcome{}, fmt.Errorf("complete run failed: %w", err)
			}
		}
		return reviewOutcome{}, fetchErr
	}
	suffix, completed, err := w.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil {
		return reviewOutcome{}, err
	}
	if completed {
		if err := w.recordReviewSuccess(ctx, inst, repo, event.Action, delivery.DeliveryID); err != nil {
			return reviewOutcome{}, err
		}
	}
	return reviewOutcome{snapshotID: snap.ID, runID: run.ID, suffix: suffix}, nil
}

// applyCommand handles an authorized /diffotter review|rerun PR comment by
// fetching live PR state, creating/reusing the snapshot for its base/head, and
// creating and running a fresh review run.
func (w *postgresWorker) applyCommand(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan) (reviewOutcome, error) {
	event := plan.IssueComment
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil {
		return reviewOutcome{suffix: " deferred=github_client_unconfigured", deferred: true}, nil
	}
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reviewOutcome{}, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
		}
		return reviewOutcome{}, fmt.Errorf("get installation: %w", err)
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reviewOutcome{suffix: " deferred=repository_not_in_installation", deferred: true}, nil
		}
		return reviewOutcome{}, fmt.Errorf("get repository: %w", err)
	}
	if repo.AccessState != store.RepositoryActive {
		return reviewOutcome{suffix: " deferred=repository_not_active", deferred: true}, nil
	}
	if inst.AccessState != store.InstallationActive {
		return reviewOutcome{suffix: " deferred=repository_not_active", deferred: true}, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return reviewOutcome{suffix: " deferred=" + missing, deferred: true}, nil
	}

	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	pull, err := f.FetchPull(ctx, event.InstallationID, owner, name, event.IssueNumber)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull #%d: %w", event.IssueNumber, err)
	}
	if pull.State != "open" {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current="+pull.State)
	}
	if pull.Draft {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current=draft")
	}
	fetchedPatch, fetchErr := f.FetchPullPatch(ctx, event.InstallationID, owner, name, event.IssueNumber, pull.BaseSHA, pull.HeadSHA)
	if errors.Is(fetchErr, forge.ErrPullChanged) {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " stale=true")
	}
	if fetchErr != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull patch #%d: %w", event.IssueNumber, fetchErr)
	}
	issueCtx := w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
	existing, err := w.listSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("list snapshots: %w", err)
	}
	var snap *store.Snapshot
	for _, s := range existing {
		if s.PullRequestNumber == int64(event.IssueNumber) && s.Base == pull.BaseSHA && s.Head == pull.HeadSHA {
			snap = s
			break
		}
	}
	sum := sha256.Sum256(fetchedPatch)
	if snap == nil {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.IssueNumber),
			PRTitle:           pull.Title,
			PRBody:            boundedPRBody(pull.Body),
			PRAuthor:          pull.Author,
			PRURL:             pull.HTMLURL,
			BaseRef:           pull.BaseRef,
			HeadRef:           pull.HeadRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              pull.BaseSHA,
			Head:              pull.HeadSHA,
			Patch:             fetchedPatch,
			PatchDigest:       "sha256:" + hex.EncodeToString(sum[:]),
			Complete:          true,
		}
		if err := w.store.CreateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("create command snapshot: %w", err)
		}
		for _, s := range existing {
			if s.PullRequestNumber == int64(event.IssueNumber) {
				if err := w.supersedePending(ctx, s.ID); err != nil {
					return reviewOutcome{}, err
				}
			}
		}
	} else {
		snap.PRTitle = firstNonEmpty(pull.Title, snap.PRTitle)
		if snap.PRBody == "" && pull.Body != "" {
			snap.PRBody = boundedPRBody(pull.Body)
		}
		snap.PRAuthor = firstNonEmpty(pull.Author, snap.PRAuthor)
		snap.PRURL = firstNonEmpty(pull.HTMLURL, snap.PRURL)
		snap.BaseRef = firstNonEmpty(pull.BaseRef, snap.BaseRef)
		snap.HeadRef = firstNonEmpty(pull.HeadRef, snap.HeadRef)
		if len(issueCtx) > 0 {
			snap.IssueContext = issueCtx
		}
		snap.Patch = fetchedPatch
		snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
		snap.Complete = true
		snap.IncompleteReasons = nil
		if err := w.store.UpdateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("update command snapshot: %w", err)
		}
	}
	effPolicy, effSource := effectivePolicyWithLearnedRules(ctx, w.store, repo.WorkspaceID, repo.ID, w.policy, w.policySource)
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(effPolicy),
		PolicySource:   effSource,
		Usage:          runUsage(w.provider),
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := w.store.CreateRun(ctx, run); err != nil {
		return reviewOutcome{}, fmt.Errorf("create command run: %w", err)
	}
	suffix, completed, err := w.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil {
		return reviewOutcome{}, err
	}
	if completed {
		if err := w.recordReviewSuccess(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID); err != nil {
			return reviewOutcome{}, err
		}
	}
	return reviewOutcome{snapshotID: snap.ID, runID: run.ID, suffix: suffix}, nil
}

// commandReplyClaimExpiry bounds a pending command reply claim before another
// worker may recover it by reconciling the forge marker.
const commandReplyClaimExpiry = 2 * time.Minute

// resolveCommandTarget mirrors the installation and repository resolution of
// applyCommand for query commands (explain/why/summarize): the same scope,
// active-state and permission deferrals apply, and a missing installation is
// retryable because the comment can arrive before the installation event.
func (w *postgresWorker) resolveCommandTarget(ctx context.Context, event *forge.IssueCommentEvent) (*store.Repository, *store.Installation, string, bool, error) {
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, "", false, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
		}
		return nil, nil, "", false, fmt.Errorf("get installation: %w", err)
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, " deferred=repository_not_in_installation", false, nil
		}
		return nil, nil, "", false, fmt.Errorf("get repository: %w", err)
	}
	if repo.AccessState != store.RepositoryActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if inst.AccessState != store.InstallationActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return nil, nil, " deferred=" + missing, false, nil
	}
	return repo, inst, "", true, nil
}

// findExactHeadReview locates the stored reviewed head for one pull request:
// the complete snapshot whose Head is exactly the current live head SHA and
// its most recent completed run. It returns a refusal outcome when no
// completed run exists for the exact current head, distinguishing a stale
// stored head from a pull request that was never reviewed. It never returns
// data from another commit, pull request or repository.
func (w *postgresWorker) findExactHeadReview(ctx context.Context, repoID store.ID, pullNumber int64, liveHead string) (*store.Snapshot, *store.Run, string, error) {
	snapshots, err := w.listSnapshotsMeta(ctx, repoID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("list snapshots: %w", err)
	}
	var prSnapshots []*store.Snapshot
	var match *store.Snapshot
	for _, s := range snapshots {
		if s.PullRequestNumber != pullNumber {
			continue
		}
		prSnapshots = append(prSnapshots, s)
		if s.Head == liveHead && s.Complete && match == nil {
			match = s
		}
	}
	if match == nil {
		if len(prSnapshots) > 0 {
			return nil, nil, store.CommandOutcomeStaleHead, nil
		}
		return nil, nil, store.CommandOutcomeNoCompletedRun, nil
	}
	runs, err := w.store.ListRunsBySnapshot(ctx, match.ID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("list runs: %w", err)
	}
	// ListRunsBySnapshot orders by created_at ascending; the last completed
	// run is the most recent deterministic answer for this exact head.
	var completed *store.Run
	for _, r := range runs {
		if r.State == review.StateCompleted {
			completed = r
		}
	}
	if completed == nil {
		return nil, nil, store.CommandOutcomeNoCompletedRun, nil
	}
	return match, completed, "", nil
}

// commandReplyGateError reports why an external command reply write is
// refused: the same global and repository publishing opt-in as review
// publication, plus issue or pull request write permission. The returned
// strings are static operator-facing reasons, never comment content.
func (w *postgresWorker) commandReplyGateError(repo *store.Repository, inst *store.Installation) string {
	if !w.publishGloballyEnabled {
		return "global publishing opt-in is disabled"
	}
	if !repo.PublishEnabled {
		return "repository publishing opt-in is disabled"
	}
	issuesWrite := inst.Permissions["issues"] == "write"
	pullsWrite := inst.Permissions["pull_requests"] == "write"
	if !issuesWrite && !pullsWrite {
		return "installation lacks issues or pull_requests write permission"
	}
	return ""
}

// applyQueryCommand handles an authorized /diffotter explain|why|summarize PR
// comment. It answers strictly from the stored run, snapshot, policy revision
// and finding evidence for the exact current live head, deterministically and
// without any provider call. The reply is delivered through the same
// publication gates as reviews; when the gates are closed it is recorded as a
// local preview outcome instead of an external write.
func (w *postgresWorker) applyQueryCommand(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan) (reviewOutcome, error) {
	event := plan.IssueComment
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil {
		return reviewOutcome{suffix: " deferred=github_client_unconfigured", deferred: true}, nil
	}
	repo, inst, suffix, ok, err := w.resolveCommandTarget(ctx, event)
	if err != nil {
		return reviewOutcome{}, err
	}
	if !ok {
		return reviewOutcome{suffix: suffix, deferred: true}, nil
	}

	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	pull, err := f.FetchPull(ctx, event.InstallationID, owner, name, event.IssueNumber)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull #%d: %w", event.IssueNumber, err)
	}
	if pull.State != "open" {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current="+pull.State)
	}
	if pull.Draft {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current=draft")
	}

	snap, run, refusalOutcome, err := w.findExactHeadReview(ctx, repo.ID, int64(event.IssueNumber), pull.HeadSHA)
	if err != nil {
		return reviewOutcome{}, err
	}

	forgeName := store.ForgeFromContext(ctx)
	marker := forge.CommandReplyMarker(event.CommentID, event.Command, pull.HeadSHA, event.CommandArg)
	var body, outcome string
	if run != nil {
		findings, listErr := w.store.ListFindings(ctx, run.ID)
		if listErr != nil {
			return reviewOutcome{}, fmt.Errorf("list findings: %w", listErr)
		}
		reply := publish.BuildCommandReply(publish.CommandReplyInput{
			Command:   event.Command,
			FindingID: event.CommandArg,
			Marker:    marker,
			Run:       run,
			Snapshot:  snap,
			Repo:      repo,
			Findings:  findings,
		})
		body, outcome = reply.Body, reply.Outcome
	} else {
		outcome = refusalOutcome
		body = publish.BuildCommandRefusal(repo, int64(event.IssueNumber), event.Command, outcome, marker)
	}

	replySuffix, replyErr := w.deliverCommandReply(ctx, event, repo, inst, f, forgeName, pull.HeadSHA, marker, body, outcome)
	if replyErr != nil {
		return reviewOutcome{}, replyErr
	}
	if err := w.recordReviewSuccess(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID); err != nil {
		return reviewOutcome{}, err
	}
	return reviewOutcome{suffix: replySuffix}, nil
}

// deliverCommandReply persists the deterministic reply outcome and, only when
// every publication gate is open and the forge adapter supports comment
// replies, posts exactly one external comment fenced by a durable claim and
// reconciled on the marker. When the gates are closed or the capability is
// absent it writes nothing externally and records a previewed row with a
// clear skipped reason. It never logs or returns the comment body.
func (w *postgresWorker) deliverCommandReply(ctx context.Context, event *forge.IssueCommentEvent, repo *store.Repository, inst *store.Installation, f forge.Forge, forgeName, headSHA, marker, body, outcome string) (suffix string, retErr error) {
	key := store.CommandReplyIdempotencyKey(forgeName, event.CommentID, headSHA, event.Command, event.CommandArg)
	replyStore, hasReplyStore := w.store.(store.CommandReplyStore)
	replier, hasReplier := f.(forge.IssueCommentReplier)
	gateReason := w.commandReplyGateError(repo, inst)

	finalState := store.CommandReplyStatePreviewed
	auditReason := gateReason
	defer func() {
		w.recordCommandReplyAudit(ctx, repo, event.Command, outcome, finalState, auditReason)
	}()

	if gateReason != "" || !hasReplier || !hasReplyStore {
		if gateReason == "" {
			switch {
			case !hasReplier:
				auditReason = "forge adapter does not support comment replies"
			default:
				auditReason = "command reply store is unavailable"
			}
		}
		if hasReplyStore {
			candidate := &store.CommandReply{
				Forge:          forgeName,
				RepositoryID:   repo.ID,
				PullNumber:     int64(event.IssueNumber),
				CommentID:      event.CommentID,
				HeadSHA:        headSHA,
				Command:        event.Command,
				FindingID:      event.CommandArg,
				Outcome:        outcome,
				State:          store.CommandReplyStatePreviewed,
				ReplyBody:      body,
				IdempotencyKey: key,
				LastError:      "skipped: " + auditReason,
			}
			if _, err := replyStore.RecordCommandReply(ctx, candidate); err != nil {
				return "", fmt.Errorf("record command reply preview: %w", err)
			}
		}
		return fmt.Sprintf(" reply=%s:previewed", outcome), nil
	}

	candidate := &store.CommandReply{
		Forge:          forgeName,
		RepositoryID:   repo.ID,
		PullNumber:     int64(event.IssueNumber),
		CommentID:      event.CommentID,
		HeadSHA:        headSHA,
		Command:        event.Command,
		FindingID:      event.CommandArg,
		Outcome:        outcome,
		State:          store.CommandReplyStatePending,
		ReplyBody:      body,
		IdempotencyKey: key,
	}
	intent, claimed, err := replyStore.ClaimCommandReply(ctx, candidate, commandReplyClaimExpiry)
	if err != nil {
		return "", fmt.Errorf("claim command reply: %w", err)
	}
	if !claimed {
		// Another worker holds the claim or the reply is already published:
		// report the stored state and never write a duplicate.
		finalState = intent.State
		return fmt.Sprintf(" reply=%s:%s", outcome, intent.State), nil
	}

	gate := forge.PublishGate{
		GlobalEnabled: w.publishGloballyEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	published, err := replier.ReconcileIssueComment(ctx, gate, repo.InstallationID, repo.Owner, repo.Name, event.IssueNumber, headSHA, marker, body)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerMarkTimeout)
	defer cancel()
	if err != nil {
		state, lastError := classifyCommandReplyError(err)
		finalState = state
		auditReason = "reply write failed"
		finished, finishErr := replyStore.FinishCommandReply(finishCtx, intent.ID, intent.Attempts, state, "", "", lastError, false)
		if finishErr != nil {
			return "", errors.Join(err, fmt.Errorf("finish command reply: %w", finishErr))
		}
		_ = finished
		// Returning the error retries the delivery with backoff; the claim
		// and marker reconciliation heal ambiguous outcomes on retry.
		return fmt.Sprintf(" reply=%s:%s", outcome, state), err
	}
	finalState = store.CommandReplyStatePublished
	finished, finishErr := replyStore.FinishCommandReply(finishCtx, intent.ID, intent.Attempts, store.CommandReplyStatePublished, published.ExternalID, published.URL, "", published.Reconciled)
	if finishErr != nil {
		return "", fmt.Errorf("record published command reply: %w", finishErr)
	}
	return fmt.Sprintf(" reply=%s:published:%s", outcome, finished.ExternalID), nil
}

// classifyCommandReplyError maps a reply write failure to a durable intent
// state, mirroring the publish coordinator: definite refusals are failed and
// safe to retry, ambiguous outcomes after a write attempt are unknown.
func classifyCommandReplyError(err error) (state, lastError string) {
	lastError = err.Error()
	switch {
	case errors.Is(err, forge.ErrHeadSuperseded):
		return store.CommandReplyStateSuperseded, lastError
	case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrPublishDisabled):
		return store.CommandReplyStateFailed, lastError
	}
	if errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		if code, ok := forge.StatusCode(err); ok && code >= 400 && code < 500 {
			return store.CommandReplyStateFailed, lastError
		}
		return store.CommandReplyStateUnknown, lastError
	}
	return store.CommandReplyStateFailed, lastError
}

// recordCommandReplyAudit appends a best-effort audit event for one command
// reply. The detail carry only allowlisted operational codes: never the
// comment body, the reply body, finding text or any secret.
func (w *postgresWorker) recordCommandReplyAudit(ctx context.Context, repo *store.Repository, command, outcome, state, reason string) {
	audit, ok := w.store.(store.AuditStore)
	if !ok {
		return
	}
	event := &store.AuditEvent{
		WorkspaceID:   repo.WorkspaceID,
		PrincipalID:   "worker",
		PrincipalName: "worker",
		Action:        "command.reply",
		TargetType:    "repository",
		TargetID:      string(repo.ID),
		Outcome:       store.AuditOutcomeAllow,
		Detail: map[string]string{
			"mode":       command,
			"result":     outcome,
			"state":      state,
			"forge":      repo.Forge,
			"repository": repo.FullName,
		},
	}
	switch state {
	case store.CommandReplyStatePublished:
		event.Outcome = store.AuditOutcomeSuccess
	case store.CommandReplyStateFailed, store.CommandReplyStateUnknown:
		event.Outcome = store.AuditOutcomeFailure
	}
	if reason != "" {
		event.Detail["reason"] = reason
		if state == store.CommandReplyStatePreviewed {
			event.Outcome = store.AuditOutcomeDeny
		}
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = audit.AppendAuditEvent(bounded, event)
}

func effectivePolicyWithLearnedRules(ctx context.Context, st store.Store, workspaceID, repoID store.ID, base *policy.Policy, baseSource string) (*policy.Policy, string) {
	if baseSource == "" {
		if base != nil {
			baseSource = "policy"
		} else {
			baseSource = "built-in"
		}
	}
	// Stored scoped review policy overrides (R30-18 settings studio) layer on
	// top of the operator policy through the shared hierarchy semantics:
	// operator -> workspace override -> repository override, applied before
	// learned rules so saved studio settings affect future reviews. Overrides
	// that fail strict parsing are skipped defensively; studio writes are
	// validated strictly, so this only guards against corrupt rows.
	merged := base
	source := baseSource
	var layers []policy.PolicyLayer
	if base != nil {
		layers = append(layers, policy.PolicyLayer{Scope: "operator", Source: baseSource, Policy: base})
	}
	overrideApplied := false
	if wsOverride, err := st.GetPolicyOverride(ctx, workspaceID, ""); err == nil && wsOverride != nil {
		if p, perr := policy.Parse(wsOverride.Policy); perr == nil {
			layers = append(layers, policy.PolicyLayer{Scope: "workspace", Source: "override", Policy: p})
			overrideApplied = true
		}
	}
	if repoID != "" {
		if repoOverride, err := st.GetPolicyOverride(ctx, workspaceID, repoID); err == nil && repoOverride != nil {
			if p, perr := policy.Parse(repoOverride.Policy); perr == nil {
				layers = append(layers, policy.PolicyLayer{Scope: "repository", Source: "override", Policy: p})
				overrideApplied = true
			}
		}
	}
	if overrideApplied {
		merged = policy.ResolveHierarchy(layers...).EffectivePolicy
		source = baseSource + "+override"
	}
	rules, err := st.ListLearnedRules(ctx, workspaceID)
	if err != nil || len(rules) == 0 {
		return merged, source
	}
	var extra []policy.Suppression
	for _, lr := range rules {
		if lr.Status != store.LearnedRuleApproved {
			continue
		}
		if lr.RepositoryID != "" && lr.RepositoryID != repoID {
			continue
		}
		extra = append(extra, policy.Suppression{
			Category: lr.Category,
			Path:     lr.PathPattern,
			Reason:   fmt.Sprintf("learned rule %s: %s", lr.ID, lr.Reason),
		})
	}
	if len(extra) == 0 {
		return merged, source
	}
	combined := &policy.Policy{SchemaVersion: policy.SchemaVersion}
	if merged != nil {
		*combined = *merged
		combined.Suppressions = append([]policy.Suppression(nil), merged.Suppressions...)
	}
	combined.Suppressions = append(combined.Suppressions, extra...)
	return combined, source + "+learned"
}

func providerCostFromEnv(inTokens, outTokens int64) (float64, bool, string) {
	inRaw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_INPUT_COST_PER_1M"))
	outRaw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M"))
	if inRaw == "" || outRaw == "" {
		return 0, false, "pricing rates are not configured on the worker"
	}
	inRate, err := strconv.ParseFloat(inRaw, 64)
	if err != nil || inRate < 0 {
		return 0, false, "invalid DIFFOTTER_PROVIDER_INPUT_COST_PER_1M"
	}
	outRate, err := strconv.ParseFloat(outRaw, 64)
	if err != nil || outRate < 0 {
		return 0, false, "invalid DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M"
	}
	cost := (float64(inTokens)*inRate + float64(outTokens)*outRate) / 1_000_000.0
	return cost, true, ""
}

func (w *postgresWorker) executePendingRun(ctx context.Context, repo *store.Repository, inst *store.Installation, snap *store.Snapshot, run *store.Run) (string, bool, error) {
	// A complete snapshot with an empty patch is a known-empty review
	// (no changed files), not a pending fetch: run the engine over it.
	if run.State != review.StatePending || !snap.Complete {
		return "", false, nil
	}
	engineSnap := &snapshot.Snapshot{
		Source:      "github",
		Mode:        snapshot.ModeBase,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: snap.PatchDigest,
		Complete:    true,
		Patch:       snap.Patch,
	}
	for _, f := range patch.Parse(snap.Patch) {
		path := f.Path
		status := snapshot.FileModified
		switch {
		case path == "":
			path = f.OldPath
			status = snapshot.FileDeleted
		case f.OldPath == "":
			status = snapshot.FileAdded
		case f.OldPath != path:
			status = snapshot.FileRenamed
		}
		engineSnap.Files = append(engineSnap.Files, snapshot.File{
			Path:    path,
			OldPath: f.OldPath,
			Status:  status,
			Added:   len(f.Added),
		})
	}
	effPolicy, effSource := effectivePolicyWithLearnedRules(ctx, w.store, repo.WorkspaceID, repo.ID, w.policy, w.policySource)
	related := w.fetchRelatedContext(ctx, repo, inst, effPolicy)
	// The opt-in Parcelot bridge fetches and normalizes external scan
	// results before the review. A configured but unreachable or invalid
	// source marks the run explicitly incomplete, never silently clean.
	var parcelotSARIF []byte
	if w.parcelotConfig != nil {
		fetchCtx, cancel := context.WithTimeout(ctx, parcelot.RequestTimeout+5*time.Second)
		exp, fetchErr := parcelot.Load(fetchCtx, *w.parcelotConfig, w.parcelotClient)
		cancel()
		if fetchErr != nil {
			return w.failRunIncomplete(ctx, run, fmt.Sprintf("parcelot bridge fetch failed: %v", fetchErr), "parcelot=failed")
		}
		normalized, normErr := parcelot.Normalize(exp)
		if normErr != nil {
			return w.failRunIncomplete(ctx, run, fmt.Sprintf("parcelot bridge normalization failed: %v", normErr), "parcelot=invalid")
		}
		parcelotSARIF = normalized
	}
	var sarifInputs [][]byte
	if len(parcelotSARIF) > 0 {
		sarifInputs = append(sarifInputs, parcelotSARIF)
	}
	result := engine.Run(ctx, engineSnap, engine.Options{
		RunID:            string(run.ID),
		Provider:         w.provider,
		Policy:           effPolicy,
		PolicySource:     effSource,
		IssueContext:     toEngineIssueContext(snap.IssueContext),
		RelatedContext:   related.items,
		SARIFInput:       w.sarifInput,
		SARIFInputs:      sarifInputs,
		PRTitle:          snap.PRTitle,
		PRBody:           snap.PRBody,
		LinkedIssueCount: len(snap.IssueContext),
		HasPRMetadata:    snap.PullRequestNumber > 0,
	})
	// Record what the policy requested in run coverage: fetched files carry
	// bytes and digest, skipped files carry the refusal reason. Raw related
	// source is never persisted.
	if len(related.records) > 0 {
		result.Coverage.RelatedFiles = append(result.Coverage.RelatedFiles, related.records...)
	}
	// A provider run that promised related context must never read as clean
	// when files were refused or failed: flip it to incomplete with reasons.
	if len(related.reasons) > 0 {
		for _, reason := range related.reasons {
			result.IncompleteReasons = appendReasonUnique(result.IncompleteReasons, reason)
		}
		if result.State == review.StateCompleted {
			result.State = review.StateIncomplete
			result.Verdict = review.VerdictUnknown
		}
	}
	findings := make([]*store.Finding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		findings = append(findings, &store.Finding{
			RunID:       run.ID,
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
		})
	}
	for _, sf := range result.Suppressed {
		findings = append(findings, &store.Finding{
			RunID:             run.ID,
			Severity:          sf.Finding.Severity,
			Category:          sf.Finding.Category,
			Message:           sf.Finding.Message,
			Evidence:          sf.Finding.Evidence,
			Suggestions:       sf.Finding.Suggestions,
			Suppressed:        true,
			SuppressionReason: sf.Reason,
		})
	}
	if err := w.store.CompleteRun(ctx, run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, result.Unanchored, result.Docstrings, result.MergeRisk, result.PreMergeChecks, result.FinishingTouches, findings); err != nil {
		return "", false, fmt.Errorf("complete run: %w", err)
	}
	outboxSuffix := ""
	if len(w.outboxDests) > 0 {
		outboxSuffix = w.enqueueOutboxEvents(ctx, repo, snap, run, &result, parcelotSARIF)
	}
	if result.Usage != nil && w.provider != nil {
		costUSD, costKnown, unknownCostReason := 0.0, false, "provider usage not returned"
		if result.Usage.UsageKnown {
			costUSD, costKnown, unknownCostReason = providerCostFromEnv(result.Usage.InputTokens, result.Usage.OutputTokens)
		}
		usage := &store.RunUsage{
			Provider:          result.Usage.Provider,
			InputTokens:       result.Usage.InputTokens,
			OutputTokens:      result.Usage.OutputTokens,
			UsageKnown:        result.Usage.UsageKnown,
			UnknownReason:     result.Usage.UnknownReason,
			CostKnown:         costKnown,
			CostUSD:           costUSD,
			UnknownCostReason: unknownCostReason,
			Basis:             "provider",
		}
		if err := w.store.UpdateRunUsage(ctx, run.ID, usage); err != nil {
			return "", false, fmt.Errorf("update run usage: %w", err)
		}
	}
	suffix := fmt.Sprintf(" outcome=%s/%s", result.State, result.Verdict)
	if len(related.records) > 0 {
		suffix += fmt.Sprintf(" related=%d/%d", related.fetched, len(related.records))
	}
	suffix += outboxSuffix
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if w.publishGloballyEnabled && repo.PublishEnabled && w.autoPublishMode != "" && w.autoPublishMode != "off" && f != nil && snap.Complete && result.State == review.StateCompleted && snap.PullRequestNumber > 0 {
		suffix += w.autoPublish(ctx, repo, snap, run, &result, findings)
	}
	return suffix, true, nil
}

// failRunIncomplete marks a pending run explicitly incomplete with the given
// reason (never silently clean) and returns the outcome suffix.
func (w *postgresWorker) failRunIncomplete(ctx context.Context, run *store.Run, reason, suffix string) (string, bool, error) {
	if run.State == review.StatePending {
		if err := w.store.CompleteRun(ctx, run.ID, review.StateIncomplete, review.VerdictUnknown, review.Coverage{}, []string{reason}, nil, nil, nil, nil, nil, nil); err != nil {
			return "", false, fmt.Errorf("complete run incomplete: %w", err)
		}
	}
	return fmt.Sprintf(" outcome=incomplete/unknown %s", suffix), true, nil
}

// enqueueOutboxEvents enqueues signed outbound webhook deliveries for the
// completed run to every configured destination subscribed to each event.
// The returned suffix makes the outcome visible on the delivery line; the
// outbox never touches the publishing gates.
func (w *postgresWorker) enqueueOutboxEvents(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result, parcelotSARIF []byte) string {
	outboxStore, ok := w.store.(store.OutboxStore)
	if !ok {
		return " outbox=unavailable"
	}
	facts := outbox.Facts{
		RunID:             string(run.ID),
		SnapshotID:        string(snap.ID),
		Repository:        repo.FullName,
		BaseSHA:           snap.Base,
		HeadSHA:           snap.Head,
		State:             string(result.State),
		Verdict:           string(result.Verdict),
		PolicyRevision:    result.PolicyRevision,
		FilesSeen:         result.Coverage.FilesSeen,
		FilesAnalyzed:     result.Coverage.FilesAnalyzed,
		FilesSkipped:      len(result.Coverage.Skipped),
		IncompleteReasons: result.IncompleteReasons,
		Findings:          result.Findings,
		SuppressedCount:   len(result.Suppressed),
		Unanchored:        result.Unanchored,
		SARIFTools:        sarifToolsFromResult(result),
		SARIFDigest:       sarifInputsDigest(w.sarifInput, parcelotSARIF),
	}
	if result.MergeRisk != nil {
		facts.MergeRiskLevel = result.MergeRisk.Level
		facts.MergeRiskName = result.MergeRisk.LevelName
		facts.MergeRiskScore = result.MergeRisk.Score
	}
	n, err := outbox.EnqueueRunEvents(ctx, outboxStore, w.outboxDests, facts)
	if err != nil {
		return " outbox=error"
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" outbox=%d", n)
}

// sarifToolsFromResult derives the sorted external SARIF tool names present
// in a result from finding categories and unanchored records.
func sarifToolsFromResult(result *review.Result) []string {
	set := map[string]struct{}{}
	for _, f := range result.Findings {
		if strings.HasPrefix(f.Category, "sarif:") {
			parts := strings.SplitN(f.Category, ":", 3)
			if len(parts) >= 2 && parts[1] != "" {
				set[parts[1]] = struct{}{}
			}
		}
	}
	for _, u := range result.Unanchored {
		if u.Tool != "" {
			set[u.Tool] = struct{}{}
		}
	}
	tools := make([]string, 0, len(set))
	for t := range set {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	return tools
}

// sarifInputsDigest pins the exact external SARIF inputs of a run for the
// outbox sarif event payload.
func sarifInputsDigest(inputs ...[]byte) string {
	h := sha256.New()
	for _, input := range inputs {
		if len(input) == 0 {
			continue
		}
		_, _ = fmt.Fprintf(h, "%d:", len(input))
		_, _ = h.Write(input)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (w *postgresWorker) autoPublish(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result, findings []*store.Finding) string {
	f := w.forgeFor(store.ForgeFromContext(ctx))
	coordinator := publish.New(w.store, f)
	modes := []string{w.autoPublishMode}
	if w.autoPublishMode == "both" {
		modes = []string{"advisory_check", "review_comment"}
	}
	var notes []string
	for _, mode := range modes {
		var output *policy.OutputPolicy
		if w.policy != nil {
			output = w.policy.Output
		}
		intent, err := coordinator.Publish(ctx, publish.Request{
			RunID:         run.ID,
			Mode:          mode,
			Actor:         "worker",
			GlobalEnabled: w.publishGloballyEnabled,
			Output:        output,
		})
		if err != nil {
			if intent != nil && (intent.State == store.PublishStatePending || intent.State == store.PublishStateUnknown) {
				notes = append(notes, fmt.Sprintf("publish_pending=%s:%s", mode, intent.State))
				continue
			}
			notes = append(notes, fmt.Sprintf("publish_err=%s:%v", mode, err))
			continue
		}
		switch intent.State {
		case store.PublishStatePublished:
			notes = append(notes, fmt.Sprintf("publish=%s:%s", mode, intent.ExternalID))
		case store.PublishStatePending, store.PublishStateUnknown:
			notes = append(notes, fmt.Sprintf("publish_pending=%s:%s", mode, intent.State))
		default:
			notes = append(notes, fmt.Sprintf("publish_err=%s:%s", mode, intent.State))
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return " " + strings.Join(notes, " ")
}

// runUsage records the usage and cost basis for a pending run. The current
// provider adapter does not report token usage, so provider runs are stored
// as explicitly unknown with a reason instead of zero; deterministic runs
// have no provider usage and no attributable provider cost.
func runUsage(provider engine.Provider) *store.RunUsage {
	if provider == nil {
		return &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local run: no provider spend; infrastructure cost not attributed",
		}
	}
	return &store.RunUsage{
		Provider:          provider.ID(),
		Basis:             "provider",
		UsageKnown:        false,
		UnknownReason:     "provider usage not reported by the current adapter",
		CostKnown:         false,
		UnknownCostReason: "provider usage not reported by the current adapter",
	}
}

func (w *postgresWorker) ensureRun(ctx context.Context, snap *store.Snapshot, isNew bool) (*store.Run, error) {
	if !isNew {
		runs, err := w.store.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			return nil, fmt.Errorf("list runs: %w", err)
		}
		if len(runs) > 0 {
			latest := runs[len(runs)-1]
			if !snap.Complete || (latest.State != review.StateFailed && latest.State != review.StateIncomplete) {
				return latest, nil
			}
		}
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(w.policy),
		PolicySource:   w.policySource,
		Usage:          runUsage(w.provider),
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

// applyRepositoryRename updates owner/name/full_name for an immutable provider
// repository ID without losing snapshot or run history.
func (w *postgresWorker) applyRepositoryRename(ctx context.Context, deliveryID string, plan *forge.Plan) error {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get renamed repository: %w", err)
	}
	now := time.Now().UTC()
	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	prior.Owner = owner
	prior.Name = name
	prior.FullName = event.Repository.FullName
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return fmt.Errorf("update renamed repository: %w", err)
	}
	return nil
}

// applyRepositoryDelete deactivates one repository and cancels its pending runs.
func (w *postgresWorker) applyRepositoryDelete(ctx context.Context, deliveryID string, plan *forge.Plan) (int, error) {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get deleted repository: %w", err)
	}
	canceled, err := w.cancelPendingRunsForRepoCount(ctx, prior.ID)
	if err != nil {
		return canceled, err
	}
	now := time.Now().UTC()
	prior.AccessState = store.RepositoryInactive
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return canceled, fmt.Errorf("deactivate deleted repository: %w", err)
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
