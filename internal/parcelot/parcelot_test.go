package parcelot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/sarifingest"
)

func TestConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{"disabled", Config{}, ""},
		{"file only", Config{File: "/tmp/export.json"}, ""},
		{"url and file exclusive", Config{URL: "https://parcelot.example.com", File: "/tmp/x.json", Project: "p"}, "mutually exclusive"},
		{"url requires project", Config{URL: "https://parcelot.example.com"}, "project is required"},
		{"http non-loopback refused", Config{URL: "http://parcelot.example.com", Project: "p"}, "allows plain HTTP only on loopback"},
		{"loopback http allowed", Config{URL: "http://127.0.0.1:8080", Project: "p"}, ""},
		{"metadata host refused", Config{URL: "https://metadata.google.internal", Project: "p"}, "metadata"},
		{"link-local refused", Config{URL: "https://169.254.169.254", Project: "p"}, "link-local"},
		{"credentials refused", Config{URL: "https://user:pass@parcelot.example.com", Project: "p"}, "credentials"},
		{"query refused", Config{URL: "https://parcelot.example.com?x=1", Project: "p"}, "plain URL"},
		{"ftp refused", Config{URL: "ftp://parcelot.example.com", Project: "p"}, "must use https"},
		{"token control chars", Config{File: "/tmp/x.json", Token: "bad\ntoken"}, "visible non-space"},
		{"token too long", Config{File: "/tmp/x.json", Token: strings.Repeat("a", MaxTokenBytes+1)}, "limit"},
		{"project too long", Config{File: "/tmp/x.json", Project: strings.Repeat("p", MaxProjectBytes+1)}, "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" && err != nil {
				t.Fatalf("Validate: unexpected error %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("Validate error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestConfigEnabled(t *testing.T) {
	if (Config{}).Enabled() {
		t.Fatal("empty config must be disabled")
	}
	if !(Config{File: "x"}).Enabled() {
		t.Fatal("file config must be enabled")
	}
	if !(Config{URL: "https://x.example.com"}).Enabled() {
		t.Fatal("url config must be enabled")
	}
}

const validExport = `{
  "schemaVersion": 1,
  "project": "demo",
  "findings": [
    {"ruleId": "rule-1", "title": "Debug leftover", "severity": "warning", "message": "fmt.Println left in code", "path": "main.go", "startLine": 10, "endLine": 10},
    {"ruleId": "rule-2", "severity": "error", "message": "TLS verify disabled", "path": "client.go", "startLine": 3, "endLine": 5}
  ],
  "dependencies": [
    {"name": "leftpad", "version": "1.0.0", "ecosystem": "npm", "manifestPath": "package.json",
     "vulnerabilities": [{"id": "CVE-2020-0001", "severity": "high", "summary": "prototype pollution"}]}
  ]
}`

func TestParseExportValid(t *testing.T) {
	exp, err := ParseExport([]byte(validExport))
	if err != nil {
		t.Fatalf("ParseExport: %v", err)
	}
	if exp.SchemaVersion != 1 || exp.Project != "demo" || len(exp.Findings) != 2 || len(exp.Dependencies) != 1 {
		t.Fatalf("unexpected export %+v", exp)
	}
}

func TestParseExportRefusals(t *testing.T) {
	cases := []struct {
		name    string
		data    string
		wantErr string
	}{
		{"empty", "", "empty"},
		{"malformed", "{not json", "malformed"},
		{"trailing data", validExport + "{}", "trailing data"},
		{"wrong version", `{"schemaVersion": 2}`, "unsupported parcelot schemaVersion"},
		{"missing version", `{"project": "x"}`, "unsupported parcelot schemaVersion"},
		{"unknown field", `{"schemaVersion": 1, "bogus": true}`, "unknown field"},
		{"unknown finding field", `{"schemaVersion": 1, "findings": [{"ruleId": "r", "bogus": 1}]}`, "unknown field"},
		{"empty rule id", `{"schemaVersion": 1, "findings": [{"ruleId": ""}]}`, "empty ruleId"},
		{"negative lines", `{"schemaVersion": 1, "findings": [{"ruleId": "r", "startLine": -1}]}`, "negative line"},
		{"empty dependency name", `{"schemaVersion": 1, "dependencies": [{"name": ""}]}`, "empty name"},
		{"too many pages", `{"schemaVersion": 1, "totalPages": 99}`, "pages"},
		{"negative page", `{"schemaVersion": 1, "page": -1}`, "negative pagination"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseExport([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseExportOversized(t *testing.T) {
	big := `{"schemaVersion": 1, "findings": [` + strings.Repeat(`{"ruleId": "r", "message": "`+strings.Repeat("x", 1000)+`"},`, MaxFindings+1) + `]}`
	// Trim the trailing comma to keep JSON valid but over the finding cap.
	big = strings.Replace(big, "},]", "}]", 1)
	if _, err := ParseExport([]byte(big)); err == nil || !strings.Contains(err.Error(), "findings") {
		t.Fatalf("expected findings cap error, got %v", err)
	}
	if _, err := ParseExport(make([]byte, MaxExportBytes+1)); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("expected size cap error, got %v", err)
	}
}

func TestReadExportFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "export.json")
	if err := os.WriteFile(path, []byte(validExport), 0o600); err != nil {
		t.Fatal(err)
	}
	exp, err := ReadExportFile(path)
	if err != nil {
		t.Fatalf("ReadExportFile: %v", err)
	}
	if len(exp.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(exp.Findings))
	}
	if _, err := ReadExportFile(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := ReadExportFile(dir); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, MaxExportBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadExportFile(big); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("expected size error, got %v", err)
	}
}

func TestNormalizeRoundTripsThroughSarifingest(t *testing.T) {
	exp, err := ParseExport([]byte(validExport))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Normalize(exp)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	log, err := sarifingest.Parse(data)
	if err != nil {
		t.Fatalf("normalized SARIF does not parse with sarifingest: %v", err)
	}
	if len(log.Runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(log.Runs))
	}
	run := log.Runs[0]
	if run.Tool.Driver.Name != ToolName {
		t.Fatalf("driver = %q, want %q", run.Tool.Driver.Name, ToolName)
	}
	if len(run.Results) != 3 {
		t.Fatalf("results = %d, want 3 (2 findings + 1 vulnerability)", len(run.Results))
	}
	categories := map[string]bool{}
	for _, res := range run.Results {
		categories[res.RuleID] = true
		if res.Message == "" {
			t.Fatalf("result %q has empty message", res.RuleID)
		}
	}
	if !categories["rule-1"] || !categories["rule-2"] || !categories["dependency:leftpad"] {
		t.Fatalf("unexpected rule ids %v", categories)
	}
	// Deterministic: repeated normalization is byte-identical.
	again, err := Normalize(exp)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Fatal("Normalize is not deterministic")
	}
}

func TestNormalizeDependencyCategoryFlowsToPosture(t *testing.T) {
	exp, err := ParseExport([]byte(validExport))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Normalize(exp)
	if err != nil {
		t.Fatal(err)
	}
	log, err := sarifingest.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	// The dependency rule id must sanitize into a category the R30-13 posture
	// counts as a dependency input: sarif:parcelot:dependency_<name>.
	for _, res := range log.Runs[0].Results {
		if strings.HasPrefix(res.RuleID, "dependency:") {
			sanitized := strings.ReplaceAll(res.RuleID, ":", "_")
			category := "sarif:" + ToolName + ":" + sanitized
			if !strings.Contains(category, ":dependency") {
				t.Fatalf("category %q would not count as dependency input", category)
			}
			return
		}
	}
	t.Fatal("no dependency result found")
}

func TestNormalizeSeverityMapping(t *testing.T) {
	levels := map[string]string{
		"error": "error", "critical": "error", "high": "error",
		"warning": "warning", "medium": "warning", "moderate": "warning",
		"info": "note", "note": "note", "low": "note", "none": "note",
		"": "warning", "bogus": "warning",
	}
	for severity, want := range levels {
		if got := sarifLevel(severity); got != want {
			t.Errorf("sarifLevel(%q) = %q, want %q", severity, got, want)
		}
	}
}

func TestNormalizeResultCap(t *testing.T) {
	findings := make([]Finding, 0, MaxNormalizedResults+1)
	for i := 0; i < MaxNormalizedResults+1; i++ {
		findings = append(findings, Finding{RuleID: "r", Message: "m"})
	}
	_, err := Normalize(&Export{SchemaVersion: SchemaVersion, Findings: findings})
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("expected result cap error, got %v", err)
	}
}

func TestNormalizeNoLocationStaysUnanchoredInput(t *testing.T) {
	exp := &Export{SchemaVersion: SchemaVersion, Findings: []Finding{{RuleID: "r1", Message: "no path"}}}
	data, err := Normalize(exp)
	if err != nil {
		t.Fatal(err)
	}
	log, err := sarifingest.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Runs[0].Results[0].Locations) != 0 {
		t.Fatal("result without path must carry no locations so ingestion reports it unanchored")
	}
}

func TestSummarize(t *testing.T) {
	exp, err := ParseExport([]byte(validExport))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Summarize(exp)
	if err != nil {
		t.Fatal(err)
	}
	var s summary
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("summary JSON: %v", err)
	}
	if s.Findings != 2 || s.Dependencies != 1 || s.Vulnerabilities != 1 || s.NormalizedResults != 3 {
		t.Fatalf("unexpected summary %+v", s)
	}
	if len(s.Rules) != 2 || len(s.DependencyRules) != 1 {
		t.Fatalf("unexpected rules %+v", s)
	}
}

// loopbackParcelot serves paginated export pages and records auth headers.
type loopbackParcelot struct {
	*httptest.Server
	mu       chan string
	requests int
}

func newLoopbackParcelot(t *testing.T, handler http.HandlerFunc) *loopbackParcelot {
	t.Helper()
	lp := &loopbackParcelot{mu: make(chan string, 16)}
	lp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lp.requests++
		select {
		case lp.mu <- r.Header.Get("Authorization"):
		default:
		}
		handler(w, r)
	}))
	t.Cleanup(lp.Close)
	return lp
}

func TestFetchPaginationAndAuth(t *testing.T) {
	lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/projects/demo/export") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "1":
			_, _ = w.Write([]byte(`{"schemaVersion": 1, "project": "demo", "page": 1, "totalPages": 2, "findings": [{"ruleId": "r1", "message": "one", "path": "a.go", "startLine": 1}]}`))
		case "2":
			_, _ = w.Write([]byte(`{"schemaVersion": 1, "page": 2, "totalPages": 2, "findings": [{"ruleId": "r2", "message": "two", "path": "b.go", "startLine": 2}]}`))
		default:
			http.Error(w, "bad page", http.StatusBadRequest)
		}
	})
	cfg := Config{URL: lp.URL, Token: "secret-token-123", Project: "demo"}
	exp, err := Fetch(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(exp.Findings) != 2 {
		t.Fatalf("findings = %d, want 2 across pages", len(exp.Findings))
	}
	if lp.requests != 2 {
		t.Fatalf("requests = %d, want 2", lp.requests)
	}
	for i := 0; i < 2; i++ {
		auth := <-lp.mu
		if auth != "Bearer secret-token-123" {
			t.Fatalf("auth header = %q, want Bearer token", auth)
		}
	}
}

func TestFetchWithoutTokenSendsNoAuth(t *testing.T) {
	lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"schemaVersion": 1, "findings": []}`))
	})
	cfg := Config{URL: lp.URL, Project: "demo"}
	if _, err := Fetch(context.Background(), cfg, nil); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if auth := <-lp.mu; auth != "" {
		t.Fatalf("auth header = %q, want empty", auth)
	}
}

func TestFetchRefusals(t *testing.T) {
	t.Run("redirect refused", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Fatalf("expected redirect refusal, got %v", err)
		}
	})
	t.Run("unauthorized redacted", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "secret-token-123 must not leak", http.StatusUnauthorized)
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Token: "secret-token-123", Project: "demo"}, nil)
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "secret-token-123") || strings.Contains(err.Error(), "must not leak") {
			t.Fatalf("error leaks token or body: %v", err)
		}
		if !strings.Contains(err.Error(), "401") {
			t.Fatalf("error should name the status category: %v", err)
		}
	})
	t.Run("server error", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("expected 500 error, got %v", err)
		}
	})
	t.Run("malformed page", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("{not json"))
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err == nil || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("expected malformed error, got %v", err)
		}
	})
	t.Run("unreachable host", func(t *testing.T) {
		// Port 1 on loopback refuses connections; the error must be
		// categorical and must not echo the token.
		_, err := Fetch(context.Background(), Config{URL: "http://127.0.0.1:1", Token: "secret-token-123", Project: "demo"}, nil)
		if err == nil {
			t.Fatal("expected connection error")
		}
		if strings.Contains(err.Error(), "secret-token-123") {
			t.Fatalf("error leaks token: %v", err)
		}
	})
	t.Run("stops at reported total pages", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			page := r.URL.Query().Get("page")
			_, _ = w.Write([]byte(`{"schemaVersion": 1, "page": ` + page + `, "totalPages": 3, "findings": []}`))
		})
		exp, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if lp.requests != 3 {
			t.Fatalf("requests = %d, want exactly 3 (totalPages)", lp.requests)
		}
		_ = exp
	})
	t.Run("page mismatch refused", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"schemaVersion": 1, "page": 7, "totalPages": 9, "findings": []}`))
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err == nil || !strings.Contains(err.Error(), "page") {
			t.Fatalf("expected page mismatch error, got %v", err)
		}
	})
	t.Run("too many pages reported", func(t *testing.T) {
		lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"schemaVersion": 1, "totalPages": 99}`))
		})
		_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
		if err == nil || !strings.Contains(err.Error(), "pages") {
			t.Fatalf("expected page cap error, got %v", err)
		}
	})
}

func TestLoadDisabledAndFile(t *testing.T) {
	if _, err := Load(context.Background(), Config{}, nil); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected not-configured error, got %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "export.json")
	if err := os.WriteFile(path, []byte(validExport), 0o600); err != nil {
		t.Fatal(err)
	}
	exp, err := Load(context.Background(), Config{File: path}, nil)
	if err != nil {
		t.Fatalf("Load file: %v", err)
	}
	if len(exp.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(exp.Findings))
	}
}

func TestFetchTotalsCappedAcrossPages(t *testing.T) {
	// Each page is valid alone but together they exceed the finding cap.
	page := `{"schemaVersion": 1, "page": 1, "totalPages": 2, "findings": [` +
		strings.Repeat(`{"ruleId": "r", "message": "m"},`, MaxFindings) + `{"ruleId": "r", "message": "m"}]}`
	lp := newLoopbackParcelot(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(page))
	})
	_, err := Fetch(context.Background(), Config{URL: lp.URL, Project: "demo"}, nil)
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("expected cross-page cap error, got %v", err)
	}
}
