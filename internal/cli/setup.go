package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const setupHTTPTimeout = 15 * time.Second

func printSetupUsage(w io.Writer) {
	write(w,
		"Usage: diffotter setup [--format text|json] [--dsn <dsn>] [--github-installation-id <id>] [--config <path>] [--interactive] [--write-config]",
		"",
		"Verify a DiffOtter instance is fully configured: AI provider (incl. fallback",
		"chain rules), GitHub App credentials (live JWT + optional installation token",
		"exchange), and Postgres migration state. Secrets are never printed.",
		"",
		"With --interactive, prompts for any missing values and writes them to the",
		"config file (.diffotter.config.json by default, or DIFFOTTER_CONFIG / --config),",
		"so no env vars are required. Without --interactive it verifies config file +",
		"env vars and reports status. Exit codes: 0 no failed checks, 1 a check failed,",
		"2 invalid input.",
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
		if err := promptInteractiveSetup(stdout, stderr, &resolved); err != nil {
			printf(stderr, "diffotter: interactive setup: %v\n", err)
			return 2
		}
		if *writeConfig {
			out := configstore.Config{
				ProviderURL:          resolved.ProviderURL,
				ProviderModel:        resolved.ProviderModel,
				ProviderAPIKey:       resolved.ProviderAPIKey,
				ProviderAllowPrivate: resolved.ProviderAllowPrivate,
				FallbackModels:       resolved.FallbackModels,
				FallbackURL:          resolved.FallbackURL,
				FallbackAPIKey:       resolved.FallbackAPIKey,
				GitHubAppID:          resolved.GitHubAppID,
				GitHubAppPrivateKey:  resolved.GitHubAppPrivateKey,
				GitHubWebhookSecret:  resolved.GitHubWebhookSecret,
				GitHubAPIBaseURL:     resolved.GitHubAPIBaseURL,
				GitHubInstallationID: resolved.GitHubInstallationID,
				DSN:                  resolved.DSN,
				PublishEnabled:       resolved.PublishEnabled,
				AutoPublishMode:      resolved.AutoPublishMode,
			}
			if err := configstore.Write(cfgPath, out); err != nil {
				printf(stderr, "diffotter: write config: %v\n", err)
				return 1
			}
			write(stdout, fmt.Sprintf("Config written to %s (0o600). Secrets are stored in this file; do not commit it.", cfgPath))
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var checks []doctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", Version+" (result schema v1)")

	checkProviderSetup(resolved, add)
	checkGitHubAppSetup(ctx, resolved, add)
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

// resolveSetupConfig merges config file values with env vars and CLI flags;
// env vars and explicit flags take precedence over the config file.
func resolveSetupConfig(fileCfg configstore.Config, dsnFlag string, instFlag int64) configstore.Config {
	s := configstore.Config{}

	s.ProviderURL = firstSet(os.Getenv("DIFFOTTER_PROVIDER_URL"), fileCfg.ProviderURL)
	s.ProviderModel = firstSet(os.Getenv("DIFFOTTER_PROVIDER_MODEL"), fileCfg.ProviderModel)
	if fileCfg.ProviderAPIKey != "" {
		s.ProviderAPIKey = fileCfg.ProviderAPIKey
	} else {
		s.ProviderAPIKey = os.Getenv("DIFFOTTER_PROVIDER_API_KEY")
	}
	s.ProviderAllowPrivate = envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP") || fileCfg.ProviderAllowPrivate
	s.FallbackModels = mergeStringSlice(envFallbackModelsRaw(), fileCfg.FallbackModels)
	s.FallbackURL = firstSet(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_URL"), fileCfg.FallbackURL)
	if fileCfg.FallbackAPIKey != "" {
		s.FallbackAPIKey = fileCfg.FallbackAPIKey
	} else {
		s.FallbackAPIKey = os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY")
	}

	s.GitHubAppID = firstSet(os.Getenv("DIFFOTTER_GITHUB_APP_ID"), fileCfg.GitHubAppID)
	s.GitHubAppPrivateKey = resolveAppPrivateKey(fileCfg, os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY"), os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE"))
	s.GitHubWebhookSecret = firstSet(os.Getenv("DIFFOTTER_GITHUB_WEBHOOK_SECRET"), fileCfg.GitHubWebhookSecret)
	s.GitHubAPIBaseURL = firstSet(os.Getenv("DIFFOTTER_GITHUB_API_URL"), fileCfg.GitHubAPIBaseURL)
	s.GitHubInstallationID = instFlag
	if s.GitHubInstallationID <= 0 {
		s.GitHubInstallationID = fileCfg.GitHubInstallationID
	}

	s.DSN = firstSet(dsnFlag, fileCfg.DSN, os.Getenv("DIFFOTTER_DSN"))

	s.PublishEnabled = envBool("DIFFOTTER_PUBLISH_ENABLED") || fileCfg.PublishEnabled
	s.AutoPublishMode = firstSet(autoPublishModeEnv(), fileCfg.AutoPublishMode)

	return s
}

func firstSet(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func formatInt64(v int64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatInt(v, 10)
}

func mergeStringSlice(envVal string, fileVals []string) []string {
	envParts := splitCSV(envVal)
	if len(envParts) > 0 {
		return envParts
	}
	return fileVals
}

// resolveAppPrivateKey resolves the private key: direct value wins, then the
// _FILE variant is read from disk. Config file value is checked before env.
func resolveAppPrivateKey(fileCfg configstore.Config, directEnv, fileEnv string) string {
	if fileCfg.GitHubAppPrivateKey != "" {
		return fileCfg.GitHubAppPrivateKey
	}
	if directEnv != "" {
		return directEnv
	}
	if fileEnv != "" {
		data, err := os.ReadFile(fileEnv)
		if err == nil {
			return string(data)
		}
	}
	return ""
}

// promptInteractiveSetup walks the operator through each setting, reading from
// stdin. Blank answers keep the current (config file / env) value.
func promptInteractiveSetup(stdout, stderr io.Writer, cfg *configstore.Config) error {
	rd := bufio.NewReader(os.Stdin)
	prompt := func(label, current string) (string, error) {
		display := current
		if isSecret(label) {
			display = "***"
		} else if display != "" {
			display = current
		}
		printf(stdout, "%s [%s]: ", label, display)
		line, err := rd.ReadString('\n')
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(strings.TrimRight(line, "\r\n")), nil
	}

	write(stdout, "diffotter setup — interactive configuration (blank keeps current value)")
	write(stdout, "")

	v, _ := prompt("AI provider URL (e.g. https://openrouter.ai/api/v1)", cfg.ProviderURL)
	if v != "" {
		cfg.ProviderURL = v
	}
	v, _ = prompt("AI model (e.g. devin/claude-sonnet-4-6)", cfg.ProviderModel)
	if v != "" {
		cfg.ProviderModel = v
	}
	v, _ = prompt("AI provider API key", cfg.ProviderAPIKey)
	if v != "" {
		cfg.ProviderAPIKey = v
	}
	v, _ = prompt("Fallback models (comma-separated, e.g. openrouter/mira-fallback)", strings.Join(cfg.FallbackModels, ","))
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
	line, _ := rd.ReadString('\n')
	if trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n")); trimmed != "" {
		cfg.ProviderAllowPrivate = strings.EqualFold(trimmed, "true")
	}

	write(stdout, "")
	write(stdout, "GitHub App:")
	v, _ = prompt("GitHub App ID", cfg.GitHubAppID)
	if v != "" {
		cfg.GitHubAppID = v
	}
	v, _ = prompt("GitHub App private key (or path to .pem file)", cfg.GitHubAppPrivateKey)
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
	v, _ = prompt("GitHub App installation ID (optional; for token exchange verification)", formatInt64(cfg.GitHubInstallationID))
	if v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.GitHubInstallationID = parsed
		}
	}

	write(stdout, "")
	write(stdout, "Database (Postgres):")
	v, _ = prompt("Postgres DSN (optional; local/demo modes do not need it)", cfg.DSN)
	if v != "" {
		cfg.DSN = v
	}

	write(stdout, "")
	write(stdout, "Publishing:")
	printf(stdout, "Enable publishing to GitHub? (true/false) [%t]: ", cfg.PublishEnabled)
	line, _ = rd.ReadString('\n')
	if trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n")); trimmed != "" {
		cfg.PublishEnabled = strings.EqualFold(trimmed, "true")
	}
	v, _ = prompt("Auto-publish mode (advisory_check|review_comment|both|off)", cfg.AutoPublishMode)
	if v != "" {
		cfg.AutoPublishMode = v
	}

	write(stdout, "")
	write(stdout, "Interactive setup complete. Run again without --interactive to verify,")
	write(stdout, "or pass --write-config to save to the config file now.")
	return nil
}

func isSecret(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "key") || strings.Contains(l, "secret") || strings.Contains(l, "token")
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
func checkProviderSetup(cfg configstore.Config, add func(name, status, detail string)) {
	endpoint := cfg.ProviderURL
	model := cfg.ProviderModel
	fallbacks := cfg.FallbackModels
	if endpoint == "" && model == "" && len(fallbacks) == 0 {
		add("provider", "warn", "not configured (offline deterministic review only); run diffotter setup --interactive to configure a provider")
		return
	}
	if endpoint == "" || model == "" {
		add("provider", "fail", "DIFFOTTER_PROVIDER_URL and DIFFOTTER_PROVIDER_MODEL must both be set (or configured via diffotter setup --interactive)")
		return
	}
	provider, err := buildOpenAIProvider(endpoint, model, cfg.ProviderAPIKey, defaultProviderTimeout, cfg.ProviderAllowPrivate, fallbacks, cfg.FallbackURL, cfg.FallbackAPIKey)
	if err != nil {
		add("provider", "fail", err.Error())
		return
	}
	detail := "endpoint configured; never sends the primary key to a different endpoint"
	if len(fallbacks) > 0 {
		detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(fallbacks))
	}
	if cfg.ProviderAllowPrivate {
		detail += "; private-LAN HTTP enabled (operator-controlled endpoints only)"
	}
	_ = provider
	add("provider", "ok", detail)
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
