package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const doctorOnlineTimeout = 5 * time.Second

func printDoctorUsage(w io.Writer) {
	write(w,
		"Usage: diffotter doctor [--online] [--offline] [--config <path>] [--dsn <dsn>] [--format text|json]",
		"",
		"Report local Git, policy, database, provider, and support model configuration",
		"problems with redacted diagnostics. Offline by default; --online adds a",
		"reachability dial to the configured provider host without sending any request",
		"or credentials.",
		"--offline audits the effective configuration and fails when any outbound",
		"egress is configured (provider endpoint or key, fallback chain, supporting",
		"decision model, forge tokens or API URL overrides, OIDC issuer, publishing,",
		"the Parcelot bridge or outbox webhook destinations, or a non-loopback",
		"database or API base URL). --online and --offline are mutually exclusive.",
		"--dsn checks Postgres connectivity, migration readiness, and delivery queue depth.",
		"Exit codes: 0 no failed checks, 1 one or more checks failed, 2 invalid input.",
	)
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type doctorReport struct {
	Healthy        bool          `json:"healthy"`
	PolicyRevision string        `json:"policyRevision,omitempty"`
	Checks         []doctorCheck `json:"checks"`
}

func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printDoctorUsage(stderr) }

	online := fs.Bool("online", false, "")
	offline := fs.Bool("offline", false, "")
	config := fs.String("config", "", "")
	dsn := fs.String("dsn", "", "")
	format := fs.String("format", "text", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *online && *offline {
		write(stderr, "diffotter: --online and --offline are mutually exclusive")
		return 2
	}
	switch *format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	configSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configSet = true
		}
	})
	configPath := strings.TrimSpace(*config)
	if configSet && configPath == "" {
		write(stderr, "diffotter: --config requires a non-empty path")
		return 2
	}

	report := doctorReport{Healthy: true, Checks: []doctorCheck{}}
	add := func(name, status, detail string) {
		report.Checks = append(report.Checks, doctorCheck{Name: name, Status: status, Detail: detail})
		if status == "fail" {
			report.Healthy = false
		}
	}

	status, detail := doctorGitCheck()
	add("git", status, detail)
	if _, statErr := os.Stat(profilesPath()); statErr == nil || strings.TrimSpace(os.Getenv("DIFFOTTER_PROFILES_FILE")) != "" {
		if pf, err := loadProfiles(); err != nil {
			add("profiles", "fail", "profiles file is invalid; repair it or run `diffotter profile list`")
		} else if len(pf.Profiles) == 0 {
			add("profiles", "warn", "no server profiles configured (run `diffotter login --server <url>`)")
		} else {
			current := selectedProfileName("", pf)
			stored := 0
			for _, p := range pf.Profiles {
				if strings.TrimSpace(p.Token) != "" {
					stored++
				}
			}
			add("profiles", "ok", fmt.Sprintf("%d profile(s), current=%s, tokensStored=%d (tokens never printed)", len(pf.Profiles), current, stored))
		}
	}
	status, detail = doctorWorktreeCheck()
	add("worktree", status, detail)
	activePolicy, _, policyErr := loadPolicy(configPath)
	if policyErr != nil {
		add("policy", "fail", policyErr.Error())
	} else if activePolicy == nil {
		add("policy", "ok", "none (built-in defaults)")
		report.PolicyRevision = engine.PolicyRevisionFor(nil)
	} else {
		add("policy", "ok", "valid policy loaded")
		report.PolicyRevision = engine.PolicyRevisionFor(activePolicy)
	}

	opCfg, _ := configstore.LoadEffective("")
	endpoint := opCfg.ProviderURL
	allowPrivateHTTP := opCfg.ProviderAllowPrivate
	fallbackModels := opCfg.FallbackModels
	apiKey := opCfg.ProviderAPIKey
	auth := "API key not attached"
	if apiKey != "" {
		auth = "API key attached (DIFFOTTER_PROVIDER_API_KEY)"
	}
	var endpointURL *url.URL
	if endpoint == "" && !opCfg.ProviderFreeOnly && len(opCfg.ProviderRoutes) == 0 {
		add("provider", "ok", "not configured (offline deterministic review only); "+auth)
	} else {
		var providerErr error
		if opCfg.ProviderModel != "" || opCfg.ProviderFreeOnly || len(opCfg.ProviderRoutes) > 0 {
			_, providerErr = engine.BuildProviderChain(engine.ProviderChainConfig{
				Endpoint:         endpoint,
				Model:            opCfg.ProviderModel,
				APIKey:           apiKey,
				AllowPrivateHTTP: allowPrivateHTTP,
				FreeOnly:         opCfg.ProviderFreeOnly,
				Routes:           opCfg.ProviderRoutes,
				FallbackModels:   fallbackModels,
				FallbackEndpoint: opCfg.FallbackURL,
				FallbackAPIKey:   opCfg.FallbackAPIKey,
			})
		} else {
			_, providerErr = engine.NewOpenAICompatible(engine.OpenAIConfig{
				Endpoint:         endpoint,
				Model:            "doctor",
				APIKey:           apiKey,
				AllowPrivateHTTP: allowPrivateHTTP,
			})
		}
		if providerErr != nil {
			add("provider", "fail", fmt.Sprintf("%s; %s", providerErr.Error(), auth))
		} else {
			parsed, parseErr := url.Parse(endpoint)
			if parseErr == nil {
				endpointURL = parsed
			}
			extra := ""
			if allowPrivateHTTP {
				extra += "; private HTTP enabled"
			}
			if len(opCfg.ProviderRoutes) > 0 {
				extra += fmt.Sprintf("; %d route node(s)", len(opCfg.ProviderRoutes))
			} else if len(fallbackModels) > 0 {
				extra += fmt.Sprintf("; %d fallback model(s)", len(fallbackModels))
			}
			if opCfg.ProviderFreeOnly {
				extra += "; free-only zero-price policy enforced"
			}
			add("provider", "ok", fmt.Sprintf("endpoint configured for %s; %s%s", endpoint, auth, extra))
		}
	}

	verifier, supportErr := buildSupportVerifier(supportBuildConfig{
		Provider:         opCfg.SupportProvider,
		URL:              opCfg.SupportURL,
		Model:            opCfg.SupportModel,
		APIKey:           opCfg.SupportAPIKey,
		ProviderAPIKey:   opCfg.ProviderAPIKey,
		ProviderURL:      opCfg.ProviderURL,
		Timeout:          0,
		MaxFindings:      0,
		AllowPrivateHTTP: opCfg.SupportAllowPrivate,
		ZDR:              opCfg.SupportZDR,
		ProviderOnly:     opCfg.SupportProviderOnly,
	})
	if supportErr != nil {
		add("support-model", "fail", supportErr.Error())
	} else if verifier == nil {
		add("support-model", "ok", "not configured (opt-in advisory support disabled; zero egress)")
	} else {
		add("support-model", "ok", fmt.Sprintf("configured (%s; advisory only; no request sent)", verifier.ID()))
	}

	dsnValue := strings.TrimSpace(*dsn)
	if dsnValue == "" {
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if dsnValue != "" {
		if *offline && !dsnHostIsLocal(dsnValue) {
			add("database", "fail", "skipped live connection in --offline mode: non-loopback database DSN configured")
		} else {
			status, detail := doctorDatabaseCheck(dsnValue)
			add("database", status, detail)
		}
	}

	if *online {
		if endpointURL == nil {
			add("online", "warn", "no valid provider endpoint configured; reachability not checked")
		} else {
			status, detail := doctorOnlineCheck(endpointURL)
			add("online", status, detail)
		}
	}

	if *offline {
		findings := doctorEgressFindings(opCfg, dsnValue)
		if len(findings) == 0 {
			add("egress", "ok", "no outbound connection configured; deterministic local review has zero egress")
		} else {
			add("egress", "fail", "outbound egress configured: "+strings.Join(findings, "; "))
		}
	}

	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			printf(stderr, "diffotter: write doctor report: %v\n", err)
			return 2
		}
	} else {
		var b strings.Builder
		b.WriteString("DiffOtter doctor\n")
		for _, check := range report.Checks {
			fmt.Fprintf(&b, "[%s] %s: %s\n", check.Status, check.Name, cleanText(check.Detail))
		}
		if report.Healthy {
			b.WriteString("result: healthy\n")
		} else {
			b.WriteString("result: problems found\n")
		}
		if _, err := io.WriteString(stdout, b.String()); err != nil {
			printf(stderr, "diffotter: write doctor report: %v\n", err)
			return 2
		}
	}
	if !report.Healthy {
		return 1
	}
	return 0
}

func doctorDatabaseCheck(dsn string) (string, string) {
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		return "fail", "postgres unreachable: " + redactedDSNError(err, dsn)
	}
	defer func() { _ = pgStore.Close() }()
	stats, err := pgStore.DBStats(context.Background())
	if err != nil {
		return "fail", "postgres stats failed: " + redactedDSNError(err, dsn)
	}
	if stats.PendingMigrations > 0 {
		return "fail", fmt.Sprintf("connected; %d pending migration(s) (run diffotter migrate)", stats.PendingMigrations)
	}
	return "ok", fmt.Sprintf("connected; %d migrations applied, deliveries pending=%d claimed=%d dead=%d",
		stats.AppliedMigrations, stats.PendingDeliveries, stats.ClaimedDeliveries, stats.DeadDeliveries)
}

func doctorGitCheck() (string, string) {
	path, err := exec.LookPath("git")
	if err != nil {
		return "fail", "git is not installed or not on PATH"
	}
	cmd := exec.Command(path, "--version")
	out, err := cmd.Output()
	if err != nil {
		return "fail", "git is present but --version failed"
	}
	version := strings.TrimSpace(string(out))
	if idx := strings.IndexByte(version, '\n'); idx >= 0 {
		version = version[:idx]
	}
	return "ok", version
}

func doctorWorktreeCheck() (string, string) {
	root, err := snapshot.RepoRoot("")
	if err != nil {
		return "fail", "not inside a Git work tree"
	}
	return "ok", root
}

func doctorOnlineCheck(endpoint *url.URL) (string, string) {
	host := endpoint.Hostname()
	port := endpoint.Port()
	if port == "" {
		if strings.EqualFold(endpoint.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	address := net.JoinHostPort(host, port)
	dialer := &net.Dialer{Timeout: doctorOnlineTimeout}
	if strings.EqualFold(endpoint.Scheme, "https") {
		ctx, cancel := context.WithTimeout(context.Background(), doctorOnlineTimeout)
		defer cancel()
		conn, err := (&tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		}).DialContext(ctx, "tcp", address)
		if err != nil {
			return "fail", fmt.Sprintf("tls dial %s failed: %s", address, redactDialError(err))
		}
		_ = conn.Close()
		return "ok", fmt.Sprintf("tls reachable at %s (no request sent)", address)
	}
	conn, err := dialer.Dial("tcp", address)
	if err != nil {
		return "fail", fmt.Sprintf("dial %s failed: %s", address, redactDialError(err))
	}
	_ = conn.Close()
	return "ok", fmt.Sprintf("reachable at %s (no request sent)", address)
}

// redactDialError keeps the failure category without echoing endpoint details
// beyond the host already shown by the check.
func redactDialError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "host lookup failed"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "connection failed"
	}
	return "connection or tls handshake failed"
}

// doctorEgressFindings audits the effective operator configuration (file plus
// environment) for any configured outbound connection. It returns one
// redacted finding per configured egress source, naming fields only and never
// values. Webhook secrets and the SCIM token are inbound-only credentials and
// are deliberately not flagged.
func doctorEgressFindings(cfg configstore.Config, dsnOverride string) []string {
	var findings []string
	add := func(condition bool, name string) {
		if condition {
			findings = append(findings, name)
		}
	}
	add(cfg.ProviderURL != "", "provider endpoint configured")
	add(cfg.ProviderAPIKey != "", "provider API key set")
	add(cfg.ProviderFreeOnly, "provider free-only mode enabled")
	add(len(cfg.ProviderRoutes) > 0, "provider routes configured")
	add(cfg.FallbackURL != "", "fallback provider endpoint configured")
	add(cfg.FallbackAPIKey != "", "fallback provider API key set")
	add(len(cfg.FallbackModels) > 0, "fallback models configured")
	add(cfg.SupportProvider != "", "support provider configured")
	add(cfg.SupportURL != "", "support endpoint configured")
	add(cfg.SupportModel != "", "support model configured")
	add(cfg.SupportAPIKey != "", "support API key set")
	add(cfg.GitHubAppID != "" || cfg.GitHubAppPrivateKey != "", "GitHub App credentials configured")
	add(os.Getenv("DIFFOTTER_GITHUB_TOKEN") != "", "GitHub static token set")
	add(cfg.GitHubAPIBaseURL != "", "GitHub API base URL override configured")
	add(cfg.GitLabToken != "", "GitLab token set")
	add(cfg.GitLabAPIBaseURL != "", "GitLab API base URL override configured")
	add(cfg.ForgejoToken != "", "Forgejo token set")
	add(cfg.ForgejoAPIBaseURL != "", "Forgejo API base URL override configured")
	add(cfg.BitbucketToken != "", "Bitbucket token set")
	add(cfg.BitbucketAPIBaseURL != "", "Bitbucket API base URL override configured")
	add(cfg.AzureDevOpsToken != "", "Azure DevOps token set")
	add(cfg.AzureDevOpsAPIBaseURL != "", "Azure DevOps API base URL override configured")
	add(cfg.ParcelotURL != "", "parcelot API URL configured")
	add(cfg.ParcelotToken != "", "parcelot token set")
	add(len(cfg.OutboxDestinations) > 0 || strings.TrimSpace(os.Getenv("DIFFOTTER_OUTBOX_DESTINATIONS")) != "" || cfg.OutboxDestinationsErr != "", "outbox webhook destinations configured")
	add(cfg.OIDCIssuer != "" || cfg.OIDCClientID != "", "OIDC issuer or client configured")
	add(cfg.PublishEnabled, "publishing enabled")
	add(cfg.AutoPublishMode != "" && cfg.AutoPublishMode != "off", "worker auto-publish enabled")
	dsn := cfg.DSN
	if strings.TrimSpace(dsnOverride) != "" {
		dsn = dsnOverride
	}
	add(!dsnHostIsLocal(dsn), "non-loopback database DSN configured")
	add(!urlHostIsLocal(cfg.APIBaseURL), "non-loopback API base URL configured")
	return findings
}

// dsnHostIsLocal reports whether a libpq DSN targets a loopback host or a
// local Unix socket. An empty DSN is local (not configured).
func dsnHostIsLocal(dsn string) bool {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return true
	}
	var host string
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		if parsed, err := url.Parse(dsn); err == nil {
			host = parsed.Hostname()
		}
	} else {
		for _, field := range strings.Fields(dsn) {
			if value, ok := strings.CutPrefix(field, "host="); ok {
				host = strings.Trim(value, "'")
				break
			}
		}
	}
	return hostIsLocal(host)
}

// urlHostIsLocal reports whether a URL's host is loopback. An empty URL is
// local (not configured).
func urlHostIsLocal(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return hostIsLocal(parsed.Hostname())
}

func hostIsLocal(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || strings.HasPrefix(host, "/") {
		// Empty host means a local Unix socket; a leading slash is a socket
		// directory in libpq DSNs.
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
