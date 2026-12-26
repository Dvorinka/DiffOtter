package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func writePilotManifest(t *testing.T, workspace, cases string) string {
	t.Helper()
	writeFile(t, workspace, "manifest.json", cases)
	return filepath.Join(workspace, "manifest.json")
}

func readPilotLedger(t *testing.T, path string) []pilotRow {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read ledger %s: %v", path, err)
	}
	var rows []pilotRow
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row pilotRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("parse ledger row: %v\n%s", err, line)
		}
		rows = append(rows, row)
	}
	return rows
}

func readPilotExport(t *testing.T, path string) pilotExport {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read export %s: %v", path, err)
	}
	var export pilotExport
	if err := json.Unmarshal(data, &export); err != nil {
		t.Fatalf("parse export: %v\n%s", err, data)
	}
	return export
}

// newPilotRepo commits initial and then applies modified as a working-tree
// change. Passing the same content for both yields a clean no-diff case.
func newPilotRepo(t *testing.T, workspace, name, initial, modified string) string {
	t.Helper()
	repo := filepath.Join(workspace, name)
	initEvalRepo(t, repo)
	writeFile(t, repo, "a.txt", initial)
	commitAll(t, repo, "initial")
	if modified != initial {
		writeFile(t, repo, "a.txt", modified)
	}
	return repo
}

func TestEvalWritesLedgerAndExport(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	newPilotRepo(t, workspace, "clean", "one\n", "one\n")
	newPilotRepo(t, workspace, "conflict", "one\n", "one\n<<<<<<< HEAD\n")
	manifest := writePilotManifest(t, workspace, `{
		"schemaVersion": 1,
		"name": "artifacts",
		"cases": [
			{"id": "clean-case", "repo": "clean", "expect": {"verdict": "clean", "findings": []}},
			{"id": "wrong-case", "repo": "conflict", "expect": {"verdict": "clean", "findings": []}},
			{"id": "broken-case", "repo": "does-not-exist", "expect": {"verdict": "clean", "findings": []}}
		]
	}`)
	manifestBytes, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	ledger := filepath.Join(workspace, "ledger.jsonl")
	export := filepath.Join(workspace, "export.json")

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json",
		"--engine", "diffotter", "--build", "abc123",
		"--ledger", ledger, "--export", export)
	if code != 1 {
		t.Fatalf("eval: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if errOut != "" {
		t.Fatalf("stderr not empty: %q", errOut)
	}

	rows := readPilotLedger(t, ledger)
	if len(rows) != 3 {
		t.Fatalf("ledger rows = %d, want 3 (pass/fail/error must all be retained)", len(rows))
	}
	byCase := map[string]pilotRow{}
	for _, row := range rows {
		byCase[row.CaseID] = row
		if row.SchemaVersion != pilotSchemaVersion || row.Kind != "pilot-ledger-row" {
			t.Fatalf("row envelope wrong: %+v", row)
		}
		if row.Engine != "diffotter" || row.BuildSHA != "abc123" {
			t.Fatalf("row engine/build wrong: %+v", row)
		}
		if row.ManifestDigest != sha256Hex(manifestBytes) {
			t.Fatalf("row manifest digest mismatch: %s", row.ManifestDigest)
		}
		if !strings.HasSuffix(row.Ops.ReplayCommand, "--engine diffotter --format json") {
			t.Fatalf("replay command wrong: %q", row.Ops.ReplayCommand)
		}
		if row.Cost.CostKnown || row.Cost.UnknownReason == "" {
			t.Fatalf("cost should be explicit unknown: %+v", row.Cost)
		}
		if row.Ops.Attempts != 1 {
			t.Fatalf("attempts = %d, want 1", row.Ops.Attempts)
		}
	}
	if row, ok := byCase["broken-case"]; !ok || row.Ops.Status != "error" || row.Ops.Error == "" {
		t.Fatalf("errored case not retained as error: %+v", byCase["broken-case"])
	}
	if row, ok := byCase["wrong-case"]; !ok || row.Ops.Status != "fail" || row.Decision.Matched != 0 || len(row.Decision.Unexpected) != 1 {
		t.Fatalf("failed case not retained with decision: %+v", byCase["wrong-case"])
	}
	if row, ok := byCase["clean-case"]; !ok || row.Ops.Status != "pass" || row.Decision.Matched != 0 {
		t.Fatalf("passing case wrong: %+v", byCase["clean-case"])
	}

	exported := readPilotExport(t, export)
	if exported.SchemaVersion != pilotExportSchemaVersion || exported.Kind != "pilot-export" {
		t.Fatalf("export envelope wrong: %+v", exported)
	}
	if exported.Engine != "diffotter" || exported.BuildSHA != "abc123" {
		t.Fatalf("export engine/build wrong: %+v", exported)
	}
	if exported.ManifestDigest != sha256Hex(manifestBytes) {
		t.Fatalf("export manifest digest mismatch")
	}
	if exported.Redactions != 0 {
		t.Fatalf("export should have no redactions for this clean manifest, got %d", exported.Redactions)
	}
	if len(exported.Rows) != 3 {
		t.Fatalf("export rows = %d, want 3", len(exported.Rows))
	}
	if exported.GeneratedAt == "" || exported.ReplayCommand == "" {
		t.Fatalf("export missing generation/replay metadata: %+v", exported)
	}
	if exported.Permissions == "" || exported.SourceScope == "" {
		t.Fatalf("export missing scope/permissions: %+v", exported)
	}
}

func TestEvalExportRedactsCredentials(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	token := "ghp_" + strings.Repeat("A", 30)
	// Put the secret in the repository directory name so it lands in an exported
	// string field (case.repo) without touching the case identity.
	newPilotRepo(t, workspace, token, "one\n", "one\n")
	manifest := writePilotManifest(t, workspace, `{
		"schemaVersion": 1,
		"cases": [
			{"id": "clean", "repo": "`+token+`", "expect": {"verdict": "clean", "findings": []}}
		]
	}`)
	ledger := filepath.Join(workspace, "ledger.jsonl")
	export := filepath.Join(workspace, "export.json")

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json",
		"--ledger", ledger, "--export", export)
	if code != 0 || errOut != "" {
		t.Fatalf("eval: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	exportData, err := os.ReadFile(export)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if strings.Contains(string(exportData), token) {
		t.Fatalf("export leaked credential: %s", string(exportData))
	}
	exported := readPilotExport(t, export)
	if exported.Redactions < 1 {
		t.Fatalf("expected at least one redaction, got %d", exported.Redactions)
	}
	if len(exported.Rows) != 1 || exported.Rows[0].Case.Repo != "[redacted]" {
		t.Fatalf("repo should be redacted in export: %+v", exported.Rows)
	}
	// The ledger is operator-owned and keeps the local identity.
	rows := readPilotLedger(t, ledger)
	if len(rows) != 1 || rows[0].Case.Repo != token {
		t.Fatalf("ledger should keep the local repo identity: %+v", rows)
	}
}

func TestRedactStripsSecretKeysAndValues(t *testing.T) {
	dotToken := "dot_" + strings.Repeat("D", 24)
	input := map[string]any{
		"Authorization": "Bearer ghp_" + strings.Repeat("B", 30),
		"apiKey":        "AKIA" + strings.Repeat("C", 16),
		"dot_error":     "request failed with token=" + dotToken,
		dotToken:        "value-under-secret-key",
		"safe":          "ordinary value",
		"nested": []any{
			map[string]any{"client_secret": "s3cr3t"},
			map[string]any{"ok": true},
		},
	}
	redacted, replacements := redact(input)
	if replacements < 5 {
		t.Fatalf("replacements = %d, want >= 5", replacements)
	}
	out, err := json.Marshal(redacted)
	if err != nil {
		t.Fatalf("marshal redacted: %v", err)
	}
	text := string(out)
	for _, secret := range []string{"ghp_" + strings.Repeat("B", 30), "AKIA" + strings.Repeat("C", 16), "s3cr3t", dotToken} {
		if strings.Contains(text, secret) {
			t.Fatalf("redact leaked %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "[redacted]") {
		t.Fatalf("redact did not placeholder values: %s", text)
	}
	if !strings.Contains(text, `"dot_error":"[redacted]"`) {
		t.Fatalf("redact did not strip token in string value: %s", text)
	}
	if !strings.Contains(text, `"[redacted]":"value-under-secret-key"`) {
		t.Fatalf("redact did not sanitize secret-shaped map key: %s", text)
	}
	if !strings.Contains(text, "ordinary value") || !strings.Contains(text, `"ok":true`) {
		t.Fatalf("redact altered non-secret data: %s", text)
	}
}

func TestPilotPairGroupsByCaseAndMarksPaired(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	newPilotRepo(t, workspace, "clean", "one\n", "one\n")
	newPilotRepo(t, workspace, "conflict", "one\n", "one\n<<<<<<< HEAD\n")
	manifest := writePilotManifest(t, workspace, `{
		"schemaVersion": 1,
		"cases": [
			{"id": "clean", "repo": "clean", "expect": {"verdict": "clean", "findings": []}},
			{"id": "conflict", "repo": "conflict", "expect": {
				"verdict": "needs_attention",
				"findings": [{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}]
			}}
		]
	}`)

	diffLedger := filepath.Join(workspace, "diffotter.jsonl")
	baselineLedger := filepath.Join(workspace, "baseline.jsonl")
	for _, engine := range []string{"diffotter", "baseline"} {
		ledger := diffLedger
		if engine == "baseline" {
			ledger = baselineLedger
		}
		code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json",
			"--engine", engine, "--ledger", ledger)
		if code != 0 || errOut != "" {
			t.Fatalf("eval %s: code=%d stdout=%q stderr=%q", engine, code, out, errOut)
		}
	}

	code, out, errOut := runCLI(t, workspace, "pilot", "pair", "--format", "json", diffLedger, baselineLedger)
	if code != 0 || errOut != "" {
		t.Fatalf("pair: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report pairReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse pair report: %v\n%s", err, out)
	}
	if len(report.Cases) != 2 {
		t.Fatalf("pair cases = %d, want 2", len(report.Cases))
	}
	byCase := map[string]pairCase{}
	for _, caseEntry := range report.Cases {
		byCase[caseEntry.CaseID] = caseEntry
		if !caseEntry.Paired {
			t.Fatalf("case %s should be paired across two engines", caseEntry.CaseID)
		}
		if len(caseEntry.Engines) != 2 {
			t.Fatalf("case %s engines = %d, want 2", caseEntry.CaseID, len(caseEntry.Engines))
		}
	}
	conflict := byCase["conflict"]
	for _, engine := range conflict.Engines {
		if engine.Matched != 1 {
			t.Fatalf("conflict engine %s matched = %d, want 1", engine.Engine, engine.Matched)
		}
	}
	cleanCase := byCase["clean"]
	for _, engine := range cleanCase.Engines {
		if engine.Matched != 0 {
			t.Fatalf("clean engine %s matched = %d, want 0", engine.Engine, engine.Matched)
		}
	}

	// Single-engine ledger reports the case as not paired.
	code, out, errOut = runCLI(t, workspace, "pilot", "pair", "--format", "json", diffLedger)
	if code != 0 || errOut != "" {
		t.Fatalf("pair single: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var single pairReport
	if err := json.Unmarshal([]byte(out), &single); err != nil {
		t.Fatalf("parse single pair report: %v", err)
	}
	for _, caseEntry := range single.Cases {
		if caseEntry.Paired {
			t.Fatalf("single-engine case %s should not be paired", caseEntry.CaseID)
		}
		if len(caseEntry.Engines) != 1 {
			t.Fatalf("single case %s engines = %d, want 1", caseEntry.CaseID, len(caseEntry.Engines))
		}
	}
}

func TestPilotPairTextFormatAndErrors(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	newPilotRepo(t, workspace, "repo", "one\n", "one\n")
	manifest := writePilotManifest(t, workspace, `{
		"schemaVersion": 1,
		"cases": [
			{"id": "only", "repo": "repo", "expect": {"verdict": "clean", "findings": []}}
		]
	}`)
	ledger := filepath.Join(workspace, "ledger.jsonl")
	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json", "--ledger", ledger)
	if code != 0 || errOut != "" {
		t.Fatalf("eval: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, workspace, "pilot", "pair", ledger)
	if code != 0 || errOut != "" {
		t.Fatalf("pair text: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "only") || !strings.Contains(out, "(single)") || !strings.Contains(out, "status=pass") {
		t.Fatalf("text pair output missing expected content: %q", out)
	}

	code, _, errOut = runCLI(t, workspace, "pilot", "pair")
	if code != 2 || !strings.Contains(errOut, "requires at least one ledger path") {
		t.Fatalf("no ledger: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, workspace, "pilot", "pair", "--format", "xml", ledger)
	if code != 2 || !strings.Contains(errOut, "unsupported format") {
		t.Fatalf("bad format: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, workspace, "pilot", "pair", filepath.Join(workspace, "nope.jsonl"))
	if code != 1 || !strings.Contains(errOut, "read ledger") {
		t.Fatalf("missing ledger: code=%d stderr=%q", code, errOut)
	}

	bad := filepath.Join(workspace, "bad.jsonl")
	writeFile(t, workspace, "bad.jsonl", "{not json}\n")
	code, _, errOut = runCLI(t, workspace, "pilot", "pair", bad)
	if code != 1 || !strings.Contains(errOut, "read ledger") {
		t.Fatalf("malformed ledger: code=%d stderr=%q", code, errOut)
	}
}

func TestWriteLedgerPreservesAdjudicationOnRewrite(t *testing.T) {
	workspace := t.TempDir()
	ledger := filepath.Join(workspace, "ledger.jsonl")
	existing := pilotRow{
		SchemaVersion: pilotSchemaVersion,
		Kind:          "pilot-ledger-row",
		CaseID:        "case-x",
		Engine:        "diffotter",
		BuildSHA:      "sha1",
		Decision: pilotDecision{
			Matched:             1,
			AdjudicatedSeverity: "error",
			Rationale:           "confirmed by reviewer",
			Disagreement:        "none",
		},
	}
	if err := writeLedger(ledger, []pilotRow{existing}); err != nil {
		t.Fatalf("seed ledger: %v", err)
	}

	// Re-run the same case+engine with an empty adjudication and a new match
	// count; the notes must survive while the result updates.
	rerun := existing
	rerun.Decision = pilotDecision{Matched: 2}
	if err := writeLedger(ledger, []pilotRow{rerun}); err != nil {
		t.Fatalf("rewrite ledger: %v", err)
	}
	rows := readPilotLedger(t, ledger)
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1 (same case+engine replaced)", len(rows))
	}
	if rows[0].Decision.Matched != 2 {
		t.Fatalf("result not updated: matched = %d, want 2", rows[0].Decision.Matched)
	}
	if rows[0].Decision.AdjudicatedSeverity != "error" || rows[0].Decision.Rationale != "confirmed by reviewer" ||
		rows[0].Decision.Disagreement != "none" {
		t.Fatalf("adjudication notes not preserved: %+v", rows[0].Decision)
	}

	// Adding a different engine must not clobber the existing row or its notes.
	other := existing
	other.Engine = "baseline"
	other.Decision = pilotDecision{Matched: 0}
	if err := writeLedger(ledger, []pilotRow{other}); err != nil {
		t.Fatalf("add engine ledger: %v", err)
	}
	rows = readPilotLedger(t, ledger)
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %d, want 2 after adding engine", len(rows))
	}
	for _, row := range rows {
		if row.Engine == "diffotter" {
			if row.Decision.AdjudicatedSeverity != "error" || row.Decision.Rationale != "confirmed by reviewer" {
				t.Fatalf("existing adjudication clobbered by engine add: %+v", row.Decision)
			}
		}
	}
	// Output stays deterministic and sorted by case+engine.
	raw, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i-1] > lines[i] {
			t.Fatalf("ledger not sorted at line %d", i)
		}
	}
}

func TestEvalLedgerOrExportAlone(t *testing.T) {
	clearProviderEnv(t)
	setup := func() (string, string) {
		workspace := t.TempDir()
		newPilotRepo(t, workspace, "repo", "one\n", "one\n")
		manifest := writePilotManifest(t, workspace, `{
			"schemaVersion": 1,
			"cases": [
				{"id": "only", "repo": "repo", "expect": {"verdict": "clean", "findings": []}}
			]
		}`)
		return workspace, manifest
	}

	// Ledger only.
	workspace, manifest := setup()
	ledger := filepath.Join(workspace, "ledger.jsonl")
	export := filepath.Join(workspace, "export.json")
	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json", "--ledger", ledger)
	if code != 0 || errOut != "" {
		t.Fatalf("eval ledger-only: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(export); !os.IsNotExist(err) {
		t.Fatalf("export should not exist when --export is omitted")
	}
	if rows := readPilotLedger(t, ledger); len(rows) != 1 || rows[0].BuildSHA != BuildSHA {
		t.Fatalf("ledger-only build/default wrong: %+v", rows)
	}

	// Export only (fresh workspace so the ledger from the prior step is absent).
	workspace, manifest = setup()
	ledger = filepath.Join(workspace, "ledger.jsonl")
	export = filepath.Join(workspace, "export.json")
	code, out, errOut = runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json", "--export", export)
	if code != 0 || errOut != "" {
		t.Fatalf("eval export-only: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatalf("ledger should not exist when --ledger is omitted")
	}
	exported := readPilotExport(t, export)
	if len(exported.Rows) != 1 || exported.Rows[0].BuildSHA != BuildSHA {
		t.Fatalf("export-only build/default wrong: %+v", exported.Rows)
	}
}

func TestPilotRowRetainsIncompleteState(t *testing.T) {
	workspace := t.TempDir()
	ledger := filepath.Join(workspace, "ledger.jsonl")
	c := evalCase{ID: "partial", Repo: "repo", Expect: evalExpectation{State: "incomplete"}}
	o := evalCaseReport{
		ID:                "partial",
		Status:            "pass",
		State:             "incomplete",
		Matched:           0,
		Missed:            []evalExpectedFinding{},
		Unexpected:        []evalActualFinding{},
		Differences:       []string{},
		IncompleteReasons: []string{"patch not fetched"},
		Coverage:          review.Coverage{FilesSeen: 2, FilesAnalyzed: 1},
	}
	meta := pilotMeta{Engine: "diffotter", BuildSHA: "sha", ManifestDigest: "digest", ManifestAbs: "/m/manifest.json"}
	row := buildPilotRow(c, o, meta)
	if row.Result.State != "incomplete" {
		t.Fatalf("state = %q, want incomplete", row.Result.State)
	}
	if len(row.Result.IncompleteReasons) != 1 || row.Result.IncompleteReasons[0] != "patch not fetched" {
		t.Fatalf("incomplete reasons not recorded: %+v", row.Result.IncompleteReasons)
	}
	if err := writeLedger(ledger, []pilotRow{row}); err != nil {
		t.Fatalf("write ledger: %v", err)
	}
	rows := readPilotLedger(t, ledger)
	if len(rows) != 1 || rows[0].Result.State != "incomplete" {
		t.Fatalf("incomplete row not retained in ledger: %+v", rows)
	}
	export, err := buildExport(meta, []pilotRow{row}, time.Now())
	if err != nil {
		t.Fatalf("build export: %v", err)
	}
	if len(export.Rows) != 1 || export.Rows[0].Result.State != "incomplete" {
		t.Fatalf("incomplete row not retained in export: %+v", export.Rows)
	}
}
