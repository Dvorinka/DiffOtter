// Package pilot implements DiffOtter's reproducible ledger parsing and
// multi-engine comparison engine, shared by both `diffotter pilot` CLI commands
// and `POST /v1/pilot/compare`.
package pilot

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

const (
	LedgerSchemaVersion  = 1
	CompareSchemaVersion = 1

	BucketMatchedAllExact   = "matched_all_exact"
	BucketMatchedAllVariant = "matched_all_anchor_variant"
	BucketMatchedSome       = "matched_some"
	BucketMissedAll         = "missed_all"
	BucketUnexpectedAll     = "unexpected_all"
	BucketMixed             = "mixed"

	StatusMatchedExact           = "matched_exact"
	StatusMatchedVariant         = "matched_variant"
	StatusMissed                 = "missed"
	StatusMissedOtherMessage     = "missed_other_message"
	StatusUnexpected             = "unexpected"
	StatusUnexpectedOtherMessage = "unexpected_other_message"
	StatusNotScored              = "not_scored"
	StatusAbsent                 = "absent"
)

// ExpectedFinding describes one expected finding recorded in a ledger row.
type ExpectedFinding struct {
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Path      string `json:"path"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine,omitempty"`
	Message   string `json:"message,omitempty"`
}

// ActualFinding describes one unexpected finding recorded in a ledger row.
type ActualFinding struct {
	Severity string            `json:"severity"`
	Category string            `json:"category"`
	Message  string            `json:"message"`
	Evidence []review.Evidence `json:"evidence"`
}

// Row is one versioned pilot ledger row per (caseId, engine).
type Row struct {
	SchemaVersion  int         `json:"schemaVersion"`
	Kind           string      `json:"kind"`
	CaseID         string      `json:"caseId"`
	Engine         string      `json:"engine"`
	BuildSHA       string      `json:"buildSha"`
	ManifestDigest string      `json:"manifestDigest"`
	Case           Case        `json:"case"`
	EngineInput    EngineInput `json:"engineInput"`
	Result         Result      `json:"result"`
	Ops            Ops         `json:"ops"`
	Cost           Cost        `json:"cost"`
	Decision       Decision    `json:"decision"`
}

type Case struct {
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

type EngineInput struct {
	PolicyRevision  string `json:"policyRevision,omitempty"`
	PolicySource    string `json:"policySource,omitempty"`
	Scope           string `json:"scope"`
	Permissions     string `json:"permissions"`
	InputDifference string `json:"inputDifference,omitempty"`
}

type Result struct {
	State                 string               `json:"state"`
	Verdict               string               `json:"verdict"`
	CoverageFilesSeen     int                  `json:"coverageFilesSeen"`
	CoverageFilesAnalyzed int                  `json:"coverageFilesAnalyzed"`
	Skipped               []review.SkippedFile `json:"skipped,omitempty"`
	IncompleteReasons     []string             `json:"incompleteReasons,omitempty"`
	Suppressed            int                  `json:"suppressed"`
	EvidenceRefs          []string             `json:"evidenceRefs"`
}

type Ops struct {
	Status        string `json:"status"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt"`
	DurationMS    int64  `json:"durationMs"`
	Attempts      int    `json:"attempts"`
	ReplayCommand string `json:"replayCommand"`
	Error         string `json:"error,omitempty"`
}

type Cost struct {
	ExecMS        int64    `json:"execMs"`
	TokenIn       int      `json:"tokenIn,omitempty"`
	TokenOut      int      `json:"tokenOut,omitempty"`
	Cost          *float64 `json:"cost,omitempty"`
	Currency      string   `json:"currency,omitempty"`
	Basis         string   `json:"basis"`
	CostKnown     bool     `json:"costKnown"`
	UnknownReason string   `json:"unknownReason,omitempty"`
}

type Finding struct {
	ID        string `json:"id,omitempty"`
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Path      string `json:"path"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine,omitempty"`
	Message   string `json:"message"`
}

type Decision struct {
	Matched             int               `json:"matched"`
	MatchedFindings     []Finding         `json:"matchedFindings,omitempty"`
	Missed              []ExpectedFinding `json:"missed"`
	Unexpected          []ActualFinding   `json:"unexpected"`
	AdjudicatedSeverity string            `json:"adjudicatedSeverity,omitempty"`
	Rationale           string            `json:"rationale,omitempty"`
	Disagreement        string            `json:"disagreement,omitempty"`
}

// CompareInputStatus records whether ledger rows for a case share pinned input identity.
type CompareInputStatus struct {
	Status      string   `json:"status"`
	Documented  bool     `json:"documented"`
	Differences []string `json:"differences,omitempty"`
}

// CompareEngine summarizes one deduplicated engine row inside a case.
type CompareEngine struct {
	Engine              string   `json:"engine"`
	BuildSHA            string   `json:"buildSha,omitempty"`
	ResultState         string   `json:"resultState"`
	OpsStatus           string   `json:"opsStatus"`
	Scorable            bool     `json:"scorable"`
	ScoreReason         string   `json:"scoreReason,omitempty"`
	Matched             int      `json:"matched"`
	Missed              int      `json:"missed"`
	Unexpected          int      `json:"unexpected"`
	Cost                *float64 `json:"cost,omitempty"`
	CostKnown           bool     `json:"costKnown"`
	Currency            string   `json:"currency,omitempty"`
	Basis               string   `json:"basis"`
	ExecMS              int64    `json:"execMs"`
	TokenIn             int64    `json:"tokenIn,omitempty"`
	TokenOut            int64    `json:"tokenOut,omitempty"`
	PolicyRevision      string   `json:"policyRevision,omitempty"`
	PolicySource        string   `json:"policySource,omitempty"`
	AdjudicatedSeverity string   `json:"adjudicatedSeverity,omitempty"`
	HasLabels           bool     `json:"hasLabels"`
}

type CompareLabels struct {
	EnginesWithLabels int      `json:"enginesWithLabels"`
	Disagreement      bool     `json:"disagreement"`
	MissingRationale  []string `json:"missingRationale,omitempty"`
}

type CompareEvidenceIssue struct {
	Engine string `json:"engine"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type CompareFindingEntry struct {
	Bucket    string            `json:"bucket"`
	Severity  string            `json:"severity"`
	Category  string            `json:"category"`
	Path      string            `json:"path"`
	Side      string            `json:"side"`
	StartLine int               `json:"startLine"`
	EndLine   int               `json:"endLine"`
	Message   string            `json:"message"`
	Messages  []string          `json:"messages,omitempty"`
	Engines   map[string]string `json:"engines"`
}

type CompareFindings struct {
	Groups                  int                   `json:"groups"`
	MatchedAllExact         int                   `json:"matchedAllExact"`
	MatchedAllAnchorVariant int                   `json:"matchedAllAnchorVariant"`
	MatchedSome             int                   `json:"matchedSome"`
	MissedAll               int                   `json:"missedAll"`
	UnexpectedAll           int                   `json:"unexpectedAll"`
	Mixed                   int                   `json:"mixed"`
	Entries                 []CompareFindingEntry `json:"entries,omitempty"`
}

type CompareCase struct {
	CaseID       string                 `json:"caseId"`
	Input        CompareInputStatus     `json:"input"`
	Comparable   bool                   `json:"comparable"`
	Partial      bool                   `json:"partial"`
	Reasons      []string               `json:"reasons,omitempty"`
	Engines      []CompareEngine        `json:"engines"`
	Findings     CompareFindings        `json:"findings"`
	EvidenceLoss []CompareEvidenceIssue `json:"evidenceLoss,omitempty"`
	Labels       CompareLabels          `json:"labels"`
}

type CompareCostAggregate struct {
	Engine        string   `json:"engine"`
	CasesIncluded int      `json:"casesIncluded"`
	CostKnown     int      `json:"costKnown"`
	CostUnknown   int      `json:"costUnknown"`
	CostSum       *float64 `json:"costSum,omitempty"`
	CostAverage   *float64 `json:"costAverage,omitempty"`
	Currency      string   `json:"currency,omitempty"`
	Basis         string   `json:"basis"`
	ExecMSSum     int64    `json:"execMsSum"`
	ExecMSAverage int64    `json:"execMsAverage"`
	TokenInSum    int64    `json:"tokenInSum,omitempty"`
	TokenOutSum   int64    `json:"tokenOutSum,omitempty"`
}

func (a CompareCostAggregate) CostAverageOrZero() float64 {
	if a.CostAverage == nil {
		return 0
	}
	return *a.CostAverage
}

type CompareCost struct {
	Comparable    bool                   `json:"comparable"`
	Reason        string                 `json:"reason,omitempty"`
	Basis         string                 `json:"basis,omitempty"`
	Engines       []CompareCostAggregate `json:"engines"`
	ExcludedCases int                    `json:"excludedCases"`
	Limitations   []string               `json:"limitations,omitempty"`
}

type CompareSummary struct {
	Cases                   int `json:"cases"`
	ComparableCases         int `json:"comparableCases"`
	PartialCases            int `json:"partialCases"`
	NotComparableCases      int `json:"notComparableCases"`
	MatchedAllExact         int `json:"matchedAllExact"`
	MatchedAllAnchorVariant int `json:"matchedAllAnchorVariant"`
	MatchedSome             int `json:"matchedSome"`
	MissedAll               int `json:"missedAll"`
	UnexpectedAll           int `json:"unexpectedAll"`
	Mixed                   int `json:"mixed"`
	EvidenceLossIssues      int `json:"evidenceLossIssues"`
	DuplicateRows           int `json:"duplicateRows"`
	Engines                 int `json:"engines"`
	CasesWithAdjudication   int `json:"casesWithAdjudication"`
	CasesWithDisagreement   int `json:"casesWithDisagreement"`
	MissingRationale        int `json:"missingRationale"`
}

type CompareReport struct {
	SchemaVersion int            `json:"schemaVersion"`
	Kind          string         `json:"kind"`
	Ledgers       []string       `json:"ledgers"`
	Summary       CompareSummary `json:"summary"`
	Cost          CompareCost    `json:"cost"`
	Cases         []CompareCase  `json:"cases"`
	Limitations   []string       `json:"limitations,omitempty"`
}

// LedgerKey returns the deterministic (caseId, engine) identity key.
func LedgerKey(row Row) string {
	return row.CaseID + "\x00" + row.Engine
}

// NamedLedger pairs a display name with raw JSONL content.
type NamedLedger struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// ParseLedgerReader parses versioned JSONL ledger rows from r.
func ParseLedgerReader(r io.Reader, sourceName string) ([]Row, error) {
	rows := make([]Row, 0, 64)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row Row
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("ledger %s line %d: %w", sourceName, lineNo, err)
		}
		if row.SchemaVersion != LedgerSchemaVersion || row.Kind != "pilot-ledger-row" {
			return nil, fmt.Errorf("ledger %s line %d: unsupported envelope (schemaVersion=%d kind=%q)", sourceName, lineNo, row.SchemaVersion, row.Kind)
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read ledger %s: %w", sourceName, err)
	}
	return rows, nil
}

// DedupRows deduplicates rows by (caseId, engine), last row wins, and sorts deterministically.
func DedupRows(in []Row) ([]Row, int) {
	seen := make(map[string]Row, len(in))
	duplicates := 0
	for _, row := range in {
		key := LedgerKey(row)
		if _, exists := seen[key]; exists {
			duplicates++
		}
		seen[key] = row
	}
	out := make([]Row, 0, len(seen))
	for _, row := range seen {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return LedgerKey(out[i]) < LedgerKey(out[j]) })
	return out, duplicates
}

// CompareLedgers parses one or more JSONL ledgers and produces a full CompareReport.
func CompareLedgers(ledgers []NamedLedger) (CompareReport, error) {
	if len(ledgers) == 0 {
		return CompareReport{}, fmt.Errorf("at least one ledger is required")
	}
	var all []Row
	names := make([]string, 0, len(ledgers))
	for i, l := range ledgers {
		name := strings.TrimSpace(l.Name)
		if name == "" {
			name = fmt.Sprintf("ledger-%d.jsonl", i+1)
		}
		names = append(names, name)
		rows, err := ParseLedgerReader(bytes.NewBufferString(l.Content), name)
		if err != nil {
			return CompareReport{}, err
		}
		all = append(all, rows...)
	}
	deduped, dups := DedupRows(all)
	return CompareRows(deduped, names, dups), nil
}
