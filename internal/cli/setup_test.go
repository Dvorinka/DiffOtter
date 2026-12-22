package cli

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

func isolateConfigFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "diffotter.config.json")
	t.Setenv("DIFFOTTER_CONFIG", p)
	return p
}

// setup must prove GitHub App auth end to end against a loopback fake:
// JWT -> GET /app, then installation token exchange -> repository read.
func TestSetupVerifiesGitHubAppAndProvider(t *testing.T) {
	isolateConfigFile(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "app.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(keyFile, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/app", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"name":"DiffOtter Shadow Reviewer","slug":"diffotter-shadow-reviewer"}`))
	})
	mux.HandleFunc("/app/installations/123/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"installation-token-fake","expires_at":"2099-01-01T00:00:00Z"}`))
	})
	mux.HandleFunc("/installation/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer installation-token-fake" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"total_count":1,"repositories":[{"id":7}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "123456")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE", keyFile)
	t.Setenv("DIFFOTTER_GITHUB_WEBHOOK_SECRET", "wh-secret-never-print")
	t.Setenv("DIFFOTTER_API_TOKEN", "api-token-never-print")
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://127.0.0.1:11434/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "qwen2.5-coder:32b")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "llama3.3:70b")
	t.Setenv("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "true")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "primary-key")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY", "")
	t.Setenv("DIFFOTTER_DSN", "")

	var out, errOut strings.Builder
	code := runSetup([]string{"--format", "json", "--github-installation-id", "123"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup code=%d stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	body := out.String()
	for _, want := range []string{
		`"name":"github-app","status":"ok"`,
		`"name":"github-installation","status":"ok"`,
		`"name":"provider","status":"ok"`,
		`"name":"webhook-secret","status":"ok"`,
		`"name":"api-token","status":"ok"`,
		"DiffOtter Shadow Reviewer",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("setup output missing %q: %s", want, body)
		}
	}
	for _, secret := range []string{"primary-key", "installation-token-fake", "wh-secret-never-print", "api-token-never-print"} {
		if strings.Contains(body, secret) {
			t.Fatalf("setup output leaked secret %q: %s", secret, body)
		}
	}
}

// Config file alone (no env vars) must verify cleanly, and env vars must override file values.
func TestSetupConfigFileOnlyAndEnvPrecedence(t *testing.T) {
	cfgPath := isolateConfigFile(t)
	if err := configstore.Write(cfgPath, configstore.Config{
		ProviderURL:         "http://127.0.0.1:11434/v1/chat/completions",
		ProviderModel:       "qwen2.5-coder:32b",
		ProviderAPIKey:      "file-secret-key",
		GitHubWebhookSecret: "file-wh-secret",
		APIToken:            "file-api-token",
	}); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "DIFFOTTER_PROVIDER_FALLBACK_MODEL",
		"DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "DIFFOTTER_GITHUB_APP_ID",
		"DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_WEBHOOK_SECRET", "DIFFOTTER_API_TOKEN", "DIFFOTTER_DSN",
	} {
		t.Setenv(env, "")
	}

	var out, errOut strings.Builder
	code := runSetup([]string{"--config", cfgPath, "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("config-file-only setup code=%d stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	for _, secret := range []string{"file-secret-key", "file-wh-secret", "file-api-token"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("setup leaked file secret %q: %s", secret, out.String())
		}
	}

	// Env var overrides file config (e.g. bad fallback URL without distinct key fails).
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "m2")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_URL", "https://other.example.test/v1/chat/completions")
	out.Reset()
	errOut.Reset()
	code = runSetup([]string{"--config", cfgPath, "--format", "json"}, &out, &errOut)
	if code != 1 || !strings.Contains(out.String(), `"name":"provider","status":"fail"`) {
		t.Fatalf("expected env override to trigger cross-endpoint failure, code=%d stdout=%s", code, out.String())
	}
}

// Cross-endpoint fallback without its own key must fail the provider check.
func TestSetupFailsProviderKeyRule(t *testing.T) {
	isolateConfigFile(t)
	t.Setenv("DIFFOTTER_PROVIDER_URL", "https://primary.example.test/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "m1")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "m2")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_URL", "https://other.example.test/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "primary-key")
	t.Setenv("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "false")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_DSN", "")

	var out, errOut strings.Builder
	code := runSetup([]string{"--format", "json"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("setup code=%d, want 1; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), `"name":"provider","status":"fail"`) {
		t.Fatalf("provider check not failed: %s", out.String())
	}
}
