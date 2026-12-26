package cli

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

const (
	pilotSchemaVersion       = 1
	pilotExportSchemaVersion = 1
)

// pilotMeta binds a run to its engine, build, and immutable manifest so ledger
// and export rows are reproducible and comparable across engine changes.
type pilotMeta struct {
	Engine         string
	BuildSHA       string
	ManifestDigest string
	ManifestName   string
	ManifestAbs    string
}

// pilotRow is one ledger row per case and engine run. It records the evidence
// categories from docs/EVALUATION.md: case identity, engine and input, result,
// operations, cost/latency, and decision. Adjudication fields are preserved by
// the ledger upsert so changing either engine does not erase human notes.
type pilotRow struct {
	SchemaVersion  int              `json:"schemaVersion"`
	Kind           string           `json:"kind"`
	CaseID         string           `json:"caseId"`
	Engine         string           `json:"engine"`
	BuildSHA       string           `json:"buildSha"`
	ManifestDigest string           `json:"manifestDigest"`
	Case           pilotCase        `json:"case"`
	EngineInput    pilotEngineInput `json:"engineInput"`
	Result         pilotResult      `json:"result"`
	Ops            pilotOps         `json:"ops"`
	Cost           pilotCost        `json:"cost"`
	Decision       pilotDecision    `json:"decision"`
}

type pilotCase struct {
	Repo             string   `json:"repo"`
	Mode             string   `json:"mode,omitempty"`
	Base             string   `json:"base,omitempty"`
	Head             string   `json:"head,omitempty"`
	PatchDigest      string   `json:"patchDigest,omitempty"`
	Paths            []string `json:"paths,omitempty"`
	ExpectState      string   `json:"expectState,omitempty"`
	ExpectVerdict    string   `json:"expectVerdict,omitempty"`
	ExpectedFindings int      `json:"expectedFindings"`
}

type pilotEngineInput struct {
	PolicyRevision  string `json:"policyRevision,omitempty"`
	PolicySource    string `json:"policySource,omitempty"`
	Scope           string `json:"scope"`
	Permissions     string `json:"permissions"`
	InputDifference string `json:"inputDifference,omitempty"`
}

type pilotResult struct {
	State                 string               `json:"state"`
	Verdict               string               `json:"verdict"`
	CoverageFilesSeen     int                  `json:"coverageFilesSeen"`
	CoverageFilesAnalyzed int                  `json:"coverageFilesAnalyzed"`
	Skipped               []review.SkippedFile `json:"skipped,omitempty"`
	IncompleteReasons     []string             `json:"incompleteReasons,omitempty"`
	Suppressed            int                  `json:"suppressed"`
	EvidenceRefs          []string             `json:"evidenceRefs"`
}

type pilotOps struct {
	Status        string `json:"status"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt"`
	DurationMS    int64  `json:"durationMs"`
	Attempts      int    `json:"attempts"`
	ReplayCommand string `json:"replayCommand"`
	Error         string `json:"error,omitempty"`
}

type pilotCost struct {
	ExecMS        int64    `json:"execMs"`
	TokenIn       int      `json:"tokenIn,omitempty"`
	TokenOut      int      `json:"tokenOut,omitempty"`
	Cost          *float64 `json:"cost,omitempty"`
	Currency      string   `json:"currency,omitempty"`
	Basis         string   `json:"basis"`
	CostKnown     bool     `json:"costKnown"`
	UnknownReason string   `json:"unknownReason,omitempty"`
}

type pilotFinding struct {
	ID        string `json:"id,omitempty"`
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Path      string `json:"path"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine,omitempty"`
	Message   string `json:"message"`
}

type pilotDecision struct {
	Matched             int                   `json:"matched"`
	MatchedFindings     []pilotFinding        `json:"matchedFindings,omitempty"`
	Missed              []evalExpectedFinding `json:"missed"`
	Unexpected          []evalActualFinding   `json:"unexpected"`
	AdjudicatedSeverity string                `json:"adjudicatedSeverity,omitempty"`
	Rationale           string                `json:"rationale,omitempty"`
	Disagreement        string                `json:"disagreement,omitempty"`
}

// pilotExport is the shared, redacted reproduction artifact. It contains only
// approved metadata and source; credentials and secret-shaped values are
// stripped before writing.
type pilotExport struct {
	SchemaVersion  int        `json:"schemaVersion"`
	Kind           string     `json:"kind"`
	Engine         string     `json:"engine"`
	BuildSHA       string     `json:"buildSha"`
	ManifestDigest string     `json:"manifestDigest"`
	ManifestName   string     `json:"manifestName"`
	SourceScope    string     `json:"sourceScope"`
	Permissions    string     `json:"permissions"`
	ReplayCommand  string     `json:"replayCommand"`
	GeneratedAt    string     `json:"generatedAt"`
	Redactions     int        `json:"redactions"`
	Rows           []pilotRow `json:"rows"`
}

var secretKeyPatterns = []string{
	"authorization", "proxyauthorization", "cookie", "token", "secret",
	"password", "passwd", "credential", "apikey", "privatekey", "clientsecret",
}

var secretValuePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:ghp_|gho_|ghu_|ghs_|ghr_|github_pat_)[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bdot_[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[aprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/-]{10,}=*`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.`),
}

func isSecretKey(key string) bool {
	normalized := strings.ToLower(key)
	normalized = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, normalized)
	for _, pattern := range secretKeyPatterns {
		if strings.Contains(normalized, pattern) {
			return true
		}
	}
	return false
}

func looksSecret(value string) bool {
	for _, re := range secretValuePatterns {
		if re.MatchString(value) {
			return true
		}
	}
	return false
}

// redact recursively replaces secret-shaped keys and values with a placeholder,
// returning the number of replacements. It is applied to every export row so a
// credential placed in any exported field cannot leak into a shared artifact.
func redact(v any) (any, int) {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		replacements := 0
		for key, value := range typed {
			if isSecretKey(key) {
				if key == "tokenIn" || key == "tokenOut" {
					if _, isNum := value.(float64); isNum {
						out[key] = value
						continue
					}
				}
				out[key] = "[redacted]"
				if value != nil {
					replacements++
				}
				continue
			}
			outKey := key
			if looksSecret(key) {
				outKey = "[redacted]"
				replacements++
			}
			redacted, n := redact(value)
			out[outKey] = redacted
			replacements += n
		}
		return out, replacements
	case []any:
		out := make([]any, len(typed))
		replacements := 0
		for i, value := range typed {
			redacted, n := redact(value)
			out[i] = redacted
			replacements += n
		}
		return out, replacements
	case string:
		if looksSecret(typed) {
			return "[redacted]", 1
		}
		return v, 0
	default:
		return v, 0
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func buildPilotRow(c evalCase, o evalCaseReport, meta pilotMeta) pilotRow {
	base, head := o.Base, o.Head
	if base == "" {
		base = c.Base
	}
	row := pilotRow{
		SchemaVersion:  pilotSchemaVersion,
		Kind:           "pilot-ledger-row",
		CaseID:         c.ID,
		Engine:         meta.Engine,
		BuildSHA:       meta.BuildSHA,
		ManifestDigest: meta.ManifestDigest,
		Case: pilotCase{
			Repo:             c.Repo,
			Mode:             c.Mode,
			Base:             base,
			Head:             head,
			PatchDigest:      o.PatchDigest,
			Paths:            c.Paths,
			ExpectState:      c.Expect.State,
			ExpectVerdict:    c.Expect.Verdict,
			ExpectedFindings: len(c.Expect.Findings),
		},
		EngineInput: pilotEngineInput{
			PolicyRevision: o.PolicyRevision,
			PolicySource:   o.PolicySource,
			Scope:          "offline",
			Permissions:    "offline: no GitHub permissions",
		},
		Result: pilotResult{
			State:                 o.State,
			Verdict:               o.Verdict,
			CoverageFilesSeen:     o.Coverage.FilesSeen,
			CoverageFilesAnalyzed: o.Coverage.FilesAnalyzed,
			Skipped:               o.Coverage.Skipped,
			IncompleteReasons:     o.IncompleteReasons,
			Suppressed:            o.SuppressedCount,
			EvidenceRefs:          evidenceRefs(o.MatchedActuals),
		},
		Ops: pilotOps{
			Status:        o.Status,
			StartedAt:     formatRFC3339(o.StartedAt),
			FinishedAt:    formatRFC3339(o.FinishedAt),
			DurationMS:    o.FinishedAt.Sub(o.StartedAt).Milliseconds(),
			Attempts:      1,
			ReplayCommand: replayCommand(meta),
			Error:         o.Err,
		},
		Cost: func() pilotCost {
			execMS := o.FinishedAt.Sub(o.StartedAt).Milliseconds()
			if o.Usage != nil && o.Usage.Provider != "" {
				reason := "open-weight/self-hosted provider: zero paid API spend"
				if !o.Usage.UsageKnown && o.Usage.UnknownReason != "" {
					reason = o.Usage.UnknownReason
				}
				return pilotCost{
					ExecMS:        execMS,
					TokenIn:       int(o.Usage.InputTokens),
					TokenOut:      int(o.Usage.OutputTokens),
					Basis:         "provider:" + o.Usage.Provider,
					CostKnown:     false,
					UnknownReason: reason,
				}
			}
			return pilotCost{
				ExecMS:        execMS,
				Basis:         "local deterministic compute",
				CostKnown:     false,
				UnknownReason: "offline eval: no provider or attributable infrastructure charge",
			}
		}(),
		Decision: pilotDecision{
			Matched:         o.Matched,
			MatchedFindings: matchedFindings(o.MatchedActuals),
			Missed:          o.Missed,
			Unexpected:      o.Unexpected,
		},
	}
	return row
}

func formatRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func evidenceRefs(findings []review.Finding) []string {
	refs := make([]string, 0, len(findings))
	seen := make(map[string]struct{}, len(findings))
	for _, f := range findings {
		if len(f.Evidence) == 0 {
			continue
		}
		anchor := f.Evidence[0]
		ref := fmt.Sprintf("%s %s %d-%d", anchor.Path, anchor.Side, anchor.StartLine, anchor.EndLine)
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}
	return refs
}

func matchedFindings(findings []review.Finding) []pilotFinding {
	out := make([]pilotFinding, 0, len(findings))
	for _, f := range findings {
		anchor := review.Evidence{}
		if len(f.Evidence) > 0 {
			anchor = f.Evidence[0]
		}
		out = append(out, pilotFinding{
			ID:        f.ID,
			Severity:  string(f.Severity),
			Category:  f.Category,
			Path:      anchor.Path,
			Side:      string(anchor.Side),
			StartLine: anchor.StartLine,
			EndLine:   anchor.EndLine,
			Message:   f.Message,
		})
	}
	return out
}

func replayCommand(meta pilotMeta) string {
	return fmt.Sprintf("diffotter eval --manifest %s --engine %s --format json", meta.ManifestAbs, meta.Engine)
}

func ledgerKey(row pilotRow) string {
	return row.CaseID + "\x00" + row.Engine
}

// writeLedger rewrites the ledger as deterministic JSONL keyed by case and
// engine. Rows for an existing case+engine keep their human adjudication notes
// so re-running or adding an engine does not erase them.
func writeLedger(path string, rows []pilotRow) error {
	existing := map[string]pilotRow{}
	if data, err := os.ReadFile(path); err == nil {
		scanner := bufio.NewScanner(bytes.NewReader(data))
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var row pilotRow
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				return fmt.Errorf("ledger %s: %w", path, err)
			}
			existing[ledgerKey(row)] = row
		}
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("read ledger %s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read ledger %s: %w", path, err)
	}
	for _, row := range rows {
		key := ledgerKey(row)
		if previous, ok := existing[key]; ok {
			row.Decision.AdjudicatedSeverity = previous.Decision.AdjudicatedSeverity
			row.Decision.Rationale = previous.Decision.Rationale
			row.Decision.Disagreement = previous.Decision.Disagreement
		}
		existing[key] = row
	}
	keys := make([]string, 0, len(existing))
	for key := range existing {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	for _, key := range keys {
		if err := encoder.Encode(existing[key]); err != nil {
			return fmt.Errorf("encode ledger row: %w", err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write ledger %s: %w", path, err)
	}
	return nil
}

func buildExport(meta pilotMeta, rows []pilotRow, generatedAt time.Time) (pilotExport, error) {
	redactedRows := make([]pilotRow, 0, len(rows))
	replacements := 0
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			return pilotExport{}, fmt.Errorf("encode ledger row %s: %w", row.CaseID, err)
		}
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return pilotExport{}, fmt.Errorf("decode ledger row %s: %w", row.CaseID, err)
		}
		redacted, n := redact(generic)
		replacements += n
		redactedRaw, err := json.Marshal(redacted)
		if err != nil {
			return pilotExport{}, fmt.Errorf("re-encode ledger row %s: %w", row.CaseID, err)
		}
		var clean pilotRow
		if err := json.Unmarshal(redactedRaw, &clean); err != nil {
			return pilotExport{}, fmt.Errorf("decode redacted ledger row %s: %w", row.CaseID, err)
		}
		redactedRows = append(redactedRows, clean)
	}
	export := pilotExport{
		SchemaVersion:  pilotExportSchemaVersion,
		Kind:           "pilot-export",
		Engine:         meta.Engine,
		BuildSHA:       meta.BuildSHA,
		ManifestDigest: meta.ManifestDigest,
		ManifestName:   meta.ManifestName,
		SourceScope:    "synthetic or licensed offline cases; approved metadata and source only",
		Permissions:    "offline: no GitHub permissions",
		ReplayCommand:  replayCommand(meta),
		GeneratedAt:    generatedAt.UTC().Format(time.RFC3339),
		Redactions:     replacements,
		Rows:           redactedRows,
	}
	return export, nil
}

func writeExport(path string, export pilotExport) error {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(export); err != nil {
		return fmt.Errorf("encode export: %w", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write export %s: %w", path, err)
	}
	return nil
}

// writePilotArtifacts writes the ledger and/or export requested by the eval
// flags. Empty paths are disabled, not errors.
func writePilotArtifacts(ledgerPath, exportPath string, rows []pilotRow, meta pilotMeta, now time.Time) error {
	if ledgerPath != "" {
		if err := writeLedger(ledgerPath, rows); err != nil {
			return err
		}
	}
	if exportPath != "" {
		export, err := buildExport(meta, rows, now)
		if err != nil {
			return err
		}
		if err := writeExport(exportPath, export); err != nil {
			return err
		}
	}
	return nil
}

func readLedger(path string) ([]pilotRow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ledger %s: %w", path, err)
	}
	rows := make([]pilotRow, 0, 64)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row pilotRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("read ledger %s: %w", path, err)
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read ledger %s: %w", path, err)
	}
	return rows, nil
}

type pairEngineSummary struct {
	Engine              string `json:"engine"`
	Status              string `json:"status"`
	Matched             int    `json:"matched"`
	Missed              int    `json:"missed"`
	Unexpected          int    `json:"unexpected"`
	CostKnown           bool   `json:"costKnown"`
	BuildSHA            string `json:"buildSha"`
	AdjudicatedSeverity string `json:"adjudicatedSeverity,omitempty"`
}

type pairCase struct {
	CaseID  string              `json:"caseId"`
	Paired  bool                `json:"paired"`
	Engines []pairEngineSummary `json:"engines"`
}

type pairReport struct {
	SchemaVersion int        `json:"schemaVersion"`
	Kind          string     `json:"kind"`
	Cases         []pairCase `json:"cases"`
}

// runPilotPair groups ledger rows by case and reports per-engine outcomes,
// marking cases that have more than one engine so paired comparisons are
// explicit. It reads one or more ledger JSONL files.
func runPilotPair(ledgerPaths []string, format string, stdout, stderr io.Writer) int {
	if format != "text" && format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", format)
		return 2
	}
	if len(ledgerPaths) == 0 {
		printf(stderr, "diffotter: pilot pair requires at least one --ledger path\n")
		return 2
	}
	byCase := map[string]map[string]pilotRow{}
	order := make([]string, 0)
	for _, path := range ledgerPaths {
		rows, err := readLedger(path)
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 1
		}
		for _, row := range rows {
			engines, ok := byCase[row.CaseID]
			if !ok {
				engines = map[string]pilotRow{}
				byCase[row.CaseID] = engines
				order = append(order, row.CaseID)
			}
			engines[row.Engine] = row
		}
	}
	sort.Strings(order)
	report := pairReport{SchemaVersion: pilotSchemaVersion, Kind: "pilot-pair", Cases: make([]pairCase, 0, len(order))}
	for _, caseID := range order {
		engines := byCase[caseID]
		names := make([]string, 0, len(engines))
		for engine := range engines {
			names = append(names, engine)
		}
		sort.Strings(names)
		caseEntry := pairCase{CaseID: caseID, Paired: len(names) > 1, Engines: make([]pairEngineSummary, 0, len(names))}
		for _, engine := range names {
			row := engines[engine]
			caseEntry.Engines = append(caseEntry.Engines, pairEngineSummary{
				Engine:              row.Engine,
				Status:              row.Ops.Status,
				Matched:             row.Decision.Matched,
				Missed:              len(row.Decision.Missed),
				Unexpected:          len(row.Decision.Unexpected),
				CostKnown:           row.Cost.CostKnown,
				BuildSHA:            row.BuildSHA,
				AdjudicatedSeverity: row.Decision.AdjudicatedSeverity,
			})
		}
		report.Cases = append(report.Cases, caseEntry)
	}
	if format == "json" {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			printf(stderr, "diffotter: encode pair report: %v\n", err)
			return 1
		}
		if _, err := io.WriteString(stdout, string(raw)+"\n"); err != nil {
			printf(stderr, "diffotter: write pair report: %v\n", err)
			return 1
		}
		return 0
	}
	for _, caseEntry := range report.Cases {
		marker := "single"
		if caseEntry.Paired {
			marker = "paired"
		}
		printf(stdout, "%s %s (%s)\n", strings.ToUpper(caseMarker(caseEntry.Engines)), caseEntry.CaseID, marker)
		for _, engine := range caseEntry.Engines {
			printf(stdout, "  %s: status=%s matched=%d missed=%d unexpected=%d cost_known=%t build=%s adjudicated=%s\n",
				engine.Engine, engine.Status, engine.Matched, engine.Missed, engine.Unexpected,
				engine.CostKnown, engine.BuildSHA, engine.AdjudicatedSeverity,
			)
		}
	}
	return 0
}

// caseMarker returns a coarse status label for a case across its engines.
func caseMarker(engines []pairEngineSummary) string {
	anyError := false
	anyFail := false
	for _, engine := range engines {
		switch engine.Status {
		case "error":
			anyError = true
		case "fail":
			anyFail = true
		}
	}
	if anyError {
		return "ERROR"
	}
	if anyFail {
		return "FAIL"
	}
	return "PASS"
}

func printPilotUsage(w io.Writer) {
	write(w,
		"Usage: diffotter pilot <command> [options]",
		"",
		"Commands:",
		"  pair     Compare one or more eval ledgers grouped by case",
		"  compare  Compare eval ledgers with input identity, finding agreement, evidence-loss, label, and cost/latency checks",
		"  annotate Record an operator-documented input difference for one ledger row",
		"",
		"diffotter eval --ledger <path> writes a JSONL ledger with one row per",
		"case and engine run. diffotter pilot pair [--format text|json] <ledger>",
		"[<ledger> ...] groups rows by case, marks paired cases (more than one",
		"engine), and reports per-engine outcomes. diffotter pilot compare",
		"[--format text|json] <ledger> [<ledger> ...] verifies pinned inputs,",
		"reports matched/missed/unexpected agreement, evidence loss, label",
		"coverage, and cost/latency totals on matched inputs; incomplete and",
		"failed runs are retained and not scored. diffotter pilot annotate",
		"--ledger <path> --case <id> --engine <name> --input-difference <text>",
		"records a documented input difference so a known, non-pinned input can",
		"still be compared. Exit codes: 0 success, 1 a ledger read or encode",
		"failed, 2 invalid input.",
	)
}

// runPilot dispatches review-inbox pilot harness subcommands.
func runPilot(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printPilotUsage(stderr)
		return 2
	}
	switch args[0] {
	case "pair":
		return runPilotPairArgs(args[1:], stdout, stderr)
	case "compare":
		return runPilotCompareArgs(args[1:], stdout, stderr)
	case "annotate":
		return runPilotAnnotate(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printPilotUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown pilot subcommand %q\n", args[0])
		printPilotUsage(stderr)
		return 2
	}
}

func runPilotPairArgs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pilot pair", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		printf(stderr, "diffotter: pilot pair requires at least one ledger path\n")
		return 2
	}
	return runPilotPair(fs.Args(), *format, stdout, stderr)
}
