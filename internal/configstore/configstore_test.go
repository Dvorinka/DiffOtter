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
		{GitHubAPIBaseURL: "https://ghes.example.test/api/v3"},
		{GitHubAPIBaseURL: "https://ghes.example.test:8443/api/v3/"},
		{GitHubAPIBaseURL: "http://localhost:3000/api/v3"},
		{GitHubAPIBaseURL: "https://10.20.30.40/api/v3"},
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
		{"github link-local https", Config{GitHubAPIBaseURL: "https://169.254.169.254/api/v3"}},
		{"github ipv6 link-local https", Config{GitHubAPIBaseURL: "https://[fe80::1]/api/v3"}},
		{"github metadata hostname", Config{GitHubAPIBaseURL: "https://metadata.google.internal/computeMetadata/v1"}},
		{"github metadata ipv6", Config{GitHubAPIBaseURL: "https://[fd00:ec2::254]/latest/meta-data"}},
		{"github metadata alibaba", Config{GitHubAPIBaseURL: "https://100.100.100.200/latest/meta-data"}},
		{"github metadata oracle", Config{GitHubAPIBaseURL: "https://192.0.0.192/opc/v2/instance/"}},
		{"github plain http remote", Config{GitHubAPIBaseURL: "http://ghes.example.test/api/v3"}},
		{"github unsupported scheme", Config{GitHubAPIBaseURL: "ssh://ghes.example.test/api/v3"}},
		{"github missing host", Config{GitHubAPIBaseURL: "https:///api/v3"}},
		{"github ssrf private http", Config{GitHubAPIBaseURL: "http://10.0.0.1/api"}},
		{"github query url", Config{GitHubAPIBaseURL: "https://api.github.com?x=1"}},
		{"github userinfo url", Config{GitHubAPIBaseURL: "https://user:pass@api.github.com"}},
		{"api metadata http", Config{APIBaseURL: "http://169.254.169.254"}},
		{"api metadata https", Config{APIBaseURL: "https://169.254.169.254"}},
		{"api metadata hostname", Config{APIBaseURL: "https://metadata.google.internal"}},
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

func TestGitLabConfigFieldsValidationAndSecrets(t *testing.T) {
	for _, valid := range []string{
		"https://gitlab.com/api/v4",
		"https://gitlab.example.test/api/v4",
		"http://127.0.0.1:8080/api/v4",
	} {
		if err := Validate(Config{GitLabAPIBaseURL: valid}); err != nil {
			t.Fatalf("Validate(GitLabAPIBaseURL=%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"http://gitlab.example.test/api/v4",
		"https://169.254.169.254/api/v4",
		"https://metadata.google.internal/api/v4",
		"https://gitlab.example.test/api/v4?x=1",
		"https://user:pass@gitlab.example.test/api/v4",
	} {
		if err := Validate(Config{GitLabAPIBaseURL: invalid}); err == nil {
			t.Fatalf("Validate(GitLabAPIBaseURL=%q) unexpectedly succeeded", invalid)
		}
	}
	cfg := Config{GitLabWebhookSecret: "gl-wh", GitLabToken: "gl-token", GitLabAPIBaseURL: "https://gitlab.example.test/api/v4"}
	red := Redacted(cfg)
	if red.GitLabWebhookSecret != RedactedPlaceholder || red.GitLabToken != RedactedPlaceholder {
		t.Fatalf("Redacted GitLab secrets = %q/%q", red.GitLabWebhookSecret, red.GitLabToken)
	}
	status := StatusOf(cfg)
	if !status.GitLabWebhookSecretSet || !status.GitLabTokenSet {
		t.Fatalf("StatusOf GitLab flags = %+v", status)
	}
	merged := MergeUpdate(cfg, Config{GitLabWebhookSecret: "", GitLabToken: RedactedPlaceholder}, ClearSecrets{})
	if merged.GitLabWebhookSecret != "gl-wh" || merged.GitLabToken != "gl-token" {
		t.Fatalf("MergeUpdate wiped GitLab secrets: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{GitLabWebhookSecret: true, GitLabToken: true})
	if cleared.GitLabWebhookSecret != "" || cleared.GitLabToken != "" {
		t.Fatalf("ClearSecrets did not clear GitLab secrets: %+v", cleared)
	}
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", "env-token")
	t.Setenv("DIFFOTTER_GITLAB_API_URL", "https://env-gitlab.example.test/api/v4")
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "env-wh")
	resolved := ResolveEnv(cfg)
	if resolved.GitLabToken != "env-token" || resolved.GitLabAPIBaseURL != "https://env-gitlab.example.test/api/v4" || resolved.GitLabWebhookSecret != "env-wh" {
		t.Fatalf("ResolveEnv GitLab fields = %+v", resolved)
	}
}

func TestForgejoConfigFieldsValidationAndSecrets(t *testing.T) {
	for _, valid := range []string{
		"https://forgejo.example.test/api/v1",
		"https://codeberg.org/api/v1",
		"http://127.0.0.1:3000/api/v1",
		"http://localhost:3000/api/v1",
	} {
		if err := Validate(Config{ForgejoAPIBaseURL: valid}); err != nil {
			t.Fatalf("Validate(ForgejoAPIBaseURL=%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"http://forgejo.example.test/api/v1",
		"https://169.254.169.254/api/v1",
		"https://metadata.google.internal/api/v1",
		"https://forgejo.example.test/api/v1?x=1",
		"https://user:pass@forgejo.example.test/api/v1",
		"ftp://forgejo.example.test/api/v1",
	} {
		if err := Validate(Config{ForgejoAPIBaseURL: invalid}); err == nil {
			t.Fatalf("Validate(ForgejoAPIBaseURL=%q) unexpectedly succeeded", invalid)
		}
	}
	cfg := Config{ForgejoWebhookSecret: "fj-wh", ForgejoToken: "fj-token", ForgejoAPIBaseURL: "https://forgejo.example.test/api/v1"}
	red := Redacted(cfg)
	if red.ForgejoWebhookSecret != RedactedPlaceholder || red.ForgejoToken != RedactedPlaceholder {
		t.Fatalf("Redacted Forgejo secrets = %q/%q", red.ForgejoWebhookSecret, red.ForgejoToken)
	}
	status := StatusOf(cfg)
	if !status.ForgejoWebhookSecretSet || !status.ForgejoTokenSet {
		t.Fatalf("StatusOf Forgejo flags = %+v", status)
	}
	merged := MergeUpdate(cfg, Config{ForgejoWebhookSecret: "", ForgejoToken: RedactedPlaceholder}, ClearSecrets{})
	if merged.ForgejoWebhookSecret != "fj-wh" || merged.ForgejoToken != "fj-token" {
		t.Fatalf("MergeUpdate wiped Forgejo secrets: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{ForgejoWebhookSecret: true, ForgejoToken: true})
	if cleared.ForgejoWebhookSecret != "" || cleared.ForgejoToken != "" {
		t.Fatalf("ClearSecrets did not clear Forgejo secrets: %+v", cleared)
	}
	t.Setenv("DIFFOTTER_FORGEJO_TOKEN", "env-token")
	t.Setenv("DIFFOTTER_FORGEJO_API_URL", "https://env-forgejo.example.test/api/v1")
	t.Setenv("DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "env-wh")
	resolved := ResolveEnv(cfg)
	if resolved.ForgejoToken != "env-token" || resolved.ForgejoAPIBaseURL != "https://env-forgejo.example.test/api/v1" || resolved.ForgejoWebhookSecret != "env-wh" {
		t.Fatalf("ResolveEnv Forgejo fields = %+v", resolved)
	}
}

func TestBitbucketConfigFieldsValidationAndSecrets(t *testing.T) {
	for _, valid := range []string{
		"https://api.bitbucket.org/2.0",
		"https://proxy.example.test/bitbucket/2.0",
		"http://127.0.0.1:8080/2.0",
		"http://localhost:8080/2.0",
	} {
		if err := Validate(Config{BitbucketAPIBaseURL: valid}); err != nil {
			t.Fatalf("Validate(BitbucketAPIBaseURL=%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"http://api.bitbucket.org/2.0",
		"https://169.254.169.254/2.0",
		"https://metadata.google.internal/2.0",
		"https://api.bitbucket.org/2.0?x=1",
		"https://user:pass@api.bitbucket.org/2.0",
		"ftp://api.bitbucket.org/2.0",
	} {
		if err := Validate(Config{BitbucketAPIBaseURL: invalid}); err == nil {
			t.Fatalf("Validate(BitbucketAPIBaseURL=%q) unexpectedly succeeded", invalid)
		}
	}
	cfg := Config{BitbucketWebhookSecret: "bb-wh", BitbucketToken: "bb-token", BitbucketAPIBaseURL: "https://api.bitbucket.org/2.0"}
	red := Redacted(cfg)
	if red.BitbucketWebhookSecret != RedactedPlaceholder || red.BitbucketToken != RedactedPlaceholder {
		t.Fatalf("Redacted Bitbucket secrets = %q/%q", red.BitbucketWebhookSecret, red.BitbucketToken)
	}
	status := StatusOf(cfg)
	if !status.BitbucketWebhookSecretSet || !status.BitbucketTokenSet {
		t.Fatalf("StatusOf Bitbucket flags = %+v", status)
	}
	merged := MergeUpdate(cfg, Config{BitbucketWebhookSecret: "", BitbucketToken: RedactedPlaceholder}, ClearSecrets{})
	if merged.BitbucketWebhookSecret != "bb-wh" || merged.BitbucketToken != "bb-token" {
		t.Fatalf("MergeUpdate wiped Bitbucket secrets: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{BitbucketWebhookSecret: true, BitbucketToken: true})
	if cleared.BitbucketWebhookSecret != "" || cleared.BitbucketToken != "" {
		t.Fatalf("ClearSecrets did not clear Bitbucket secrets: %+v", cleared)
	}
	t.Setenv("DIFFOTTER_BITBUCKET_TOKEN", "env-token")
	t.Setenv("DIFFOTTER_BITBUCKET_API_URL", "https://env-bb.example.test/2.0")
	t.Setenv("DIFFOTTER_BITBUCKET_WEBHOOK_SECRET", "env-wh")
	resolved := ResolveEnv(cfg)
	if resolved.BitbucketToken != "env-token" || resolved.BitbucketAPIBaseURL != "https://env-bb.example.test/2.0" || resolved.BitbucketWebhookSecret != "env-wh" {
		t.Fatalf("ResolveEnv Bitbucket fields = %+v", resolved)
	}
}

func TestOIDCConfigFieldsValidationAndSecrets(t *testing.T) {
	// Valid: both issuer and client ID set, HTTPS issuer.
	validConfigs := []Config{
		{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"},
		{OIDCIssuer: "http://127.0.0.1:8080", OIDCClientID: "diffotter", OIDCRedirectURL: "http://127.0.0.1:8080/v1/auth/oidc/callback"},
		{OIDCIssuer: "http://localhost:8080/realms/test", OIDCClientID: "diffotter", OIDCRedirectURL: "http://localhost:8080/v1/auth/oidc/callback"},
		{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "http://127.0.0.1:8080/v1/auth/oidc/callback"},
		{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", OIDCSessionTTLSecond: 3600},
	}
	for _, valid := range validConfigs {
		if err := Validate(valid); err != nil {
			t.Fatalf("Validate(%+v) unexpected error: %v", valid, err)
		}
	}

	// Invalid cases.
	invalidCases := []struct {
		name string
		cfg  Config
	}{
		{"issuer without client ID", Config{OIDCIssuer: "https://idp.example.com"}},
		{"client ID without issuer", Config{OIDCClientID: "diffotter"}},
		{"issuer and client without redirect URL", Config{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter"}},
		{"issuer plain http remote", Config{OIDCIssuer: "http://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"}},
		{"issuer link-local", Config{OIDCIssuer: "https://169.254.169.254", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"}},
		{"issuer metadata hostname", Config{OIDCIssuer: "https://metadata.google.internal", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"}},
		{"issuer with query", Config{OIDCIssuer: "https://idp.example.com?x=1", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"}},
		{"issuer with credentials", Config{OIDCIssuer: "https://user:pass@idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback"}},
		{"redirect url public http", Config{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "http://diffotter.example.com/callback"}},
		{"redirect url metadata", Config{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "http://169.254.169.254/callback"}},
		{"negative session TTL", Config{OIDCIssuer: "https://idp.example.com", OIDCClientID: "diffotter", OIDCRedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", OIDCSessionTTLSecond: -1}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.cfg); err == nil {
				t.Fatalf("Validate(%s) expected error, got nil", tc.name)
			}
		})
	}

	// Redaction.
	clientSecret := strings.Repeat("c", 32)
	sessionSecret := strings.Repeat("s", 32)
	cfg := Config{
		OIDCIssuer:        "https://idp.example.com",
		OIDCClientID:      "diffotter",
		OIDCClientSecret:  clientSecret,
		OIDCSessionSecret: sessionSecret,
	}
	redacted := Redacted(cfg)
	if redacted.OIDCClientSecret != RedactedPlaceholder {
		t.Errorf("OIDCClientSecret not redacted: %q", redacted.OIDCClientSecret)
	}
	if redacted.OIDCSessionSecret != RedactedPlaceholder {
		t.Errorf("OIDCSessionSecret not redacted: %q", redacted.OIDCSessionSecret)
	}
	if redacted.OIDCIssuer != cfg.OIDCIssuer || redacted.OIDCClientID != cfg.OIDCClientID {
		t.Error("non-secret OIDC fields were modified by redaction")
	}

	// Status.
	status := StatusOf(cfg)
	if !status.OIDCClientSecretSet || !status.OIDCSessionSecretSet {
		t.Fatalf("StatusOf OIDC flags = %+v", status)
	}

	// Merge preserves secrets.
	merged := MergeUpdate(cfg, Config{OIDCClientSecret: "", OIDCSessionSecret: RedactedPlaceholder}, ClearSecrets{})
	if merged.OIDCClientSecret != clientSecret || merged.OIDCSessionSecret != sessionSecret {
		t.Fatalf("MergeUpdate wiped OIDC secrets: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{OIDCClientSecret: true, OIDCSessionSecret: true})
	if cleared.OIDCClientSecret != "" || cleared.OIDCSessionSecret != "" {
		t.Fatalf("ClearSecrets did not clear OIDC secrets: %+v", cleared)
	}

	// Env precedence.
	t.Setenv("DIFFOTTER_OIDC_ISSUER", "https://env-idp.example.com")
	t.Setenv("DIFFOTTER_OIDC_CLIENT_ID", "env-client")
	t.Setenv("DIFFOTTER_OIDC_CLIENT_SECRET", "env-secret")
	t.Setenv("DIFFOTTER_OIDC_SESSION_SECRET", "env-session-secret")
	t.Setenv("DIFFOTTER_OIDC_SESSION_TTL_SECONDS", "7200")
	resolved := ResolveEnv(Config{})
	if resolved.OIDCIssuer != "https://env-idp.example.com" || resolved.OIDCClientID != "env-client" ||
		resolved.OIDCClientSecret != "env-secret" || resolved.OIDCSessionSecret != "env-session-secret" ||
		resolved.OIDCSessionTTLSecond != 7200 {
		t.Fatalf("ResolveEnv OIDC fields = %+v", resolved)
	}
}

func TestAzureDevOpsConfigFieldsValidationAndSecrets(t *testing.T) {
	for _, valid := range []string{
		"https://dev.azure.com/org",
		"https://tfs.example.test/tfs/Collection",
		"http://127.0.0.1:8080/org",
	} {
		if err := Validate(Config{AzureDevOpsAPIBaseURL: valid}); err != nil {
			t.Fatalf("Validate(AzureDevOpsAPIBaseURL=%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"http://dev.azure.com/org",
		"https://dev.azure.com/org?x=1",
		"https://user:pass@dev.azure.com/org",
		"ftp://dev.azure.com/org",
	} {
		if err := Validate(Config{AzureDevOpsAPIBaseURL: invalid}); err == nil {
			t.Fatalf("Validate(AzureDevOpsAPIBaseURL=%q) unexpectedly succeeded", invalid)
		}
	}
	cfg := Config{AzureDevOpsWebhookSecret: "az-wh", AzureDevOpsToken: "az-pat", AzureDevOpsAPIBaseURL: "https://dev.azure.com/org"}
	red := Redacted(cfg)
	if red.AzureDevOpsWebhookSecret != RedactedPlaceholder || red.AzureDevOpsToken != RedactedPlaceholder || red.AzureDevOpsAPIBaseURL != cfg.AzureDevOpsAPIBaseURL {
		t.Fatalf("Redacted Azure DevOps fields = %+v", red)
	}
	status := StatusOf(cfg)
	if !status.AzureDevOpsWebhookSecretSet || !status.AzureDevOpsTokenSet {
		t.Fatalf("StatusOf Azure DevOps flags = %+v", status)
	}
	merged := MergeUpdate(cfg, Config{AzureDevOpsWebhookSecret: "", AzureDevOpsToken: RedactedPlaceholder}, ClearSecrets{})
	if merged.AzureDevOpsWebhookSecret != "az-wh" || merged.AzureDevOpsToken != "az-pat" {
		t.Fatalf("MergeUpdate wiped Azure DevOps secrets: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{AzureDevOpsWebhookSecret: true, AzureDevOpsToken: true})
	if cleared.AzureDevOpsWebhookSecret != "" || cleared.AzureDevOpsToken != "" {
		t.Fatalf("ClearSecrets did not clear Azure DevOps secrets: %+v", cleared)
	}
	t.Setenv("DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET", "env-wh")
	t.Setenv("DIFFOTTER_AZUREDEVOPS_API_URL", "https://env.example.test/org")
	t.Setenv("DIFFOTTER_AZUREDEVOPS_TOKEN", "env-token")
	resolved := ResolveEnv(cfg)
	if resolved.AzureDevOpsWebhookSecret != "env-wh" || resolved.AzureDevOpsAPIBaseURL != "https://env.example.test/org" || resolved.AzureDevOpsToken != "env-token" {
		t.Fatalf("ResolveEnv Azure DevOps fields = %+v", resolved)
	}
}

func TestParcelotConfigFieldsValidationAndSecrets(t *testing.T) {
	for _, valid := range []Config{
		{ParcelotURL: "https://parcelot.example.com", ParcelotProject: "demo"},
		{ParcelotURL: "http://127.0.0.1:8080", ParcelotProject: "demo"},
		{ParcelotFile: "/tmp/export.json"},
		{},
	} {
		if err := Validate(valid); err != nil {
			t.Fatalf("Validate(%+v) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []Config{
		{ParcelotURL: "http://parcelot.example.com", ParcelotProject: "demo"},
		{ParcelotURL: "https://user:pass@parcelot.example.com", ParcelotProject: "demo"},
		{ParcelotURL: "https://169.254.169.254", ParcelotProject: "demo"},
		{ParcelotURL: "https://parcelot.example.com"},
		{ParcelotURL: "https://parcelot.example.com", ParcelotProject: "demo", ParcelotFile: "/tmp/x.json"},
	} {
		if err := Validate(invalid); err == nil {
			t.Fatalf("Validate(%+v) unexpectedly succeeded", invalid)
		}
	}
	cfg := Config{ParcelotURL: "https://parcelot.example.com", ParcelotProject: "demo", ParcelotToken: "p-token"}
	red := Redacted(cfg)
	if red.ParcelotToken != RedactedPlaceholder || red.ParcelotURL != cfg.ParcelotURL {
		t.Fatalf("Redacted parcelot fields = %+v", red)
	}
	status := StatusOf(cfg)
	if !status.ParcelotTokenSet {
		t.Fatalf("StatusOf parcelot flags = %+v", status)
	}
	merged := MergeUpdate(cfg, Config{ParcelotToken: RedactedPlaceholder}, ClearSecrets{})
	if merged.ParcelotToken != "p-token" {
		t.Fatalf("MergeUpdate wiped parcelot token: %+v", merged)
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{ParcelotToken: true})
	if cleared.ParcelotToken != "" {
		t.Fatalf("ClearSecrets did not clear parcelot token: %+v", cleared)
	}
	t.Setenv("DIFFOTTER_PARCELOT_URL", "https://env-parcelot.example.com")
	t.Setenv("DIFFOTTER_PARCELOT_TOKEN", "env-token")
	t.Setenv("DIFFOTTER_PARCELOT_PROJECT", "env-project")
	t.Setenv("DIFFOTTER_PARCELOT_FILE", "")
	resolved := ResolveEnv(Config{ParcelotFile: "/tmp/file.json"})
	if resolved.ParcelotURL != "https://env-parcelot.example.com" || resolved.ParcelotToken != "env-token" || resolved.ParcelotProject != "env-project" {
		t.Fatalf("ResolveEnv parcelot fields = %+v", resolved)
	}
	// Env file wins over the config file value.
	t.Setenv("DIFFOTTER_PARCELOT_URL", "")
	t.Setenv("DIFFOTTER_PARCELOT_TOKEN", "")
	t.Setenv("DIFFOTTER_PARCELOT_PROJECT", "")
	t.Setenv("DIFFOTTER_PARCELOT_FILE", "/tmp/env.json")
	resolved = ResolveEnv(Config{ParcelotFile: "/tmp/file.json"})
	if resolved.ParcelotFile != "/tmp/env.json" {
		t.Fatalf("ResolveEnv parcelot file = %+v", resolved)
	}
}

func TestOutboxDestinationsValidationParseAndSecrets(t *testing.T) {
	validJSON := `[{"id":"d1","url":"https://hooks.example.com/x","events":["review_summary","findings"],"secret":"secret-value-1"}]`
	dests, err := ParseOutboxDestinations(validJSON)
	if err != nil {
		t.Fatalf("ParseOutboxDestinations: %v", err)
	}
	if len(dests) != 1 || dests[0].ID != "d1" || len(dests[0].Events) != 2 {
		t.Fatalf("dests = %+v", dests)
	}
	for _, invalid := range []string{
		`not json`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"secret-value-1","bogus":1}]`,
		`[{"id":"D1","url":"https://hooks.example.com/x","events":["findings"],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"http://hooks.example.com/x","events":["findings"],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":[],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["bogus"],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["findings","findings"],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"short"}]`,
		`[{"id":"d1","url":"https://169.254.169.254/x","events":["findings"],"secret":"secret-value-1"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"secret-value-1"},{"id":"d1","url":"https://hooks.example.com/y","events":["findings"],"secret":"secret-value-2"}]`,
		`[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"secret-value-1"}] trailing`,
	} {
		if _, err := ParseOutboxDestinations(invalid); err == nil {
			t.Fatalf("ParseOutboxDestinations(%q) unexpectedly succeeded", invalid)
		}
	}
	// More than four destinations is refused.
	five := `[`
	for i := 0; i < 5; i++ {
		if i > 0 {
			five += ","
		}
		five += `{"id":"d` + string(rune('1'+i)) + `","url":"https://hooks.example.com/x","events":["findings"],"secret":"secret-value-1"}`
	}
	five += `]`
	if _, err := ParseOutboxDestinations(five); err == nil {
		t.Fatal("five destinations unexpectedly accepted")
	}
	// Redaction masks destination secrets; status reports presence.
	cfg := Config{OutboxDestinations: dests}
	red := Redacted(cfg)
	if red.OutboxDestinations[0].Secret != RedactedPlaceholder {
		t.Fatalf("Redacted destination secret = %+v", red.OutboxDestinations[0])
	}
	if !StatusOf(cfg).OutboxDestinationsSet {
		t.Fatal("StatusOf missing OutboxDestinationsSet")
	}
	// Merge preserves stored secrets for matching IDs and clears on request.
	merged := MergeUpdate(cfg, Config{OutboxDestinations: []OutboxDestination{{ID: "d1", URL: "https://hooks.example.com/x", Events: []string{"findings"}, Secret: RedactedPlaceholder}}}, ClearSecrets{})
	if merged.OutboxDestinations[0].Secret != "secret-value-1" {
		t.Fatalf("MergeUpdate wiped destination secret: %+v", merged.OutboxDestinations[0])
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{OutboxDestinations: true})
	if len(cleared.OutboxDestinations) != 0 {
		t.Fatalf("ClearSecrets did not clear destinations: %+v", cleared.OutboxDestinations)
	}
	kept := MergeUpdate(cfg, Config{}, ClearSecrets{})
	if len(kept.OutboxDestinations) != 1 {
		t.Fatalf("empty incoming wiped destinations: %+v", kept.OutboxDestinations)
	}
	// Env var overrides the file list; malformed env is recorded explicitly.
	t.Setenv("DIFFOTTER_OUTBOX_DESTINATIONS", validJSON)
	resolved := ResolveEnv(Config{})
	if len(resolved.OutboxDestinations) != 1 || resolved.OutboxDestinationsErr != "" {
		t.Fatalf("ResolveEnv destinations = %+v err=%q", resolved.OutboxDestinations, resolved.OutboxDestinationsErr)
	}
	t.Setenv("DIFFOTTER_OUTBOX_DESTINATIONS", "{bad json")
	resolved = ResolveEnv(Config{OutboxDestinations: dests})
	if resolved.OutboxDestinationsErr == "" {
		t.Fatal("malformed env destinations not recorded")
	}
	if err := Validate(resolved); err == nil {
		t.Fatal("Validate accepted a config with recorded destinations error")
	}
	// Validate rejects an invalid file list.
	if err := Validate(Config{OutboxDestinations: []OutboxDestination{{ID: "d1", URL: "http://evil.example.com", Events: []string{"findings"}, Secret: "secret-value-1"}}}); err == nil {
		t.Fatal("Validate accepted an unsafe destination URL")
	}
}

func TestResolveEnvSecretFilesAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	provFile := filepath.Join(dir, "prov")
	fbFile := filepath.Join(dir, "fb")
	supFile := filepath.Join(dir, "sup")
	if err := os.WriteFile(provFile, []byte("from-prov-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fbFile, []byte("from-fb-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(supFile, []byte("from-sup-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY_FILE", provFile)
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY", "")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY_FILE", fbFile)
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", "")
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY_FILE", supFile)

	got := ResolveEnv(Config{ProviderAPIKey: "file-cfg", FallbackAPIKey: "file-cfg", SupportAPIKey: "file-cfg"})
	if got.ProviderAPIKey != "from-prov-file" || got.FallbackAPIKey != "from-fb-file" || got.SupportAPIKey != "from-sup-file" {
		t.Fatalf("unexpected secret file resolution: %+v", got)
	}

	// Direct env takes precedence over *_FILE.
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "direct-env")
	got = ResolveEnv(Config{})
	if got.ProviderAPIKey != "direct-env" {
		t.Fatalf("expected direct env precedence, got %q", got.ProviderAPIKey)
	}

	// Unreadable file falls back cleanly to config file value.
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY_FILE", filepath.Join(dir, "missing"))
	got = ResolveEnv(Config{ProviderAPIKey: "fallback-cfg"})
	if got.ProviderAPIKey != "fallback-cfg" {
		t.Fatalf("expected fallback to config file value, got %q", got.ProviderAPIKey)
	}
}
