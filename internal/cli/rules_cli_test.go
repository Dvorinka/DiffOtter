package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
)

func TestRulesCockpitAndPresetsCLI(t *testing.T) {
	// Offline demo rules learn.
	var out, errOut bytes.Buffer
	if code := Run([]string{"rules", "learn", "--demo", "--dry-run", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("rules learn --demo failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"shadow_only"`) || !strings.Contains(out.String(), `"learned_reviews"`) {
		t.Fatalf("unexpected rules learn output: %s", out.String())
	}

	// Remote cockpit and presets against loopback demo server.
	srv := api.New(api.NewDemoStore(), api.WithMeta(api.ServerMeta{Mode: "demo", Workspace: "shadow", Version: "2.3.1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	out.Reset()
	errOut.Reset()
	if code := Run([]string{"workspace", "cockpit", "--days", "15", "--api-url", ts.URL, "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("workspace cockpit failed (%d): %s", code, errOut.String())
	}
	var cp map[string]any
	if err := json.Unmarshal(out.Bytes(), &cp); err != nil || cp["productivity"] == nil {
		t.Fatalf("unexpected cockpit CLI json: err=%v body=%s", err, out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := Run([]string{"providers", "presets", "--api-url", ts.URL, "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("providers presets failed (%d): %s", code, errOut.String())
	}
	if strings.Contains(out.String(), ":free") || !strings.Contains(out.String(), `"ollama"`) {
		t.Fatalf("unexpected presets CLI output: %s", out.String())
	}
}
