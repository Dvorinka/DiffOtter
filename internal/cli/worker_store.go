package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/azuredevops"
	"github.com/Dvorinka/DiffOtter/internal/bitbucket"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/forgejo"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/gitlab"
	"github.com/Dvorinka/DiffOtter/internal/parcelot"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const shadowWorkspaceName = "shadow"

// errInstallationUnknown marks a delivery that arrived before its
// installation event was recorded. The worker retries it with backoff.
var errInstallationUnknown = errors.New("installation not registered")

type postgresWorker struct {
	store                  store.Store
	progress               workerProgressBuffer
	forge                  forge.Forge
	forges                 map[string]forge.Forge
	provider               engine.Provider
	supportVerifier        engine.SupportVerifier
	policy                 *policy.Policy
	policySource           string
	sarifInput             []byte
	parcelotConfig         *parcelot.Config
	parcelotClient         *http.Client
	outboxDests            []configstore.OutboxDestination
	publishGloballyEnabled bool
	autoPublishMode        string
	autoFixPR              bool
	dashboardURL           string
	watch                  bool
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
