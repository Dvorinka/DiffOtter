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
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const setupHTTPTimeout = 15 * time.Second

func printSetupUsage(w io.Writer) {
	write(w,
		"Usage: diffotter setup [--format text|json] [--dsn <dsn>] [--github-installation-id <id>] [--config <path>] [--interactive] [--write-config]",
		"",
		"Verify a DiffOtter instance is fully configured: AI provider (incl. fallback",
		"chain rules), optional advisory supporting decision model, GitHub App",
		"credentials (live JWT + optional installation token exchange), webhook",
		"secret, API bearer token posture, and Postgres migration state. Secrets",
		"are never printed.",
		"",
		"With --interactive, prompts for any missing values and writes them to the",
		"config file (.diffotter.config.json by default, or DIFFOTTER_CONFIG / --config),",
		"so no env vars are required. Without --interactive it verifies config file +",
		"env vars (flags > env > file) and reports status. Team mode is opt-in",
		"with DIFFOTTER_TEAM_MODE=true plus Postgres and DIFFOTTER_API_TOKEN;",
		"manage scoped principals with `diffotter principal create|grant|list|revoke`.",
		"Exit codes: 0 no failed checks, 1 a check failed, 2 invalid input.",
	)
}

type setupReport struct {
	Healthy bool          `json:"healthy"`
	Version string        `json:"version"`
	Checks  []doctorCheck `json:"checks"`
}

// runSetup is the self-host configuration check: one command an operator runs
// after setting env vars (or via --interactive) to prove provider, GitHub App
// auth, and DB are wired.
func runSetup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printSetupUsage(stderr) }
	format := fs.String("format", "text", "")
	dsnFlag := fs.String("dsn", "", "")
	configFlag := fs.String("config", "", "")
	instFlag := fs.Int64("github-installation-id", 0, "")
	interactive := fs.Bool("interactive", false, "")
	writeConfig := fs.Bool("write-config", false, "")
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

	cfgPath := strings.TrimSpace(*configFlag)
	if cfgPath == "" {
		cfgPath = configstore.DefaultPath()
	}

	fileCfg, err := configstore.Read(cfgPath)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	resolved := resolveSetupConfig(fileCfg, *dsnFlag, *instFlag)

	if *interactive {
		if err := promptInteractiveSetup(stdout, &resolved); err != nil {
			printf(stderr, "diffotter: interactive setup: %v\n", err)
			return 2
		}
		if err := configstore.Validate(resolved); err != nil {
			printf(stderr, "diffotter: invalid config: %v\n", err)
			return 2
		}
		if *writeConfig {
			if err := configstore.Write(cfgPath, resolved); err != nil {
				printf(stderr, "diffotter: write config: %v\n", err)
				return 1
			}
			printf(stdout, "Config written to %s (0o600). Secrets are stored in this file; do not commit it.\n", cfgPath)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var checks []doctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", Version+" (result schema v1)")

	if err := configstore.Validate(resolved); err != nil {
		add("config", "fail", err.Error())
	} else {
		add("config", "ok", fmt.Sprintf("resolved from %s (flags > env > file)", filepath.Base(cfgPath)))
	}
	checkProviderSetup(resolved, add)
	checkSupportSetup(resolved, add)
	checkGitHubAppSetup(ctx, resolved, add)
	if strings.TrimSpace(resolved.GitHubWebhookSecret) != "" {
		add("webhook-secret", "ok", "webhook secret configured (value redacted)")
	} else {
		add("webhook-secret", "warn", "not configured; required before running webhook serve")
	}
	if strings.TrimSpace(resolved.APIToken) != "" {
		add("api-token", "ok", "bearer auth enabled for API and Review Desk (value redacted)")
	} else {
		add("api-token", "warn", "not configured; API runs unauthenticated (loopback dev only)")
	}
	checkDatabaseSetup(ctx, resolved.DSN, add)
	publishNote := "publish disabled (shadow)"
	if resolved.PublishEnabled {
		publishNote = "publish globally enabled; per-repo opt-in still required; auto-publish mode: " + resolved.AutoPublishMode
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

// resolveSetupConfig merges config file, env vars, and CLI flags with strict
// precedence: flags > env > config file.
func resolveSetupConfig(fileCfg configstore.Config, dsnFlag string, instFlag int64) configstore.Config {
	s := configstore.ResolveEnv(fileCfg)
	if strings.TrimSpace(dsnFlag) != "" {
		s.DSN = strings.TrimSpace(dsnFlag)
	}
	if instFlag > 0 {
		s.GitHubInstallationID = instFlag
	}
	return s
}

func formatInt64(v int64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatInt(v, 10)
}

// promptInteractiveSetup walks the operator through each setting, reading from
// stdin. Blank answers keep the current (config file / env) value.
func promptInteractiveSetup(stdout io.Writer, cfg *configstore.Config) error {
	rd := newLineReader(os.Stdin)
	prompt := func(label, current string) (string, error) {
		display := current
		if isSecret(label) {
			if current != "" {
				display = configstore.RedactedPlaceholder
			} else {
				display = ""
			}
		}
		printf(stdout, "%s [%s]: ", label, display)
		line, err := rd.readLine()
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimSpace(strings.TrimRight(line, "\r\n")), nil
	}

	write(stdout, "diffotter setup - interactive configuration (blank keeps current value)")
	write(stdout, "")

	v, _ := prompt("AI provider URL (e.g. http://127.0.0.1:11434/v1/chat/completions)", cfg.ProviderURL)
	if v != "" {
		cfg.ProviderURL = v
	}
	v, _ = prompt("AI model (e.g. qwen2.5-coder:32b)", cfg.ProviderModel)
	if v != "" {
		cfg.ProviderModel = v
	}
	v, _ = prompt("AI provider API key", cfg.ProviderAPIKey)
	if v != "" {
		cfg.ProviderAPIKey = v
	}
	v, _ = prompt("Fallback models (comma-separated, e.g. llama3.3:70b)", strings.Join(cfg.FallbackModels, ","))
	if v != "" {
		cfg.FallbackModels = splitCSV(v)
	}
	v, _ = prompt("Fallback provider URL (optional)", cfg.FallbackURL)
	if v != "" {
		cfg.FallbackURL = v
	}
	v, _ = prompt("Fallback API key (optional; required if fallback URL differs from primary)", cfg.FallbackAPIKey)
	if v != "" {
		cfg.FallbackAPIKey = v
	}
	printf(stdout, "Allow plain HTTP to private LAN IPs? (true/false) [%t]: ", cfg.ProviderAllowPrivate)
	if line, _ := rd.readLine(); strings.TrimSpace(strings.TrimRight(line, "\r\n")) != "" {
		cfg.ProviderAllowPrivate = strings.EqualFold(strings.TrimSpace(line), "true")
	}

	write(stdout, "")
	write(stdout, "Supporting decision model (optional, advisory only):")
	v, _ = prompt("Support provider (jev|decisions, blank for none)", cfg.SupportProvider)
	if v != "" {
		cfg.SupportProvider = strings.ToLower(v)
	}
	v, _ = prompt("Support URL (optional; jev defaults to OpenRouter Decisions)", cfg.SupportURL)
	if v != "" {
		cfg.SupportURL = v
	}
	v, _ = prompt("Support model (e.g. jev or typesafe/jev-1.14)", cfg.SupportModel)
	if v != "" {
		cfg.SupportModel = v
	}
	v, _ = prompt("Support API key", cfg.SupportAPIKey)
	if v != "" {
		cfg.SupportAPIKey = v
	}
	zdrDisplay := true
	if cfg.SupportZDR != nil {
		zdrDisplay = *cfg.SupportZDR
	}
	printf(stdout, "Strict ZDR routing? (true/false) [%t]: ", zdrDisplay)
	if line, _ := rd.readLine(); strings.TrimSpace(strings.TrimRight(line, "\r\n")) != "" {
		zdr := strings.EqualFold(strings.TrimSpace(line), "true")
		cfg.SupportZDR = &zdr
	}
	v, _ = prompt("Support provider allowlist (comma-separated, optional)", strings.Join(cfg.SupportProviderOnly, ","))
	if v != "" {
		cfg.SupportProviderOnly = splitCSV(v)
	}
	printf(stdout, "Support: allow plain HTTP to private LAN IPs? (true/false) [%t]: ", cfg.SupportAllowPrivate)
	if line, _ := rd.readLine(); strings.TrimSpace(strings.TrimRight(line, "\r\n")) != "" {
		cfg.SupportAllowPrivate = strings.EqualFold(strings.TrimSpace(line), "true")
	}

	write(stdout, "")
	write(stdout, "GitHub App:")
	v, _ = prompt("GitHub App ID (e.g. 123456)", cfg.GitHubAppID)
	if v != "" {
		cfg.GitHubAppID = v
	}
	v, _ = prompt("GitHub App private key (PEM or path to .pem file)", cfg.GitHubAppPrivateKey)
	if v != "" {
		if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") || strings.HasPrefix(v, "../") || strings.Contains(v, ".pem") {
			if data, err := os.ReadFile(v); err == nil {
				cfg.GitHubAppPrivateKey = string(data)
			} else {
				cfg.GitHubAppPrivateKey = v
			}
		} else {
			cfg.GitHubAppPrivateKey = v
		}
	}
	v, _ = prompt("GitHub webhook secret", cfg.GitHubWebhookSecret)
	if v != "" {
		cfg.GitHubWebhookSecret = v
	}
	v, _ = prompt("GitHub API base URL (default https://api.github.com)", cfg.GitHubAPIBaseURL)
	if v != "" {
		cfg.GitHubAPIBaseURL = v
	}
	v, _ = prompt("GitHub App installation ID (optional, e.g. 98765432)", formatInt64(cfg.GitHubInstallationID))
	if v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.GitHubInstallationID = parsed
		}
	}

	write(stdout, "")
	write(stdout, "Database and API:")
	v, _ = prompt("Postgres DSN (optional; local/demo modes do not need it)", configstore.RedactDSN(cfg.DSN))
	if v != "" && v != configstore.RedactDSN(cfg.DSN) {
		cfg.DSN = v
	}
	v, _ = prompt("API bearer token (recommended outside loopback dev)", cfg.APIToken)
	if v != "" {
		cfg.APIToken = v
	}
	v, _ = prompt("API base URL (optional, e.g. http://127.0.0.1:8080)", cfg.APIBaseURL)
	if v != "" {
		cfg.APIBaseURL = v
	}

	write(stdout, "")
	write(stdout, "Publishing:")
	printf(stdout, "Enable publishing to GitHub? (true/false) [%t]: ", cfg.PublishEnabled)
	if line, _ := rd.readLine(); strings.TrimSpace(strings.TrimRight(line, "\r\n")) != "" {
		cfg.PublishEnabled = strings.EqualFold(strings.TrimSpace(line), "true")
	}
	v, _ = prompt("Auto-publish mode (off|advisory_check|review_comment|both)", cfg.AutoPublishMode)
	if v != "" {
		cfg.AutoPublishMode = strings.ToLower(v)
	}

	write(stdout, "")
	write(stdout, "Interactive setup complete. Run again without --interactive to verify,")
	write(stdout, "or pass --write-config to save to the config file now.")
	return nil
}

type lineReader struct {
	r *os.File
}

func newLineReader(f *os.File) *lineReader { return &lineReader{r: f} }

func (l *lineReader) readLine() (string, error) {
	var buf []byte
	var one [1]byte
	for {
		n, err := l.r.Read(one[:])
		if n > 0 {
			buf = append(buf, one[0])
			if one[0] == '\n' {
				return string(buf), nil
			}
		}
		if err != nil {
			return string(buf), err
		}
	}
}

func isSecret(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "key") || strings.Contains(l, "secret") || strings.Contains(l, "token")
}

// checkProviderSetup validates endpoint/model/fallback wiring by constructing
// the provider chain (no request is sent), so misconfigurations such as a
// primary key reused across endpoints fail here instead of at review time.
func checkProviderSetup(cfg configstore.Config, add func(name, status, detail string)) {
	endpoint := cfg.ProviderURL
	model := cfg.ProviderModel
	fallbacks := cfg.FallbackModels
	if endpoint == "" && model == "" && len(fallbacks) == 0 && len(cfg.ProviderRoutes) == 0 && !cfg.ProviderFreeOnly {
		add("provider", "warn", "not configured (offline deterministic review only); run diffotter setup --interactive to configure a provider")
		return
	}
	if endpoint == "" || model == "" {
		add("provider", "fail", "DIFFOTTER_PROVIDER_URL and DIFFOTTER_PROVIDER_MODEL must both be set (or configured via diffotter setup --interactive)")
		return
	}
	provider, err := engine.BuildProviderChain(engine.ProviderChainConfig{
		Endpoint:         endpoint,
		Model:            model,
		APIKey:           cfg.ProviderAPIKey,
		Timeout:          defaultProviderTimeout,
		AllowPrivateHTTP: cfg.ProviderAllowPrivate,
		FreeOnly:         cfg.ProviderFreeOnly,
		Routes:           cfg.ProviderRoutes,
		FallbackModels:   fallbacks,
		FallbackEndpoint: cfg.FallbackURL,
		FallbackAPIKey:   cfg.FallbackAPIKey,
	})
	if err != nil {
		add("provider", "fail", err.Error())
		return
	}
	detail := "endpoint configured; never sends the primary key to a different endpoint"
	if len(cfg.ProviderRoutes) > 0 {
		detail = fmt.Sprintf("endpoint configured with %d route node(s)", len(cfg.ProviderRoutes))
	} else if len(fallbacks) > 0 {
		detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(fallbacks))
	}
	if cfg.ProviderFreeOnly {
		detail += "; free-only zero-price policy enforced"
	}
	if cfg.ProviderAllowPrivate {
		detail += "; private-LAN HTTP enabled (operator-controlled endpoints only)"
	}
	_ = provider
	add("provider", "ok", detail)
}

// checkSupportSetup validates the optional advisory supporting decision model
// configuration without sending any request.
func checkSupportSetup(cfg configstore.Config, add func(name, status, detail string)) {
	if cfg.ProviderFreeOnly && supportSettingsConfigured(cfg) {
		add("support-model", "fail", "support model is disabled in provider free-only mode (no paid support paths)")
		return
	}
	verifier, err := buildSupportVerifier(supportBuildConfig{
		Provider:         cfg.SupportProvider,
		URL:              cfg.SupportURL,
		Model:            cfg.SupportModel,
		APIKey:           cfg.SupportAPIKey,
		ProviderAPIKey:   cfg.ProviderAPIKey,
		ProviderURL:      cfg.ProviderURL,
		AllowPrivateHTTP: cfg.SupportAllowPrivate,
		ZDR:              cfg.SupportZDR,
		ProviderOnly:     cfg.SupportProviderOnly,
	})
	if err != nil {
		add("support-model", "fail", err.Error())
		return
	}
	if verifier == nil {
		add("support-model", "warn", "not configured (optional advisory-only; deterministic review unchanged)")
		return
	}
	add("support-model", "ok", fmt.Sprintf("configured (%s; advisory only; never suppresses findings or changes verdicts)", verifier.ID()))
}

// checkGitHubAppSetup parses the App private key, mints a JWT, and verifies it
// against GET /app. With an installation ID it also exchanges an installation
// token and lists its repositories, proving end-to-end GitHub read access.
func checkGitHubAppSetup(ctx context.Context, cfg configstore.Config, add func(name, status, detail string)) {
	appID := cfg.GitHubAppID
	if appID == "" {
		add("github-app", "warn", "not configured; run diffotter setup --interactive to configure GitHub App credentials")
		return
	}
	keyPEM := cfg.GitHubAppPrivateKey
	if keyPEM == "" {
		add("github-app", "fail", "GitHub App ID is set but no private key (set DIFFOTTER_GITHUB_APP_PRIVATE_KEY or configure via diffotter setup --interactive)")
		return
	}
	key, err := github.ParseAppPrivateKey([]byte(keyPEM))
	if err != nil {
		add("github-app", "fail", err.Error())
		return
	}
	baseURL := cfg.GitHubAPIBaseURL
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
	client := forge.NoRedirectHTTPClient(nil, setupHTTPTimeout)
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

	if cfg.GitHubInstallationID <= 0 {
		add("github-installation", "warn", "skipped; pass --github-installation-id to verify installation token exchange")
		return
	}
	token, err := source.Token(ctx, cfg.GitHubInstallationID)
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
	add("github-installation", "ok", fmt.Sprintf("installation %d token exchange and repository read OK", cfg.GitHubInstallationID))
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
	req.Header.Set("X-GitHub-Api-Version", github.APIVersion)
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
		add("database", "warn", "no DSN configured (or configured via diffotter setup --interactive); skipped (local/demo modes do not need Postgres)")
		return
	}
	store, err := postgres.Open(dsn)
	if err != nil {
		add("database", "fail", redactedDSNError(err, dsn))
		return
	}
	defer func() { _ = store.Close() }()
	stats, err := store.DBStats(ctx)
	if err != nil {
		add("database", "fail", redactedDSNError(err, dsn))
		return
	}
	if stats.PendingMigrations > 0 {
		add("database", "fail", fmt.Sprintf("%d migration(s) pending; run diffotter migrate --dsn ... or start with --auto-migrate", stats.PendingMigrations))
		return
	}
	add("database", "ok", fmt.Sprintf("migrations current (%d applied), %d pending deliveries", stats.AppliedMigrations, stats.PendingDeliveries))
}
