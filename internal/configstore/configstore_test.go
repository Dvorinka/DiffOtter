package configstore

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWriteReadPermissionsAndMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.json")

	// Missing file is not an error.
	empty, err := Read(path)
	if err != nil {
		t.Fatalf("Read missing: %v", err)
	}
	if empty.ProviderURL != "" || empty.DSN != "" {
		t.Fatalf("expected zero config, got %+v", empty)
	}

	want := Config{
		ProviderURL:          "http://127.0.0.1:11434/v1/chat/completions",
		ProviderModel:        "qwen2.5-coder:32b",
		ProviderAPIKey:       "prov-secret-value",
		ProviderAllowPrivate: true,
		FallbackModels:       []string{"llama3.3:70b"},
		GitHubAppID:          "123456",
		GitHubAppPrivateKey:  "-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----",
		GitHubWebhookSecret:  "wh-secret-value",
		GitHubInstallationID: 98765432,
		DSN:                  "host=127.0.0.1 port=5434 user=diffotter password=supersecret dbname=diffotter",
		APIToken:             "api-tok-value",
		APIBaseURL:           "http://127.0.0.1:8080",
		PublishEnabled:       false,
		AutoPublishMode:      "off",
	}
	if err := Write(path, want); err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("permissions = %o, want 0600", mode)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestRedactDSNAndConfig(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
		want   string
	}{
		{
			name:   "libpq unquoted",
			input:  "host=127.0.0.1 port=5434 user=diffotter password=mysecretpass dbname=diffotter",
			secret: "mysecretpass",
			want:   "host=127.0.0.1 port=5434 user=diffotter password=*** dbname=diffotter",
		},
		{
			name:   "libpq quoted",
			input:  "host=127.0.0.1 user=diffotter password='my secret pass' dbname=diffotter",
			secret: "my secret pass",
			want:   "host=127.0.0.1 user=diffotter password='***' dbname=diffotter",
		},
		{
			name:   "postgres url",
			input:  "postgres://diffotter:urlsecret@127.0.0.1:5434/diffotter?sslmode=disable",
			secret: "urlsecret",
			want:   "postgres://diffotter:***@127.0.0.1:5434/diffotter?sslmode=disable",
		},
		{
			name:   "empty",
			input:  "",
			secret: "",
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactDSN(tc.input)
			if got != tc.want {
				t.Fatalf("RedactDSN(%q) = %q, want %q", tc.input, got, tc.want)
			}
			if tc.secret != "" && strings.Contains(got, tc.secret) {
				t.Fatalf("RedactDSN leaked secret %q in %q", tc.secret, got)
			}
		})
	}

	cfg := Config{
		ProviderAPIKey:      "k1",
		FallbackAPIKey:      "k2",
		GitHubAppPrivateKey: "pem",
		GitHubWebhookSecret: "wh",
		APIToken:            "tok",
		DSN:                 "postgres://u:psecret@127.0.0.1:5434/db",
	}
	red := Redacted(cfg)
	for _, pair := range [][2]string{
		{red.ProviderAPIKey, RedactedPlaceholder},
		{red.FallbackAPIKey, RedactedPlaceholder},
		{red.GitHubAppPrivateKey, RedactedPlaceholder},
		{red.GitHubWebhookSecret, RedactedPlaceholder},
		{red.APIToken, RedactedPlaceholder},
	} {
		if pair[0] != pair[1] {
			t.Fatalf("expected redacted %q, got %q", pair[1], pair[0])
		}
	}
	if strings.Contains(red.DSN, "psecret") {
		t.Fatalf("Redacted leaked DSN password: %s", red.DSN)
	}
	status := StatusOf(cfg)
	if !status.ProviderAPIKeySet || !status.FallbackAPIKeySet || !status.GitHubAppPrivateKeySet ||
		!status.GitHubWebhookSecretSet || !status.APITokenSet || !status.DSNSet {
		t.Fatalf("expected all secret status flags true, got %+v", status)
	}
}

func TestMergeUpdatePreservesReplacesAndClearsSecrets(t *testing.T) {
	existing := Config{
		ProviderURL:         "https://example.test/v1",
		ProviderModel:       "m1",
		ProviderAPIKey:      "old-provider-key",
		FallbackAPIKey:      "old-fallback-key",
		GitHubAppPrivateKey: "old-pem",
		GitHubWebhookSecret: "old-wh",
		APIToken:            "old-token",
		DSN:                 "host=127.0.0.1 user=u password=oldpass dbname=db",
	}

	// Blank, redacted placeholder, and redacted DSN preserve existing secrets.
	merged := MergeUpdate(existing, Config{
		ProviderURL:         "https://example.test/v2",
		ProviderModel:       "m2",
		ProviderAPIKey:      "",
		FallbackAPIKey:      RedactedPlaceholder,
		GitHubAppPrivateKey: "",
		GitHubWebhookSecret: RedactedPlaceholder,
		APIToken:            "",
		DSN:                 RedactDSN(existing.DSN),
		FallbackModels:      []string{"  fb1 ", "", "fb2"},
	}, ClearSecrets{})
	if merged.ProviderAPIKey != "old-provider-key" ||
		merged.FallbackAPIKey != "old-fallback-key" ||
		merged.GitHubAppPrivateKey != "old-pem" ||
		merged.GitHubWebhookSecret != "old-wh" ||
		merged.APIToken != "old-token" ||
		merged.DSN != existing.DSN {
		t.Fatalf("expected existing secrets preserved, got %+v", merged)
	}
	if !reflect.DeepEqual(merged.FallbackModels, []string{"fb1", "fb2"}) || merged.AutoPublishMode != "off" {
		t.Fatalf("unexpected non-secret fields: %+v", merged)
	}

	// Explicit clear blanks secrets; non-empty replaces them.
	cleared := MergeUpdate(existing, Config{
		ProviderAPIKey: "new-provider-key",
		DSN:            "host=127.0.0.1 user=u password=newpass dbname=db",
	}, ClearSecrets{
		FallbackAPIKey:      true,
		GitHubAppPrivateKey: true,
		GitHubWebhookSecret: true,
		APIToken:            true,
	})
	if cleared.ProviderAPIKey != "new-provider-key" ||
		cleared.FallbackAPIKey != "" ||
		cleared.GitHubAppPrivateKey != "" ||
		cleared.GitHubWebhookSecret != "" ||
		cleared.APIToken != "" ||
		!strings.Contains(cleared.DSN, "newpass") {
		t.Fatalf("unexpected cleared/replaced result: %+v", cleared)
	}
}

func TestResolveEnvPrecedence(t *testing.T) {
	fileCfg := Config{
		ProviderURL:          "https://file.test/v1",
		ProviderModel:        "file-model",
		ProviderAPIKey:       "file-key",
		ProviderAllowPrivate: true,
		FallbackModels:       []string{"file-fb"},
		FallbackURL:          "https://file-fb.test/v1",
		FallbackAPIKey:       "file-fb-key",
		GitHubAppID:          "111",
		GitHubAppPrivateKey:  "file-pem",
		GitHubWebhookSecret:  "file-wh",
		GitHubAPIBaseURL:     "https://file-gh.test",
		GitHubInstallationID: 222,
		DSN:                  "file-dsn",
		APIToken:             "file-tok",
		APIBaseURL:           "https://file-api.test",
		PublishEnabled:       true,
		AutoPublishMode:      "both",
	}

	t.Setenv("DIFFOTTER_PROVIDER_URL", "https://env.test/v1")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "env-model")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "env-key")
	t.Setenv("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "false")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "env-fb1, env-fb2")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_URL", "https://env-fb.test/v1")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY", "env-fb-key")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "999")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "env-pem")
	t.Setenv("DIFFOTTER_GITHUB_WEBHOOK_SECRET", "env-wh")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", "https://env-gh.test")
	t.Setenv("DIFFOTTER_GITHUB_INSTALLATION_ID", "888")
	t.Setenv("DIFFOTTER_DSN", "env-dsn")
	t.Setenv("DIFFOTTER_API_TOKEN", "env-tok")
	t.Setenv("DIFFOTTER_API_URL", "https://env-api.test")
	t.Setenv("DIFFOTTER_PUBLISH_ENABLED", "false")
	t.Setenv("DIFFOTTER_AUTO_PUBLISH_MODE", "advisory_check")

	got := ResolveEnv(fileCfg)
	if got.ProviderURL != "https://env.test/v1" ||
		got.ProviderModel != "env-model" ||
		got.ProviderAPIKey != "env-key" ||
		got.ProviderAllowPrivate != false ||
		!reflect.DeepEqual(got.FallbackModels, []string{"env-fb1", "env-fb2"}) ||
		got.FallbackURL != "https://env-fb.test/v1" ||
		got.FallbackAPIKey != "env-fb-key" ||
		got.GitHubAppID != "999" ||
		got.GitHubAppPrivateKey != "env-pem" ||
		got.GitHubWebhookSecret != "env-wh" ||
		got.GitHubAPIBaseURL != "https://env-gh.test" ||
		got.GitHubInstallationID != 888 ||
		got.DSN != "env-dsn" ||
		got.APIToken != "env-tok" ||
		got.APIBaseURL != "https://env-api.test" ||
		got.PublishEnabled != false ||
		got.AutoPublishMode != "advisory_check" {
		t.Fatalf("env did not override file config: %+v", got)
	}
}

func TestValidate(t *testing.T) {
	validCases := []Config{
		{},
		{AutoPublishMode: "off", GitHubAPIBaseURL: "https://api.github.com", APIBaseURL: "http://127.0.0.1:8080"},
		{AutoPublishMode: "both", GitHubAPIBaseURL: "http://127.0.0.1:12345", APIBaseURL: "http://10.0.0.10:8080"},
	}
	for _, cfg := range validCases {
		if err := Validate(cfg); err != nil {
			t.Fatalf("Validate(%+v) unexpected error: %v", cfg, err)
		}
	}

	invalidCases := []struct {
		name string
		cfg  Config
	}{
		{"bad mode", Config{AutoPublishMode: "yolo"}},
		{"negative installation id", Config{GitHubInstallationID: -1}},
		{"github ssrf public http", Config{GitHubAPIBaseURL: "http://169.254.169.254/latest/meta-data"}},
		{"github ssrf private http", Config{GitHubAPIBaseURL: "http://10.0.0.1/api"}},
		{"github query url", Config{GitHubAPIBaseURL: "https://api.github.com?x=1"}},
		{"github userinfo url", Config{GitHubAPIBaseURL: "https://user:pass@api.github.com"}},
		{"api metadata http", Config{APIBaseURL: "http://169.254.169.254"}},
		{"api public http", Config{APIBaseURL: "http://example.com"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.cfg); err == nil {
				t.Fatalf("Validate(%s) expected error, got nil", tc.name)
			}
		})
	}
}
