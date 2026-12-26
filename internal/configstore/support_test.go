package configstore

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func clearSupportEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DIFFOTTER_SUPPORT_PROVIDER", "DIFFOTTER_SUPPORT_URL", "DIFFOTTER_SUPPORT_MODEL",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_SUPPORT_ZDR", "DIFFOTTER_SUPPORT_PROVIDER_ONLY",
	} {
		t.Setenv(key, "")
	}
}

func TestSupportConfigResolveEnvPrecedence(t *testing.T) {
	clearSupportEnv(t)
	zdroff := false
	fileCfg := Config{
		SupportProvider:     "decisions",
		SupportURL:          "https://file.example.com/decisions",
		SupportModel:        "file-model",
		SupportAPIKey:       "file-key",
		SupportAllowPrivate: false,
		SupportZDR:          &zdroff,
		SupportProviderOnly: []string{"acme"},
	}
	// No env set: file values win.
	got := ResolveEnv(fileCfg)
	if got.SupportProvider != "decisions" || got.SupportURL != "https://file.example.com/decisions" ||
		got.SupportModel != "file-model" || got.SupportAPIKey != "file-key" ||
		got.SupportAllowPrivate || got.SupportZDR == nil || *got.SupportZDR ||
		!reflect.DeepEqual(got.SupportProviderOnly, []string{"acme"}) {
		t.Fatalf("file precedence = %+v", got)
	}
	// Env overrides file values for every support field.
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER", "jev")
	t.Setenv("DIFFOTTER_SUPPORT_URL", "https://env.example.com/decisions")
	t.Setenv("DIFFOTTER_SUPPORT_MODEL", "env-model")
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", "env-key")
	t.Setenv("DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP", "true")
	t.Setenv("DIFFOTTER_SUPPORT_ZDR", "true")
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER_ONLY", "typesafe, typesafe/zdr")
	got = ResolveEnv(fileCfg)
	if got.SupportProvider != "jev" || got.SupportURL != "https://env.example.com/decisions" ||
		got.SupportModel != "env-model" || got.SupportAPIKey != "env-key" ||
		!got.SupportAllowPrivate || got.SupportZDR == nil || !*got.SupportZDR ||
		!reflect.DeepEqual(got.SupportProviderOnly, []string{"typesafe", "typesafe/zdr"}) {
		t.Fatalf("env precedence = %+v", got)
	}
	t.Setenv("DIFFOTTER_SUPPORT_ZDR", "false")
	got = ResolveEnv(fileCfg)
	if got.SupportZDR == nil || *got.SupportZDR {
		t.Fatalf("ZDR false env parse = %+v", got.SupportZDR)
	}
}

func TestSupportConfigRedactionStatusAndMerge(t *testing.T) {
	zdroff := false
	cfg := Config{
		SupportProvider:     "jev",
		SupportURL:          "https://openrouter.ai/api/v1/decisions",
		SupportModel:        "typesafe/jev-1.14",
		SupportAPIKey:       "support-secret-value",
		SupportAllowPrivate: true,
		SupportZDR:          &zdroff,
		SupportProviderOnly: []string{"typesafe/zdr"},
	}
	red := Redacted(cfg)
	if red.SupportAPIKey != RedactedPlaceholder {
		t.Fatalf("SupportAPIKey not redacted: %q", red.SupportAPIKey)
	}
	if cfg.SupportAPIKey != "support-secret-value" {
		t.Fatal("Redacted mutated original config")
	}
	status := StatusOf(cfg)
	if !status.SupportAPIKeySet {
		t.Fatal("SupportAPIKeySet = false")
	}
	if StatusOf(Config{}).SupportAPIKeySet {
		t.Fatal("empty SupportAPIKeySet = true")
	}

	// Blank or redacted placeholder preserves stored secret; explicit clear removes it.
	merged := MergeUpdate(cfg, Config{
		SupportProvider:     "jev",
		SupportURL:          "https://openrouter.ai/api/v1/decisions",
		SupportModel:        "typesafe/jev-1.14",
		SupportAPIKey:       RedactedPlaceholder,
		SupportProviderOnly: []string{"typesafe"},
	}, ClearSecrets{})
	if merged.SupportAPIKey != "support-secret-value" {
		t.Fatalf("blank merge lost secret: %q", merged.SupportAPIKey)
	}
	if merged.SupportZDR == nil || *merged.SupportZDR {
		t.Fatal("merge did not preserve existing SupportZDR pointer when incoming nil")
	}
	if !reflect.DeepEqual(merged.SupportProviderOnly, []string{"typesafe"}) {
		t.Fatalf("provider only = %v", merged.SupportProviderOnly)
	}
	cleared := MergeUpdate(cfg, Config{
		SupportProvider: "jev",
		SupportAPIKey:   "new-secret",
	}, ClearSecrets{SupportAPIKey: true})
	if cleared.SupportAPIKey != "" {
		t.Fatalf("ClearSecrets.SupportAPIKey did not clear: %q", cleared.SupportAPIKey)
	}
	zdrTrue := true
	updated := MergeUpdate(cfg, Config{SupportZDR: &zdrTrue, SupportAPIKey: "rotated"}, ClearSecrets{})
	if updated.SupportAPIKey != "rotated" || updated.SupportZDR == nil || !*updated.SupportZDR {
		t.Fatalf("merge update = %+v", updated)
	}

	path := filepath.Join(t.TempDir(), "ops.json")
	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config perms = %v err=%v", info.Mode().Perm(), err)
	}
	readBack, err := Read(path)
	if err != nil || readBack.SupportAPIKey != "support-secret-value" || readBack.SupportProvider != "jev" ||
		readBack.SupportZDR == nil || *readBack.SupportZDR || !reflect.DeepEqual(readBack.SupportProviderOnly, []string{"typesafe/zdr"}) {
		t.Fatalf("read back = %+v err=%v", readBack, err)
	}
}

func TestValidateSupportProviderSupportURLAndProviderURLs(t *testing.T) {
	for _, bad := range []Config{
		{ProviderURL: "https://metadata.google.internal/v1"},
		{ProviderURL: "http://169.254.169.254/latest"},
		{ProviderURL: "http://100.100.100.200/v1"},
		{ProviderURL: "https://metadata/v1"},
		{FallbackURL: "https://instance-data.ec2.internal/v1"},
		{FallbackURL: "http://192.168.1.5:11434/v1", ProviderAllowPrivate: false},
		{SupportProvider: "other"},
		{SupportURL: "https://metadata.google.internal/decisions"},
		{SupportURL: "http://169.254.169.254/decisions"},
		{SupportURL: "http://fd00:ec2::254/decisions"},
		{SupportURL: "https://instance-data/decisions"},
		{SupportURL: "https://168.63.129.16/decisions"},
		{SupportURL: "https://192.0.0.192/decisions"},
		{SupportURL: "http://example.test/decisions"},
		{SupportURL: "http://192.168.10.20:8000/decisions", SupportAllowPrivate: false},
		{SupportURL: "https://user:pass@example.test/decisions"},
		{SupportURL: "https://example.test/decisions?key=secret"},
		{SupportURL: "ftp://example.test/decisions"},
	} {
		if err := Validate(bad); err == nil {
			t.Fatalf("invalid config accepted: %+v", bad)
		}
	}
	for _, good := range []Config{
		{},
		{ProviderURL: "https://provider.example.com/v1/chat/completions"},
		{ProviderURL: "http://127.0.0.1:11434/v1/chat/completions"},
		{ProviderURL: "http://[::1]:11434/v1/chat/completions"},
		{ProviderURL: "http://192.168.1.5:11434/v1/chat/completions", ProviderAllowPrivate: true},
		{FallbackURL: "https://fallback.example.com/v1"},
		{SupportProvider: "jev"},
		{SupportProvider: "decisions", SupportURL: "https://decisions.example.com/decisions", SupportModel: "local/model"},
		{SupportURL: "http://127.0.0.1:9000/decisions"},
		{SupportURL: "http://10.0.0.5:9000/decisions", SupportAllowPrivate: true},
	} {
		if err := Validate(good); err != nil {
			t.Fatalf("valid config rejected: %+v: %v", good, err)
		}
	}
}
