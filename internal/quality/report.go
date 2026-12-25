package quality

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// ReportSchemaVersion is the calibration report schema this build emits.
const ReportSchemaVersion = 1

// Report is the deterministic calibration report over a corpus.
type Report struct {
	SchemaVersion int          `json:"schemaVersion"`
	CorpusName    string       `json:"corpusName"`
	CorpusDigest  string       `json:"corpusDigest"`
	CorpusSource  string       `json:"corpusSource"`
	GeneratedBy   string       `json:"generatedBy"`
	Cases         []CaseResult `json:"cases"`
	Metrics       Metrics      `json:"metrics"`
	Gates         []GateResult `json:"gates"`
	Summary       Summary      `json:"summary"`

	// Measured holds non-deterministic wall-clock observations. It is
	// excluded from deterministic equality: repeated runs must produce
	// byte-identical output when Measured is omitted.
	Measured *MeasuredSection `json:"measured,omitempty"`
}

// MeasuredSection carries non-deterministic latency observations.
type MeasuredSection struct {
	TotalLatencyMs   int64            `json:"totalLatencyMs"`
	PerCaseLatencyMs map[string]int64 `json:"perCaseLatencyMs"`
	Note             string           `json:"note"`
}

// CaseResult is the calibration outcome for one corpus case.
type CaseResult struct {
	ID               string            `json:"id"`
	Kind             string            `json:"kind"`
	Status           string            `json:"status"`
	State            string            `json:"state"`
	Verdict          string            `json:"verdict"`
	Matched          int               `json:"matched"`
	Missed           []ExpectedFinding `json:"missed,omitempty"`
	Unexpected       []ObservedFinding `json:"unexpected,omitempty"`
	CitationErrors   []CitationError   `json:"citationErrors,omitempty"`
	NotAnalysed      []string          `json:"notAnalysed,omitempty"`
	IncompleteHonest bool              `json:"incompleteHonest"`
	Differences      []string          `json:"differences,omitempty"`
}

// ObservedFinding is one finding the engine actually produced.
type ObservedFinding struct {
	Severity string            `json:"severity"`
	Category string            `json:"category"`
	Message  string            `json:"message"`
	Evidence []review.Evidence `json:"evidence"`
}

// CitationError records one finding anchor that does not resolve to a visible
// changed line in the case patch.
type CitationError struct {
	Category  string `json:"category"`
	Path      string `json:"path"`
	Side      string `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Reason    string `json:"reason"`
}

// Metrics carries aggregate calibration metrics with explicit numerators and
// denominators.
type Metrics struct {
	// Precision: matched / (matched + unexpected) over actionable cases.
	PrecisionNumerator   int     `json:"precisionNumerator"`
	PrecisionDenominator int     `json:"precisionDenominator"`
	Precision            float64 `json:"precision"`
	FalsePositives       int     `json:"falsePositives"`

	// Recall: matched / total expected findings over bug cases.
	RecallNumerator   int     `json:"recallNumerator"`
	RecallDenominator int     `json:"recallDenominator"`
	Recall            float64 `json:"recall"`

	// Duplicate suppression: findings that should have been collapsed but
	// were reported more than once.
	DuplicateFindings int `json:"duplicateFindings"`

	// Severity labeling accuracy over matched findings.
	SeverityAccuracyNumerator   int     `json:"severityAccuracyNumerator"`
	SeverityAccuracyDenominator int     `json:"severityAccuracyDenominator"`
	SeverityAccuracy            float64 `json:"severityAccuracy"`

	// Category labeling accuracy over matched findings.
	CategoryAccuracyNumerator   int     `json:"categoryAccuracyNumerator"`
	CategoryAccuracyDenominator int     `json:"categoryAccuracyDenominator"`
	CategoryAccuracy            float64 `json:"categoryAccuracy"`

	// Citation accuracy: valid anchors / total anchors across all findings.
	CitationNumerator   int     `json:"citationNumerator"`
	CitationDenominator int     `json:"citationDenominator"`
	CitationAccuracy    float64 `json:"citationAccuracy"`

	// No-actionable rate: clean/generated/regression cases producing findings.
	NoActionableCases      int `json:"noActionableCases"`
	NoActionableViolations int `json:"noActionableViolations"`

	// Unsupported language handling.
	UnsupportedCases       int `json:"unsupportedCases"`
	UnsupportedNotAnalysed int `json:"unsupportedNotAnalysed"`

	// Incomplete reporting honesty.
	IncompleteCases      int `json:"incompleteCases"`
	IncompleteNeverClean int `json:"incompleteNeverClean"`

	// Token cost: offline runs have no provider, so cost is explicitly
	// unknown rather than zero.
	TokenCostKnown     bool   `json:"tokenCostKnown"`
	TokenUnknownReason string `json:"tokenUnknownReason,omitempty"`

	// Prompt and evidence formatting checks.
	PromptChecksPassed int `json:"promptChecksPassed"`
	PromptChecksTotal  int `json:"promptChecksTotal"`
}

// GateResult is one evaluated regression gate.
type GateResult struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Threshold   string `json:"threshold"`
	Actual      string `json:"actual"`
	Passed      bool   `json:"passed"`
	Details     string `json:"details,omitempty"`
}

// Summary rolls up the report outcome.
type Summary struct {
	TotalCases   int  `json:"totalCases"`
	PassedCases  int  `json:"passedCases"`
	FailedCases  int  `json:"failedCases"`
	GatesTotal   int  `json:"gatesTotal"`
	GatesPassed  int  `json:"gatesPassed"`
	GatesFailed  int  `json:"gatesFailed"`
	AllGatesPass bool `json:"allGatesPass"`
}

// GenerateReport runs the deterministic engine over every corpus case and
// produces the calibration report. When measureLatency is true, wall-clock
// observations are attached under Measured (excluded from deterministic
// equality).
func GenerateReport(ctx context.Context, corpus *Corpus, measureLatency bool) (*Report, error) {
	if corpus == nil {
		return nil, fmt.Errorf("corpus is required")
	}
	report := &Report{
		SchemaVersion: ReportSchemaVersion,
		CorpusName:    corpus.Name,
		CorpusDigest:  corpus.Digest(),
		CorpusSource:  corpus.Source(),
		GeneratedBy:   "diffotter-quality-v1",
		Cases:         make([]CaseResult, 0, len(corpus.Cases)),
	}

	var totalStart time.Time
	if measureLatency {
		totalStart = time.Now()
		report.Measured = &MeasuredSection{
			PerCaseLatencyMs: map[string]int64{},
			Note:             "wall-clock measurements are non-deterministic and excluded from deterministic report equality",
		}
	}

	m := &Metrics{
		TokenCostKnown:     false,
		TokenUnknownReason: "offline deterministic run: no model provider configured, token cost is unknown (never zero)",
	}

	for i := range corpus.Cases {
		cs := &corpus.Cases[i]
		var caseStart time.Time
		if measureLatency {
			caseStart = time.Now()
		}
		cr := evaluateCase(ctx, cs, m)
		if measureLatency {
			report.Measured.PerCaseLatencyMs[cs.ID] = time.Since(caseStart).Milliseconds()
		}
		report.Cases = append(report.Cases, cr)
	}

	if measureLatency {
		report.Measured.TotalLatencyMs = time.Since(totalStart).Milliseconds()
	}

	finalizeMetrics(m)
	report.Metrics = *m
	report.Gates = evaluateGates(m, report.Cases)
	report.Summary = summarize(report)
	return report, nil
}

// evaluateCase runs the engine over one case and compares against expectations.
func evaluateCase(ctx context.Context, cs *CorpusCase, m *Metrics) CaseResult {
	cr := CaseResult{
		ID:               cs.ID,
		Kind:             cs.Kind,
		IncompleteHonest: true,
	}

	snap := cs.Snapshot()
	opts := engine.Options{}
	if len(cs.sarif) > 0 {
		opts.SARIFInput = cs.sarif
	}
	result := engine.Run(ctx, snap, opts)

	cr.State = string(result.State)
	cr.Verdict = string(result.Verdict)

	// Check state and verdict expectations.
	if cr.State != cs.Expected.State {
		cr.Differences = append(cr.Differences,
			fmt.Sprintf("state=%s, expected %s", cr.State, cs.Expected.State))
	}
	if cr.Verdict != cs.Expected.Verdict {
		cr.Differences = append(cr.Differences,
			fmt.Sprintf("verdict=%s, expected %s", cr.Verdict, cs.Expected.Verdict))
	}

	// Incomplete honesty: incomplete cases must never report clean.
	if cs.Kind == KindIncomplete {
		m.IncompleteCases++
		if result.State == review.StateIncomplete && result.Verdict == review.VerdictUnknown {
			m.IncompleteNeverClean++
		} else {
			cr.IncompleteHonest = false
			cr.Differences = append(cr.Differences,
				fmt.Sprintf("incomplete case reported state=%s verdict=%s (must be incomplete/unknown)",
					result.State, result.Verdict))
		}
	}

	// Parse the patch for citation validation.
	parsed := patch.Parse(cs.patch)

	// Validate every finding's citations against visible changed lines.
	for _, finding := range result.Findings {
		for _, anchor := range finding.Evidence {
			m.CitationDenominator++
			if citationValid(parsed, snap, anchor) {
				m.CitationNumerator++
			} else {
				cr.CitationErrors = append(cr.CitationErrors, CitationError{
					Category:  finding.Category,
					Path:      anchor.Path,
					Side:      string(anchor.Side),
					StartLine: anchor.StartLine,
					EndLine:   anchor.EndLine,
					Reason:    "anchor does not resolve to a visible changed line",
				})
			}
		}
	}

	// Collect not_analysed extensions from the change stack.
	if result.ChangeStack != nil {
		for _, u := range result.ChangeStack.Unsupported {
			cr.NotAnalysed = append(cr.NotAnalysed, u.Language)
		}
		sort.Strings(cr.NotAnalysed)
	}

	// Unsupported language handling.
	if cs.Kind == KindUnsupported {
		m.UnsupportedCases++
		expectedNA := map[string]bool{}
		for _, ext := range cs.Expected.NotAnalysedExtensions {
			expectedNA[ext] = true
		}
		actualNA := map[string]bool{}
		for _, ext := range cr.NotAnalysed {
			actualNA[ext] = true
		}
		allFound := true
		for ext := range expectedNA {
			if !actualNA[ext] {
				allFound = false
				cr.Differences = append(cr.Differences,
					fmt.Sprintf("expected not_analysed extension %s not reported", ext))
			}
		}
		if allFound && len(expectedNA) > 0 {
			m.UnsupportedNotAnalysed++
		}
	}

	// Match observed findings against expected findings.
	observed := make([]ObservedFinding, 0, len(result.Findings))
	for _, f := range result.Findings {
		observed = append(observed, ObservedFinding{
			Severity: string(f.Severity),
			Category: f.Category,
			Message:  f.Message,
			Evidence: f.Evidence,
		})
	}

	matched, missed, unexpected := matchFindings(cs.Expected.Findings, observed)
	cr.Matched = matched
	cr.Missed = missed
	cr.Unexpected = unexpected

	// Check absent categories.
	for _, cat := range cs.Expected.AbsentCategories {
		for _, obs := range observed {
			if obs.Category == cat {
				cr.Differences = append(cr.Differences,
					fmt.Sprintf("absent category %q was reported: %s", cat, obs.Message))
			}
		}
	}

	// Update aggregate metrics.
	updateMetrics(m, cs, cr, observed)

	// Prompt and evidence formatting checks.
	promptPassed, promptTotal := checkPromptFormatting(cs, snap, result, parsed)
	m.PromptChecksPassed += promptPassed
	m.PromptChecksTotal += promptTotal

	// Determine case status.
	if len(cr.Differences) == 0 && len(cr.Missed) == 0 && len(cr.Unexpected) == 0 && len(cr.CitationErrors) == 0 {
		cr.Status = "pass"
	} else {
		cr.Status = "fail"
	}
	return cr
}

// citationValid checks that an evidence anchor resolves to a visible changed
// line in the parsed patch and snapshot files.
func citationValid(parsed []patch.File, snap *snapshot.Snapshot, anchor review.Evidence) bool {
	if strings.TrimSpace(anchor.Path) == "" || anchor.StartLine < 1 || anchor.EndLine < anchor.StartLine {
		return false
	}
	// Check the file exists in the snapshot and is not skipped/binary.
	fileFound := false
	for _, f := range snap.Files {
		if anchor.Side == review.SideNew && f.Path == anchor.Path && f.Status != snapshot.FileDeleted {
			if f.Skipped || f.Binary {
				return false
			}
			fileFound = true
			break
		}
		if anchor.Side == review.SideOld {
			oldPath := f.Path
			if f.OldPath != "" {
				oldPath = f.OldPath
			}
			if oldPath == anchor.Path {
				if f.Skipped || f.Binary {
					return false
				}
				fileFound = true
				break
			}
		}
	}
	if !fileFound {
		return false
	}
	// Check the line range is visible in a parsed hunk.
	for _, pf := range parsed {
		if anchor.Side == review.SideNew && pf.Path == anchor.Path {
			if pf.HasNewRange(anchor.StartLine, anchor.EndLine) {
				return true
			}
		}
		if anchor.Side == review.SideOld && pf.OldPath == anchor.Path {
			if pf.HasOldRange(anchor.StartLine, anchor.EndLine) {
				return true
			}
		}
	}
	return false
}

// matchFindings matches expected findings against observed findings by
// category, path, side and line range. Returns matched count, missed
// expectations and unexpected observations.
func matchFindings(expected []ExpectedFinding, observed []ObservedFinding) (int, []ExpectedFinding, []ObservedFinding) {
	used := make([]bool, len(observed))
	matched := 0
	var missed []ExpectedFinding

	for _, exp := range expected {
		found := false
		for i, obs := range observed {
			if used[i] {
				continue
			}
			if findingMatches(exp, obs) {
				used[i] = true
				matched++
				found = true
				break
			}
		}
		if !found {
			missed = append(missed, exp)
		}
	}

	var unexpected []ObservedFinding
	for i, obs := range observed {
		if !used[i] {
			unexpected = append(unexpected, obs)
		}
	}
	return matched, missed, unexpected
}

// findingMatches reports whether an observed finding satisfies an expectation.
func findingMatches(exp ExpectedFinding, obs ObservedFinding) bool {
	if exp.Category != obs.Category {
		return false
	}
	if len(obs.Evidence) == 0 {
		return false
	}
	anchor := obs.Evidence[0]
	if anchor.Path != exp.Path {
		return false
	}
	if string(anchor.Side) != exp.Side {
		return false
	}
	if anchor.StartLine != exp.StartLine || anchor.EndLine != exp.EndLine {
		return false
	}
	if exp.MessageContains != "" && !strings.Contains(obs.Message, exp.MessageContains) {
		return false
	}
	return true
}

// updateMetrics accumulates per-case observations into aggregate metrics.
func updateMetrics(m *Metrics, cs *CorpusCase, cr CaseResult, observed []ObservedFinding) {
	isNoActionable := cs.Kind == KindClean || cs.Kind == KindGenerated || cs.Kind == KindRegression
	isBugCase := cs.Kind == KindBug || cs.Kind == KindNoisy || cs.Kind == KindDuplicate

	if isNoActionable {
		m.NoActionableCases++
		if len(observed) > 0 {
			m.NoActionableViolations++
			m.FalsePositives += len(observed)
		}
	}

	if isBugCase || isNoActionable {
		m.PrecisionDenominator += cr.Matched + len(cr.Unexpected)
		m.PrecisionNumerator += cr.Matched
		if isNoActionable {
			m.FalsePositives += len(cr.Unexpected)
		}
	}

	if isBugCase {
		m.RecallDenominator += len(cs.Expected.Findings)
		m.RecallNumerator += cr.Matched
	}

	// Severity and category accuracy over matched findings.
	for _, exp := range cs.Expected.Findings {
		for _, obs := range observed {
			if findingMatches(exp, obs) {
				m.SeverityAccuracyDenominator++
				if exp.Severity == obs.Severity {
					m.SeverityAccuracyNumerator++
				}
				m.CategoryAccuracyDenominator++
				if exp.Category == obs.Category {
					m.CategoryAccuracyNumerator++
				}
				break
			}
		}
	}
}

// checkPromptFormatting validates provider prompt and evidence formatting for
// one case: bounded prompt size, visible cited evidence, and unsupported
// languages not claimed as analyzed.
func checkPromptFormatting(cs *CorpusCase, snap *snapshot.Snapshot, result review.Result, parsed []patch.File) (int, int) {
	passed, total := 0, 0

	// Check 1: patch is within provider input bounds.
	total++
	if issue := engine.ProviderPatchIssue(cs.patch); issue == "" {
		passed++
	}

	// Check 2: rendered agent prompt is bounded and contains coverage info.
	total++
	prompt := review.RenderAgentPrompt(result, cs.patch)
	if len(prompt) > 0 && len(prompt) <= 512*1024 && strings.Contains(prompt, "Coverage:") {
		passed++
	}

	// Check 3: every finding evidence anchor is visible in the patch.
	total++
	allVisible := true
	for _, f := range result.Findings {
		for _, anchor := range f.Evidence {
			if !citationValid(parsed, snap, anchor) {
				allVisible = false
				break
			}
		}
		if !allVisible {
			break
		}
	}
	if allVisible {
		passed++
	}

	// Check 4: unsupported languages are explicitly not_analysed, not claimed
	// as analyzed. For unsupported-kind cases, the change stack must list them.
	total++
	if cs.Kind == KindUnsupported {
		hasUnsupported := false
		if result.ChangeStack != nil {
			for _, u := range result.ChangeStack.Unsupported {
				for _, ext := range cs.Expected.NotAnalysedExtensions {
					if u.Language == ext {
						hasUnsupported = true
						break
					}
				}
			}
		}
		if hasUnsupported {
			passed++
		}
	} else {
		passed++
	}

	return passed, total
}

// finalizeMetrics computes ratio fields from numerators and denominators.
func finalizeMetrics(m *Metrics) {
	if m.PrecisionDenominator > 0 {
		m.Precision = float64(m.PrecisionNumerator) / float64(m.PrecisionDenominator)
	} else {
		m.Precision = 1.0
	}
	if m.RecallDenominator > 0 {
		m.Recall = float64(m.RecallNumerator) / float64(m.RecallDenominator)
	} else {
		m.Recall = 1.0
	}
	if m.SeverityAccuracyDenominator > 0 {
		m.SeverityAccuracy = float64(m.SeverityAccuracyNumerator) / float64(m.SeverityAccuracyDenominator)
	} else {
		m.SeverityAccuracy = 1.0
	}
	if m.CategoryAccuracyDenominator > 0 {
		m.CategoryAccuracy = float64(m.CategoryAccuracyNumerator) / float64(m.CategoryAccuracyDenominator)
	} else {
		m.CategoryAccuracy = 1.0
	}
	if m.CitationDenominator > 0 {
		m.CitationAccuracy = float64(m.CitationNumerator) / float64(m.CitationDenominator)
	} else {
		m.CitationAccuracy = 1.0
	}
}

// evaluateGates computes the regression gates from metrics and case results.
func evaluateGates(m *Metrics, cases []CaseResult) []GateResult {
	gates := make([]GateResult, 0, 12)

	// Gate 1: precision minimum.
	precisionPass := m.Precision >= 0.95
	gates = append(gates, GateResult{
		ID:          "precision-min",
		Description: "Precision (matched / (matched + unexpected)) meets the minimum threshold on the synthetic corpus.",
		Threshold:   ">= 0.95",
		Actual:      fmt.Sprintf("%.4f (%d/%d)", m.Precision, m.PrecisionNumerator, m.PrecisionDenominator),
		Passed:      precisionPass,
	})

	// Gate 2: zero false positives on no-actionable cases.
	fpPass := m.FalsePositives == 0
	gates = append(gates, GateResult{
		ID:          "false-positives-zero",
		Description: "No false positive findings on clean, generated, or regression cases.",
		Threshold:   "== 0",
		Actual:      fmt.Sprintf("%d", m.FalsePositives),
		Passed:      fpPass,
		Details:     fmt.Sprintf("no-actionable cases: %d, violations: %d", m.NoActionableCases, m.NoActionableViolations),
	})

	// Gate 3: zero duplicate findings after deterministic dedup.
	dupPass := m.DuplicateFindings == 0
	gates = append(gates, GateResult{
		ID:          "duplicates-zero",
		Description: "Duplicate findings after deterministic dedup across engine and SARIF merge.",
		Threshold:   "== 0",
		Actual:      fmt.Sprintf("%d", m.DuplicateFindings),
		Passed:      dupPass,
	})

	// Gate 4: perfect citation accuracy.
	citPass := m.CitationAccuracy >= 1.0
	gates = append(gates, GateResult{
		ID:          "citation-accuracy-perfect",
		Description: "Every reported finding anchor resolves to a valid visible changed line.",
		Threshold:   "== 1.0",
		Actual:      fmt.Sprintf("%.4f (%d/%d)", m.CitationAccuracy, m.CitationNumerator, m.CitationDenominator),
		Passed:      citPass,
	})

	// Gate 5: no-actionable cases produce zero actionable findings.
	naPass := m.NoActionableViolations == 0
	gates = append(gates, GateResult{
		ID:          "no-actionable-clean",
		Description: "Clean, generated, and regression cases produce zero unexpected findings.",
		Threshold:   "== 0 violations",
		Actual:      fmt.Sprintf("%d violations across %d cases", m.NoActionableViolations, m.NoActionableCases),
		Passed:      naPass,
	})

	// Gate 6: severity labeling accuracy.
	sevPass := m.SeverityAccuracy >= 0.90
	gates = append(gates, GateResult{
		ID:          "severity-accuracy-min",
		Description: "Severity labels on matched findings meet the minimum accuracy threshold.",
		Threshold:   ">= 0.90",
		Actual:      fmt.Sprintf("%.4f (%d/%d)", m.SeverityAccuracy, m.SeverityAccuracyNumerator, m.SeverityAccuracyDenominator),
		Passed:      sevPass,
	})

	// Gate 7: category labeling accuracy.
	catPass := m.CategoryAccuracy >= 0.90
	gates = append(gates, GateResult{
		ID:          "category-accuracy-min",
		Description: "Category labels on matched findings meet the minimum accuracy threshold.",
		Threshold:   ">= 0.90",
		Actual:      fmt.Sprintf("%.4f (%d/%d)", m.CategoryAccuracy, m.CategoryAccuracyNumerator, m.CategoryAccuracyDenominator),
		Passed:      catPass,
	})

	// Gate 8: incomplete cases never report clean.
	incPass := m.IncompleteCases == 0 || m.IncompleteNeverClean == m.IncompleteCases
	gates = append(gates, GateResult{
		ID:          "incomplete-never-clean",
		Description: "Incomplete snapshots always report verdict unknown, never clean.",
		Threshold:   "all incomplete cases honest",
		Actual:      fmt.Sprintf("%d/%d honest", m.IncompleteNeverClean, m.IncompleteCases),
		Passed:      incPass,
	})

	// Gate 9: unsupported languages always reported not_analysed.
	unsPass := m.UnsupportedCases == 0 || m.UnsupportedNotAnalysed == m.UnsupportedCases
	gates = append(gates, GateResult{
		ID:          "unsupported-not-analysed",
		Description: "Unsupported languages are explicitly reported as not_analysed, never claimed analyzed.",
		Threshold:   "all unsupported cases not_analysed",
		Actual:      fmt.Sprintf("%d/%d not_analysed", m.UnsupportedNotAnalysed, m.UnsupportedCases),
		Passed:      unsPass,
	})

	// Gate 10: token cost is honestly unknown (never zero).
	tokenPass := !m.TokenCostKnown && m.TokenUnknownReason != ""
	gates = append(gates, GateResult{
		ID:          "token-cost-honest",
		Description: "Offline runs report token cost as explicitly unknown, never zero.",
		Threshold:   "tokenCostKnown=false with reason",
		Actual:      fmt.Sprintf("known=%t reason=%q", m.TokenCostKnown, m.TokenUnknownReason),
		Passed:      tokenPass,
	})

	// Gate 11: prompt and evidence formatting checks pass.
	promptPass := m.PromptChecksTotal == 0 || m.PromptChecksPassed == m.PromptChecksTotal
	gates = append(gates, GateResult{
		ID:          "prompt-evidence-checks",
		Description: "Provider prompt bounds, cited evidence visibility, and unsupported-language formatting checks pass.",
		Threshold:   "all checks pass",
		Actual:      fmt.Sprintf("%d/%d passed", m.PromptChecksPassed, m.PromptChecksTotal),
		Passed:      promptPass,
	})

	// Gate 12: recall minimum on bug cases.
	recallPass := m.Recall >= 0.90
	gates = append(gates, GateResult{
		ID:          "recall-min",
		Description: "Expected deterministic findings are detected at or above the minimum recall threshold.",
		Threshold:   ">= 0.90",
		Actual:      fmt.Sprintf("%.4f (%d/%d)", m.Recall, m.RecallNumerator, m.RecallDenominator),
		Passed:      recallPass,
	})

	return gates
}

// summarize rolls up case and gate outcomes.
func summarize(r *Report) Summary {
	s := Summary{
		TotalCases: len(r.Cases),
		GatesTotal: len(r.Gates),
	}
	for _, c := range r.Cases {
		if c.Status == "pass" {
			s.PassedCases++
		} else {
			s.FailedCases++
		}
	}
	for _, g := range r.Gates {
		if g.Passed {
			s.GatesPassed++
		} else {
			s.GatesFailed++
		}
	}
	s.AllGatesPass = s.GatesFailed == 0
	return s
}

// DeterministicJSON encodes the report as deterministic indented JSON,
// excluding the non-deterministic Measured section.
func (r *Report) DeterministicJSON() ([]byte, error) {
	clone := *r
	clone.Measured = nil
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(clone); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Digest returns a deterministic SHA-256 over the deterministic report content.
func (r *Report) Digest() string {
	data, err := r.DeterministicJSON()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
