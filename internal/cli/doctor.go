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
		"Usage: diffotter doctor [--online] [--config <path>] [--dsn <dsn>] [--format text|json]",
		"",
		"Report local Git, policy, database, and provider configuration problems with redacted",
		"diagnostics. Offline by default; --online adds a reachability dial to the",
		"configured provider host without sending any request or credentials.",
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
	if endpoint == "" {
		add("provider", "ok", "not configured (offline deterministic review only); "+auth)
	} else {
		if _, err := engine.NewOpenAICompatible(engine.OpenAIConfig{
			Endpoint:         endpoint,
			Model:            "doctor",
			APIKey:           apiKey,
			AllowPrivateHTTP: allowPrivateHTTP,
		}); err != nil {
			add("provider", "fail", fmt.Sprintf("%s; %s", err.Error(), auth))
		} else {
			parsed, parseErr := url.Parse(endpoint)
			if parseErr == nil {
				endpointURL = parsed
			}
			extra := ""
			if allowPrivateHTTP {
				extra += "; private HTTP enabled"
			}
			if len(fallbackModels) > 0 {
				extra += fmt.Sprintf("; %d fallback model(s)", len(fallbackModels))
			}
			add("provider", "ok", fmt.Sprintf("endpoint configured for %s; %s%s", endpoint, auth, extra))
		}
	}

	dsnValue := strings.TrimSpace(*dsn)
	if dsnValue == "" {
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if dsnValue != "" {
		status, detail := doctorDatabaseCheck(dsnValue)
		add("database", status, detail)
	}

	if *online {
		if endpointURL == nil {
			add("online", "warn", "no valid provider endpoint configured; reachability not checked")
		} else {
			status, detail := doctorOnlineCheck(endpointURL)
			add("online", status, detail)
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
