package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const setupHTTPTimeout = 15 * time.Second

func printSetupUsage(w io.Writer) {
	write(w,
		"Usage: diffotter setup [--format text|json] [--dsn <dsn>] [--github-installation-id <id>] [--config <path>]",
		"",
		"Verify a DiffOtter instance is fully configured: AI provider (incl. fallback",
		"chain rules), GitHub App credentials (live JWT + optional installation token",
		"exchange), and Postgres migration state. Secrets are never printed.",
		"With GitHub credentials present this talks to the GitHub API; without them the",
		"GitHub checks report warn. Exit codes: 0 no failed checks, 1 a check failed,",
		"2 invalid input.",
	)
}

type setupReport struct {
	Healthy bool          `json:"healthy"`
	Version string        `json:"version"`
	Checks  []doctorCheck `json:"checks"`
}

// runSetup is the self-host configuration check: one command an operator runs
// after setting env vars to prove provider, GitHub App auth, and DB are wired.
func runSetup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printSetupUsage(stderr) }
	format := fs.String("format", "text", "")
	dsnFlag := fs.String("dsn", "", "")
	configFlag := fs.String("config", "", "")
	instFlag := fs.Int64("github-installation-id", 0, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	switch *format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	if *instFlag < 0 {
		write(stderr, "diffotter: --github-installation-id must be positive")
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var checks []doctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", Version+" (result schema v1)")

	checkProviderSetup(ctx, add)
	checkGitHubAppSetup(ctx, *instFlag, add)
	checkDatabaseSetup(ctx, strings.TrimSpace(*dsnFlag), add)
	if strings.TrimSpace(*configFlag) != "" {
		if _, _, err := loadPolicy(strings.TrimSpace(*configFlag)); err != nil {
			add("policy", "fail", err.Error())
		} else {
			add("policy", "ok", "policy file loads")
		}
	}
	// Publishing posture is informational: an operator should see it explicitly.
	publishNote := "publish disabled (shadow)"
	if envBool("DIFFOTTER_PUBLISH_ENABLED") {
		publishNote = "publish globally enabled; per-repo opt-in still required; auto-publish mode: " + autoPublishModeEnv()
	}
	add("publishing", "ok", publishNote)

	healthy := true
	for _, c := range checks {
		if c.Status == "fail" {
			healthy = false
		}
	}
	report := setupReport{Healthy: healthy, Version: Version, Checks: checks}
	if *format == "json" {
		data, err := json.Marshal(report)
		if err != nil {
			printf(stderr, "diffotter: encode setup report: %v\n", err)
			return 2
		}
		write(stdout, string(data))
	} else {
		for _, c := range checks {
			printf(stdout, "%s %s: %s\n", c.Status, c.Name, c.Detail)
		}
		if healthy {
			write(stdout, "setup: ok (warnings above are optional configuration)")
		} else {
			write(stdout, "setup: FAILED checks above")
		}
	}
	if !healthy {
		return 1
	}
	return 0
}

func autoPublishModeEnv() string {
	m := strings.ToLower(strings.TrimSpace(os.Getenv("DIFFOTTER_AUTO_PUBLISH_MODE")))
	if m == "" {
		return "off"
	}
	return m
}

// checkProviderSetup validates endpoint/model/fallback wiring by constructing
// the provider chain (no request is sent), so misconfigurations such as a
// primary key reused across endpoints fail here instead of at review time.
func checkProviderSetup(_ context.Context, add func(name, status, detail string)) {
	endpoint := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_URL"))
	model := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_MODEL"))
	fallbacks := splitCSV(envFallbackModelsRaw())
	if endpoint == "" && model == "" && len(fallbacks) == 0 {
		add("provider", "warn", "not configured (offline deterministic review only); set DIFFOTTER_PROVIDER_URL + DIFFOTTER_PROVIDER_MODEL for model review")
		return
	}
	if endpoint == "" || model == "" {
		add("provider", "fail", "DIFFOTTER_PROVIDER_URL and DIFFOTTER_PROVIDER_MODEL must both be set")
		return
	}
	apiKey := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY"))
	fbURL := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_URL"))
	fbKey := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY"))
	provider, err := buildOpenAIProvider(endpoint, model, apiKey, defaultProviderTimeout, envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP"), fallbacks, fbURL, fbKey)
	if err != nil {
		add("provider", "fail", err.Error())
		return
	}
	detail := "endpoint configured; never sends the primary key to a different endpoint"
	if len(fallbacks) > 0 {
		detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(fallbacks))
	}
	if envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP") {
		detail += "; private-LAN HTTP enabled (operator-controlled endpoints only)"
	}
	_ = provider
	add("provider", "ok", detail)
}

// checkGitHubAppSetup parses the App private key, mints a JWT, and verifies it
// against GET /app. With an installation ID it also exchanges an installation
// token and lists its repositories, proving end-to-end GitHub read access.
func checkGitHubAppSetup(ctx context.Context, installationID int64, add func(name, status, detail string)) {
	appID := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_APP_ID"))
	if appID == "" {
		add("github-app", "warn", "not configured; set DIFFOTTER_GITHUB_APP_ID + DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE to enable GitHub shadow mode")
		return
	}
	keyPEM := os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY")
	if keyPEM == "" {
		keyFile := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE"))
		if keyFile == "" {
			add("github-app", "fail", "DIFFOTTER_GITHUB_APP_ID is set but no DIFFOTTER_GITHUB_APP_PRIVATE_KEY or DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE")
			return
		}
		data, err := os.ReadFile(keyFile)
		if err != nil {
			add("github-app", "fail", fmt.Sprintf("read GitHub App private key file: %v", err))
			return
		}
		keyPEM = string(data)
	}
	key, err := github.ParseAppPrivateKey([]byte(keyPEM))
	if err != nil {
		add("github-app", "fail", err.Error())
		return
	}
	baseURL := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_API_URL"))
	if baseURL == "" {
		baseURL = github.DefaultAPIBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	source := &github.AppTokenSource{BaseURL: baseURL, AppID: appID, PrivateKey: key}
	jwt, err := source.MintJWT()
	if err != nil {
		add("github-app", "fail", fmt.Sprintf("mint app JWT: %v", err))
		return
	}
	client := &http.Client{Timeout: setupHTTPTimeout}
	appName, status, err := setupGitHubGet(ctx, client, baseURL+"/app", jwt)
	if err != nil {
		add("github-app", "fail", fmt.Sprintf("GET /app: %v", err))
		return
	}
	if status != http.StatusOK {
		add("github-app", "fail", fmt.Sprintf("GET /app returned HTTP %d (check App ID and private key pair)", status))
		return
	}
	add("github-app", "ok", fmt.Sprintf("GitHub accepted JWT for app %q (id %s)", appName, appID))

	if installationID <= 0 {
		add("github-installation", "warn", "skipped; pass --github-installation-id to verify installation token exchange")
		return
	}
	token, err := source.Token(ctx, installationID)
	if err != nil {
		add("github-installation", "fail", fmt.Sprintf("exchange installation token: %v", err))
		return
	}
	_, status, err = setupGitHubGet(ctx, client, baseURL+"/installation/repositories?per_page=1", token)
	if err != nil {
		add("github-installation", "fail", fmt.Sprintf("GET /installation/repositories: %v", err))
		return
	}
	if status != http.StatusOK {
		add("github-installation", "fail", fmt.Sprintf("installation token rejected by GitHub API (HTTP %d)", status))
		return
	}
	add("github-installation", "ok", fmt.Sprintf("installation %d token exchange and repository read OK", installationID))
}

// setupGitHubGet performs one authenticated GET and returns the app "name"
// field when present (used for /app), the HTTP status, and any transport error.
func setupGitHubGet(ctx context.Context, client *http.Client, url, bearer string) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	_ = json.Unmarshal(body, &parsed)
	name := parsed.Name
	if name == "" {
		name = parsed.Slug
	}
	return name, resp.StatusCode, nil
}

func checkDatabaseSetup(ctx context.Context, dsn string, add func(name, status, detail string)) {
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("DIFFOTTER_DSN"))
	}
	if dsn == "" {
		add("database", "warn", "no --dsn or DIFFOTTER_DSN; skipped (local/demo modes do not need Postgres)")
		return
	}
	store, err := postgres.Open(dsn)
	if err != nil {
		add("database", "fail", err.Error())
		return
	}
	defer func() { _ = store.Close() }()
	stats, err := store.DBStats(ctx)
	if err != nil {
		add("database", "fail", err.Error())
		return
	}
	if stats.PendingMigrations > 0 {
		add("database", "fail", fmt.Sprintf("%d migration(s) pending; run diffotter migrate --dsn ... or start with --auto-migrate", stats.PendingMigrations))
		return
	}
	add("database", "ok", fmt.Sprintf("migrations current (%d applied), %d pending deliveries", stats.AppliedMigrations, stats.PendingDeliveries))
}
