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
)

// setup must prove GitHub App auth end to end against a loopback fake:
// JWT -> GET /app, then installation token exchange -> repository read.
func TestSetupVerifiesGitHubAppAndProvider(t *testing.T) {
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
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "6344158")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE", keyFile)
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://127.0.0.1:8317/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "devin/claude-sonnet-4-6")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "openrouter/mira-fallback")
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
	for _, want := range []string{`"name":"github-app","status":"ok"`, `"name":"github-installation","status":"ok"`, `"name":"provider","status":"ok"`, "DiffOtter Shadow Reviewer"} {
		if !strings.Contains(body, want) {
			t.Fatalf("setup output missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "primary-key") || strings.Contains(body, "installation-token-fake") {
		t.Fatalf("setup output leaked a secret: %s", body)
	}
}

// Cross-endpoint fallback without its own key must fail the provider check.
func TestSetupFailsProviderKeyRule(t *testing.T) {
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
