package settings

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPrecedenceAndBootstrapBoundary(t *testing.T) {
	env := map[string]string{
		"DIFFOTTER_DSN":             "postgres://secret",
		"DIFFOTTER_WORK_MODE":       "triage",
		"DIFFOTTER_PUBLISH_ENABLED": "false",
		"DIFFOTTER_REVIEW_DRAFTS":   "true",
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	overrides := map[string]string{
		"workMode":       "overview",
		"publishEnabled": "true",
		"dsn":            "should-ignore",
	}
	fields := Resolve(overrides, lookup, map[string]string{"DIFFOTTER_WORK_MODE": "triage"})
	byKey := map[string]EffectiveField{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	if byKey["workMode"].Value != "overview" || byKey["workMode"].Source != SourceOverride || !byKey["workMode"].Drifted {
		t.Fatalf("workMode override should win over env and report drift: %+v", byKey["workMode"])
	}
	if byKey["reviewDrafts"].Value != "true" || byKey["reviewDrafts"].Source != SourceEnvironment {
		t.Fatalf("reviewDrafts should fall back to env: %+v", byKey["reviewDrafts"])
	}
	if byKey["reviewCadence"].Value != "every_push" || byKey["reviewCadence"].Source != SourceDefault {
		t.Fatalf("reviewCadence should fall back to default: %+v", byKey["reviewCadence"])
	}
	if byKey["dsn"].Source != SourceBootstrap || byKey["dsn"].Value != "" || !byKey["dsn"].KeySet {
		t.Fatalf("dsn must stay bootstrap-only and redacted: %+v", byKey["dsn"])
	}
}

func TestAtomicManagedEnvWritebackAndSafety(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "operator.env")
	initial := "# Keep this comment\nUNMANAGED_KEY=stay-here\nDIFFOTTER_WORK_MODE=triage\n"
	if err := os.WriteFile(envPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{
		"workMode":       "overview",
		"publishEnabled": "true",
		"apiBaseUrl":     "https://diffotter.example.com",
	}
	st := SyncManagedEnv(envPath, overrides)
	if st.State != "synced" {
		t.Fatalf("sync failed: %+v", st)
	}
	fi, err := os.Stat(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", fi.Mode().Perm())
	}
	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "# Keep this comment") || !strings.Contains(s, "UNMANAGED_KEY=stay-here") {
		t.Fatalf("comments or unmanaged keys lost:\n%s", s)
	}
	if !strings.Contains(s, "DIFFOTTER_WORK_MODE=overview") || !strings.Contains(s, "DIFFOTTER_PUBLISH_ENABLED=true") {
		t.Fatalf("overrides missing:\n%s", s)
	}

	// Unsetting removes owned key from managed file while preserving unmanaged.
	delete(overrides, "publishEnabled")
	st = SyncManagedEnv(envPath, overrides)
	if st.State != "synced" {
		t.Fatalf("resync failed: %+v", st)
	}
	raw, _ = os.ReadFile(envPath)
	if strings.Contains(string(raw), "DIFFOTTER_PUBLISH_ENABLED") {
		t.Fatalf("unset key should be removed:\n%s", string(raw))
	}

	// Symlink refusal.
	linkPath := filepath.Join(dir, "sym.env")
	if err := os.Symlink(envPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if st := SyncManagedEnv(linkPath, overrides); st.State != "error" {
		t.Fatalf("expected symlink refusal, got %+v", st)
	}

	// Concurrent writers keep file consistent and bounded backups.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = SyncManagedEnv(envPath, overrides)
		}()
	}
	wg.Wait()
	baks, _ := filepath.Glob(envPath + ".bak-*")
	if len(baks) > maxEnvBackups {
		t.Fatalf("expected <= %d backups, got %d", maxEnvBackups, len(baks))
	}
}
