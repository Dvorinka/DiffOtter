package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSCIMStartupRefusal(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "missing.config.json")
	operatorToken := strings.Repeat("o", 32)
	scimToken := strings.Repeat("s", 32)

	t.Setenv("DIFFOTTER_TEAM_MODE", "false")
	t.Setenv("DIFFOTTER_API_TOKEN", operatorToken)
	t.Setenv("DIFFOTTER_SCIM_TOKEN", scimToken)
	code, out, errOut := runCLI(t, t.TempDir(), "api", "serve", "--dsn", "host=127.0.0.1 port=1 user=x dbname=x", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "requires DIFFOTTER_TEAM_MODE=true") {
		t.Fatalf("SCIM without team mode: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	t.Setenv("DIFFOTTER_TEAM_MODE", "true")
	code, out, errOut = runCLI(t, t.TempDir(), "api", "serve", "--demo", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "requires --dsn") {
		t.Fatalf("SCIM without Postgres: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	t.Setenv("DIFFOTTER_SCIM_TOKEN", "short")
	code, out, errOut = runCLI(t, t.TempDir(), "api", "serve", "--dsn", "host=127.0.0.1 port=1 user=x dbname=x", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "between 32 and 512") {
		t.Fatalf("short SCIM token: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	t.Setenv("DIFFOTTER_SCIM_TOKEN", operatorToken)
	code, out, errOut = runCLI(t, t.TempDir(), "api", "serve", "--dsn", "host=127.0.0.1 port=1 user=x dbname=x", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "must differ from apiToken") {
		t.Fatalf("shared operator and SCIM token: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
