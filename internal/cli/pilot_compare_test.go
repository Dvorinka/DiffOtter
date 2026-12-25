package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func writePilotRowsDirect(t *testing.T, path string, rows []pilotRow) {
	t.Helper()
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	for _, row := range rows {
		if err := encoder.Encode(row); err != nil {
			t.Fatalf("encode row: %v", err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write ledger %s: %v", path, err)
	}
}

func mutatePilotRow(t *testing.T, path, caseID, engine string, mutate func(*pilotRow)) {
	t.Helper()
	rows := readPilotLedger(t, path)
	found := false
	for i := range rows {
		if rows[i].CaseID == caseID && rows[i].Engine == engine {
			mutate(&rows[i])
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("row %s/%s not found in %s", caseID, engine, path)
	}
	writePilotRowsDirect(t, path, rows)
}

func findLedgerRow(t *testing.T, path, caseID, engine string) pilotRow {
	t.Helper()
	rows := readPilotLedger(t, path)
	for _, row := range rows {
		if row.CaseID == caseID && row.Engine == engine {
			return row
		}
	}
	t.Fatalf("row %s/%s not found in %s", caseID, engine, path)
	return pilotRow{}
}

func compareLedgers(t *testing.T, workspace string, ledgers ...string) compareReport {
	t.Helper()
	args := append([]string{"pilot", "compare", "--format", "json"}, ledgers...)
	code, out, errOut := runCLI(t, workspace, args...)
	if code != 0 {
		t.Fatalf("pilot compare: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report compareReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse compare report: %v\n%s", err, out)
	}
	return report
}

func caseByID(t *testing.T, report compareReport, caseID string) compareCase {
	t.Helper()
	for _, caseEntry := range report.Cases {
		if caseEntry.CaseID == caseID {
			return caseEntry
		}
	}
	t.Fatalf("case %q not in report", caseID)
	return compareCase{}
}

func setupPilotCompareFixtures(t *testing.T) (workspace, diffLedger, baselineLedger string) {
	t.Helper()
	clearProviderEnv(t)
	workspace = t.TempDir()
	newPilotRepo(t, workspace, "trivial", "one\n", "one\n")
	newPilotRepo(t, workspace, "conflict", "one\n", "one\n<<<<<<< HEAD\n")
	manifest := writePilotManifest(t, workspace, `{
		"schemaVersion": 1,
		"cases": [
			{"id": "both", "repo": "conflict", "expect": {"verdict": "needs_attention", "findings": [
				{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}
			]}},
			{"id": "variant", "repo": "conflict", "expect": {"verdict": "needs_attention", "findings": [
				{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}
			]}},
			{"id": "one", "repo": "conflict", "expect": {"verdict": "needs_attention", "findings": [
				{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}
			]}},
			{"id": "missed", "repo": "trivial", "expect": {"verdict": "needs_attention", "findings": [
				{"severity": "warning", "category": "nonexistent", "path": "a.txt", "side": "new", "startLine": 1}
			]}},
			{"id": "unexpected", "repo": "conflict", "expect": {"verdict": "clean", "findings": []}}
		]
	}`)
	diffLedger = filepath.Join(workspace, "diffotter.jsonl")
	baselineLedger = filepath.Join(workspace, "baseline.jsonl")
	for _, engine := range []string{"diffotter", "baseline"} {
		ledger := diffLedger
		if engine == "baseline" {
			ledger = baselineLedger
		}
		code, _, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json", "--engine", engine, "--build", engine, "--ledger", ledger)
		// Missed/unexpected cases intentionally fail evaluation, but the ledger
		// must still retain the rows. A non-zero exit is expected here.
		_ = code
		_ = errOut
		if _, err := os.Stat(ledger); err != nil {
			t.Fatalf("eval %s did not write ledger: %v", engine, err)
		}
	}
	return workspace, diffLedger, baselineLedger
}

func TestPilotCompareBuckets(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	diffOne := findLedgerRow(t, diffLedger, "one", "diffotter")
	expect := evalExpectedFinding{
		Severity:  diffOne.Decision.MatchedFindings[0].Severity,
		Category:  diffOne.Decision.MatchedFindings[0].Category,
		Path:      diffOne.Decision.MatchedFindings[0].Path,
		Side:      diffOne.Decision.MatchedFindings[0].Side,
		StartLine: diffOne.Decision.MatchedFindings[0].StartLine,
		EndLine:   diffOne.Decision.MatchedFindings[0].EndLine,
		Message:   diffOne.Decision.MatchedFindings[0].Message,
	}

	mutatePilotRow(t, baselineLedger, "variant", "baseline", func(row *pilotRow) {
		if len(row.Decision.MatchedFindings) == 0 {
			t.Fatalf("baseline variant has no matched finding")
		}
		row.Decision.MatchedFindings[0].Message = "variant wording"
	})

	mutatePilotRow(t, baselineLedger, "one", "baseline", func(row *pilotRow) {
		row.Decision.MatchedFindings = []pilotFinding{}
		row.Decision.Matched = 0
		row.Decision.Missed = []evalExpectedFinding{expect}
	})

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)

	if report.Summary.Cases != 5 {
		t.Fatalf("cases = %d, want 5", report.Summary.Cases)
	}
	if report.Summary.ComparableCases != 5 {
		t.Fatalf("comparableCases = %d, want 5", report.Summary.ComparableCases)
	}
	if report.Summary.NotComparableCases != 0 {
		t.Fatalf("notComparableCases = %d, want 0", report.Summary.NotComparableCases)
	}

	buckets := func(caseID string) compareCase {
		return caseByID(t, report, caseID)
	}

	if both := buckets("both"); !both.Comparable || both.Findings.MatchedAllExact != 1 || both.Findings.Groups != 1 {
		t.Fatalf("both buckets = %+v", both.Findings)
	}
	if variant := buckets("variant"); variant.Findings.MatchedAllAnchorVariant != 1 || variant.Findings.Groups != 1 {
		t.Fatalf("variant buckets = %+v", variant.Findings)
	}
	if one := buckets("one"); one.Findings.MatchedSome != 1 || one.Findings.Groups != 1 {
		t.Fatalf("one buckets = %+v", one.Findings)
	}
	if missed := buckets("missed"); missed.Findings.MissedAll != 1 || missed.Findings.Groups != 1 {
		t.Fatalf("missed buckets = %+v", missed.Findings)
	}
	if unexpected := buckets("unexpected"); unexpected.Findings.UnexpectedAll != 1 || unexpected.Findings.Groups != 1 {
		t.Fatalf("unexpected buckets = %+v", unexpected.Findings)
	}

	summary := report.Summary
	if summary.MatchedAllExact != 1 || summary.MatchedAllAnchorVariant != 1 ||
		summary.MatchedSome != 1 || summary.MissedAll != 1 || summary.UnexpectedAll != 1 {
		t.Fatalf("summary buckets = %+v", summary)
	}
	if len(report.Cases) == 0 || report.Summary.Cases != 5 {
		t.Fatalf("cases = %d", report.Summary.Cases)
	}
}

func TestPilotCompareInputMismatchNotComparable(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	mutatePilotRow(t, baselineLedger, "both", "baseline", func(row *pilotRow) {
		row.Case.PatchDigest = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	})

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	both := caseByID(t, report, "both")
	if both.Comparable {
		t.Fatalf("mismatched input case should not be comparable")
	}
	if both.Input.Status != "mismatch" || both.Input.Documented {
		t.Fatalf("input = %+v", both.Input)
	}
	found := false
	for _, reason := range both.Reasons {
		if strings.Contains(reason, "patchDigest") {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons missing patchDigest: %v", both.Reasons)
	}
	if report.Summary.NotComparableCases != 1 || report.Summary.ComparableCases != 4 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestPilotCompareDocumentedDifferenceViaAnnotate(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	// Make inputs genuinely mismatch, then document the difference.
	mutatePilotRow(t, diffLedger, "both", "diffotter", func(row *pilotRow) {
		row.Case.PatchDigest = "1111111111111111111111111111111111111111111111111111111111111111"
		row.Decision.AdjudicatedSeverity = "error"
		row.Decision.Rationale = "confirmed"
	})
	code, _, errOut := runCLI(t, t.TempDir(), "pilot", "annotate",
		"--ledger", diffLedger, "--case", "both", "--engine", "diffotter",
		"--input-difference", "documented base variant")
	if code != 0 {
		t.Fatalf("annotate: code=%d stderr=%q", code, errOut)
	}
	row := findLedgerRow(t, diffLedger, "both", "diffotter")
	if row.EngineInput.InputDifference != "documented base variant" {
		t.Fatalf("input difference not persisted: %q", row.EngineInput.InputDifference)
	}
	if row.Decision.Rationale != "confirmed" {
		t.Fatalf("adjudication note lost during annotate: %q", row.Decision.Rationale)
	}

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	both := caseByID(t, report, "both")
	if !both.Comparable {
		t.Fatalf("documented input difference case should be comparable")
	}
	if both.Input.Status != "documented_difference" {
		t.Fatalf("input = %+v", both.Input)
	}
}

func TestPilotCompareEvidenceLossAndIncomplete(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	// Completed provider run skipping a file is an evidence-loss signal.
	mutatePilotRow(t, baselineLedger, "both", "baseline", func(row *pilotRow) {
		row.Result.CoverageFilesSeen = 2
		row.Result.CoverageFilesAnalyzed = 1
		row.Result.Skipped = []review.SkippedFile{{Path: "a.txt", Reason: "provider_skipped"}}
		row.Cost.Basis = "provider"
		row.Cost.CostKnown = true
		cost := 0.01
		row.Cost.Cost = &cost
		row.Cost.Currency = "USD"
	})

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	both := caseByID(t, report, "both")
	if both.Comparable {
		t.Fatalf("evidence-loss case should not be comparable")
	}
	if len(both.EvidenceLoss) == 0 {
		t.Fatalf("expected evidence-loss issues, got none")
	}
	if report.Summary.EvidenceLossIssues == 0 {
		t.Fatalf("summary evidence-loss issues = 0")
	}

	// An incomplete run is retained and not scored.
	mutatePilotRow(t, diffLedger, "both", "diffotter", func(row *pilotRow) {
		row.Result.State = "incomplete"
		row.Result.Verdict = "needs_attention"
		row.Result.IncompleteReasons = []string{"provider_evidence_loss"}
		row.Ops.Status = "pass"
		row.Cost.Basis = "provider"
		row.Cost.CostKnown = false
		row.Cost.UnknownReason = "provider did not report"
		row.Cost.ExecMS = 500
	})

	report = compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	both = caseByID(t, report, "both")
	t.Logf("both.Partial=%v both.Comparable=%v", both.Partial, both.Comparable)
	if both.Comparable {
		t.Fatalf("partial case should not be comparable: %+v", both)
	}
	var diffotter compareEngine
	for _, engine := range both.Engines {
		if engine.Engine == "diffotter" {
			diffotter = engine
		}
	}
	if diffotter.Scorable || diffotter.ScoreReason != "result state incomplete" {
		t.Fatalf("diffotter not scorable with reason: %+v", diffotter)
	}
	if report.Summary.PartialCases != 1 || report.Summary.NotComparableCases != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestPilotCompareCostSameBasis(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	setCost := func(ledger, caseID, engine string, known bool, cost *float64, currency string) {
		mutatePilotRow(t, ledger, caseID, engine, func(row *pilotRow) {
			row.Cost.Basis = "provider"
			row.Cost.CostKnown = known
			row.Cost.Cost = cost
			row.Cost.Currency = currency
			row.Cost.TokenIn = 10
			row.Cost.TokenOut = 20
		})
	}

	for _, caseID := range []string{"both", "variant", "one", "missed", "unexpected"} {
		c := 0.01
		setCost(diffLedger, caseID, "diffotter", true, &c, "USD")
		setCost(baselineLedger, caseID, "baseline", true, &c, "USD")
	}

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	cost := report.Cost
	if !cost.Comparable {
		t.Fatalf("cost should be comparable: %q", cost.Reason)
	}
	if cost.Basis != "provider" {
		t.Fatalf("cost basis = %q", cost.Basis)
	}
	if cost.ExcludedCases != 0 {
		t.Fatalf("cost excluded cases = %d", cost.ExcludedCases)
	}
	for _, engine := range cost.Engines {
		if engine.CasesIncluded != 5 || engine.CostKnown != 5 || engine.CostUnknown != 0 {
			t.Fatalf("engine %s aggregate = %+v", engine.Engine, engine)
		}
		if engine.CostSum == nil || *engine.CostSum != 0.05 || engine.CostAverage == nil || *engine.CostAverage != 0.01 {
			t.Fatalf("engine %s cost totals = sum=%v avg=%v", engine.Engine, engine.CostSum, engine.CostAverage)
		}
	}

	// One unknown cost excludes the aggregate but keeps the engine row.
	setCost(baselineLedger, "both", "baseline", false, nil, "")
	report = compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	cost = report.Cost
	if cost.Comparable {
		t.Fatalf("unknown cost should make cost incomparable")
	}
	if !strings.Contains(cost.Reason, "unknown cost") {
		t.Fatalf("reason should mention unknown cost: %q", cost.Reason)
	}
	for _, engine := range cost.Engines {
		if engine.Engine == "baseline" {
			if engine.CostKnown != 4 || engine.CostUnknown != 1 || engine.CasesIncluded != 5 {
				t.Fatalf("baseline aggregate = %+v", engine)
			}
			if engine.CostSum == nil || *engine.CostSum != 0.04 {
				t.Fatalf("baseline cost sum should exclude unknown: %v", engine.CostSum)
			}
		}
	}

	// Mixed bases across engines is not comparable.
	for _, caseID := range []string{"both", "variant", "one", "missed", "unexpected"} {
		mutatePilotRow(t, baselineLedger, caseID, "baseline", func(row *pilotRow) {
			row.Cost.Basis = "deterministic-local"
		})
	}
	report = compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	cost = report.Cost
	if cost.Comparable {
		t.Fatalf("mixed cost basis should be incomparable")
	}
	if !strings.Contains(cost.Reason, "different cost bases") {
		t.Fatalf("reason should mention different bases: %q", cost.Reason)
	}
}

func TestPilotCompareLabels(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	mutatePilotRow(t, diffLedger, "both", "diffotter", func(row *pilotRow) {
		row.Decision.AdjudicatedSeverity = "error"
		row.Decision.Rationale = "confirmed"
	})
	mutatePilotRow(t, baselineLedger, "both", "baseline", func(row *pilotRow) {
		row.Decision.AdjudicatedSeverity = "warning"
		row.Decision.Disagreement = "severity differs"
	})

	report := compareLedgers(t, t.TempDir(), diffLedger, baselineLedger)
	both := caseByID(t, report, "both")
	if !both.Labels.Disagreement {
		t.Fatalf("expected disagreement label")
	}
	if len(both.Labels.MissingRationale) != 1 || both.Labels.MissingRationale[0] != "both/baseline" {
		t.Fatalf("missing rationale = %v", both.Labels.MissingRationale)
	}
	summary := report.Summary
	if summary.CasesWithDisagreement != 1 || summary.MissingRationale != 1 || summary.CasesWithAdjudication != 1 {
		t.Fatalf("summary labels = %+v", summary)
	}
}

func TestPilotCompareCLIErrors(t *testing.T) {
	_, diffLedger, baselineLedger := setupPilotCompareFixtures(t)

	code, _, errOut := runCLI(t, t.TempDir(), "pilot", "compare", "--format", "json")
	if code != 2 || !strings.Contains(errOut, "requires at least one ledger path") {
		t.Fatalf("no ledger: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, t.TempDir(), "pilot", "compare", "--format", "xml", diffLedger, baselineLedger)
	if code != 2 || !strings.Contains(errOut, "unsupported format") {
		t.Fatalf("bad format: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, t.TempDir(), "pilot", "compare", filepath.Join(t.TempDir(), "nope.jsonl"))
	if code != 1 || !strings.Contains(errOut, "read ledger") {
		t.Fatalf("missing ledger: code=%d stderr=%q", code, errOut)
	}

	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(bad, []byte("{not json}\n"), 0o644); err != nil {
		t.Fatalf("write bad ledger: %v", err)
	}
	code, _, errOut = runCLI(t, t.TempDir(), "pilot", "compare", bad)
	if code != 1 || !strings.Contains(errOut, "read ledger") {
		t.Fatalf("malformed ledger: code=%d stderr=%q", code, errOut)
	}

	// Annotate with no matching row.
	code, _, errOut = runCLI(t, t.TempDir(), "pilot", "annotate", "--ledger", diffLedger,
		"--case", "missing", "--engine", "diffotter", "--input-difference", "x")
	if code != 1 || !strings.Contains(errOut, "no ledger row") {
		t.Fatalf("annotate missing row: code=%d stderr=%q", code, errOut)
	}
	// Annotate missing flags.
	code, _, _ = runCLI(t, t.TempDir(), "pilot", "annotate", "--ledger", diffLedger)
	if code != 2 {
		t.Fatalf("annotate flags: code=%d", code)
	}
}
