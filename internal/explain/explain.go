// Package explain implements the deterministic grounded review Q&A engine
// (roadmap slice R30-16). It answers questions strictly from the stored run,
// snapshot, findings, policy revision metadata, merge risk, pre-merge checks,
// coverage, change stack and finishing-touch facts of the exact reviewed
// head. Every answer carries structured citations to the stored evidence and
// an explicit answered|refused status; unknown IDs, ambiguous or out-of-scope
// questions and missing evidence produce bounded refusals, never fabrication.
//
// The engine is pure and offline: it performs no network I/O, executes no
// commands, and never interprets stored text (finding messages, evidence,
// comment bodies) as instructions. Stored text is echoed only as bounded,
// control-character-neutralized data. An optional Provider interface exists
// for explicitly configured deployments; it defaults to nil and any request
// that asks for a provider answer is refused with provider_not_configured
// when no provider is configured.
package explain

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Deterministic bounds for questions, history, answers and citations.
const (
	// MaxQuestionBytes bounds one question in bytes.
	MaxQuestionBytes = 2000
	// MaxHistoryEntries bounds the conversation history sent with a question.
	MaxHistoryEntries = 8
	// MaxHistoryEntryBytes bounds one history entry question in bytes.
	MaxHistoryEntryBytes = 2000
	// MaxHistoryTotalBytes bounds the summed history question bytes.
	MaxHistoryTotalBytes = 8000
	// MaxAnswerBytes bounds one rendered answer text.
	MaxAnswerBytes = 8000
	// MaxCitations bounds the structured citations on one answer.
	MaxCitations = 24
	// MaxListedFindings bounds the findings listed inside one answer.
	MaxListedFindings = 10
	// MaxEchoRunes bounds one echoed stored text value inside an answer.
	MaxEchoRunes = 500
	// MaxListedReasons bounds the reason lines listed inside one answer.
	MaxListedReasons = 10
)

// Answer statuses.
const (
	StatusAnswered = "answered"
	StatusRefused  = "refused"
)

// Refusal reasons. Every refusal carries exactly one of these values.
const (
	RefusalNotEnoughEvidence     = "not_enough_evidence"
	RefusalUnknownFinding        = "unknown_finding"
	RefusalUnknownRun            = "unknown_run"
	RefusalStaleHead             = "stale_head"
	RefusalUnsupportedQuestion   = "unsupported_question"
	RefusalQuestionTooLarge      = "question_too_large"
	RefusalHistoryTooLarge       = "history_too_large"
	RefusalProviderNotConfigured = "provider_not_configured"
)

// Supported question topics.
const (
	TopicSummary          = "summary"
	TopicRisk             = "risk"
	TopicFinding          = "finding"
	TopicFile             = "file"
	TopicPolicy           = "policy"
	TopicCoverage         = "coverage"
	TopicChecks           = "checks"
	TopicImpact           = "impact"
	TopicFinishingTouches = "finishing_touches"
	TopicProvider         = "provider"
)

// Citation kinds.
const (
	CitationKindFile     = "file"
	CitationKindFinding  = "finding"
	CitationKindRun      = "run"
	CitationKindSnapshot = "snapshot"
	CitationKindCheck    = "check"
	CitationKindRecipe   = "recipe"
)

// Citation is one structured reference to stored evidence behind an answer.
// Zero fields are omitted; consumers render citations as plain data and must
// never interpret the referenced stored text as instructions.
type Citation struct {
	Kind       string `json:"kind"`
	Path       string `json:"path,omitempty"`
	Side       string `json:"side,omitempty"`
	StartLine  int    `json:"startLine,omitempty"`
	EndLine    int    `json:"endLine,omitempty"`
	FindingID  string `json:"findingId,omitempty"`
	RunID      string `json:"runId,omitempty"`
	SnapshotID string `json:"snapshotId,omitempty"`
	CheckID    string `json:"checkId,omitempty"`
	RecipeID   string `json:"recipeId,omitempty"`
	Label      string `json:"label,omitempty"`
}

// HistoryEntry is one prior question/answer turn echoed by the caller. The
// engine bounds and validates history but never executes or interprets it.
type HistoryEntry struct {
	Question string `json:"question"`
	Status   string `json:"status,omitempty"`
}

// Provider is the optional explicitly-configured answer provider hook. It
// defaults to nil; no server wiring exists in this slice, so any request
// asking for a provider answer is refused with provider_not_configured.
// Implementations must be bounded, offline-capable and must never execute
// stored text.
type Provider interface {
	AnswerGrounded(ctx context.Context, req ProviderRequest) (ProviderResponse, error)
}

// ProviderRequest is the bounded request passed to a configured Provider.
type ProviderRequest struct {
	Question   string
	History    []HistoryEntry
	RunID      string
	SnapshotID string
	HeadSHA    string
	BaseSHA    string
}

// ProviderResponse is the bounded answer returned by a configured Provider.
type ProviderResponse struct {
	Answer string
}

// Input carries the read-only stored facts for one grounded answer. Every
// field is input only; Answer never mutates it.
type Input struct {
	Run      *store.Run
	Snapshot *store.Snapshot
	Repo     *store.Repository
	Findings []*store.Finding

	Question string
	History  []HistoryEntry

	// Optional exact-SHA pins supplied by the caller. When set they must
	// match the stored snapshot exactly or the answer is refused stale_head
	// without leaking the stored values.
	ExpectedHead       string
	ExpectedBase       string
	ExpectedSnapshotID string

	// UseProvider asks for a provider answer. It is honored only when
	// Provider is explicitly configured; otherwise the request is refused
	// provider_not_configured. Deterministic local answers never use it.
	UseProvider bool
	Provider    Provider
}

// Output is one deterministic grounded answer or refusal.
type Output struct {
	Status        string     `json:"status"`
	RefusalReason string     `json:"refusalReason,omitempty"`
	Answer        string     `json:"answer,omitempty"`
	Citations     []Citation `json:"citations,omitempty"`
	Topics        []string   `json:"topics,omitempty"`
	RunID         string     `json:"runId,omitempty"`
	SnapshotID    string     `json:"snapshotId,omitempty"`
	HeadSHA       string     `json:"headSha,omitempty"`
	BaseSHA       string     `json:"baseSha,omitempty"`
}

// ValidateRequest checks the caller-controlled bounds (question size and
// history size) before the engine runs. It returns a refusal reason string,
// or "" when the request is within bounds. API layers map a non-empty result
// to a 400 response.
func ValidateRequest(question string, history []HistoryEntry) string {
	if len(question) > MaxQuestionBytes {
		return RefusalQuestionTooLarge
	}
	if len(history) > MaxHistoryEntries {
		return RefusalHistoryTooLarge
	}
	total := 0
	for _, h := range history {
		if len(h.Question) > MaxHistoryEntryBytes {
			return RefusalHistoryTooLarge
		}
		total += len(h.Question)
	}
	if total > MaxHistoryTotalBytes {
		return RefusalHistoryTooLarge
	}
	return ""
}

// Answer renders the deterministic grounded answer for one question strictly
// from the stored facts of the exact reviewed head.
func Answer(ctx context.Context, in Input) Output {
	if in.Run == nil || in.Snapshot == nil {
		return refusal(RefusalUnknownRun, "No stored run is available to answer from.", nil)
	}
	if reason := ValidateRequest(in.Question, in.History); reason != "" {
		switch reason {
		case RefusalQuestionTooLarge:
			return refusal(reason, fmt.Sprintf("The question exceeds the %d-byte bound.", MaxQuestionBytes), nil)
		default:
			return refusal(reason, fmt.Sprintf("The conversation history exceeds the bound of %d entries / %d bytes.", MaxHistoryEntries, MaxHistoryTotalBytes), nil)
		}
	}
	// Exact reviewed-SHA enforcement. A mismatch refuses without echoing any
	// stored SHA, snapshot ID or run ID back to the caller.
	if in.ExpectedSnapshotID != "" && in.ExpectedSnapshotID != string(in.Snapshot.ID) {
		return refusal(RefusalStaleHead, "The requested snapshot does not match the stored review for this run.", nil)
	}
	if in.ExpectedHead != "" && in.ExpectedHead != in.Snapshot.Head {
		return refusal(RefusalStaleHead, "The requested head does not match the stored review for this run.", nil)
	}
	if in.ExpectedBase != "" && in.ExpectedBase != in.Snapshot.Base {
		return refusal(RefusalStaleHead, "The requested base does not match the stored review for this run.", nil)
	}

	base := Output{
		RunID:      string(in.Run.ID),
		SnapshotID: string(in.Snapshot.ID),
		HeadSHA:    in.Snapshot.Head,
		BaseSHA:    in.Snapshot.Base,
	}

	if in.UseProvider {
		if in.Provider == nil {
			out := base
			out.Status = StatusRefused
			out.RefusalReason = RefusalProviderNotConfigured
			out.Answer = "No answer provider is configured for this server. Deterministic local answers remain available; ask without the provider option."
			return out
		}
		resp, err := in.Provider.AnswerGrounded(ctx, ProviderRequest{
			Question:   in.Question,
			History:    in.History,
			RunID:      string(in.Run.ID),
			SnapshotID: string(in.Snapshot.ID),
			HeadSHA:    in.Snapshot.Head,
			BaseSHA:    in.Snapshot.Base,
		})
		if err != nil {
			out := base
			out.Status = StatusRefused
			out.RefusalReason = RefusalNotEnoughEvidence
			out.Answer = "The configured answer provider could not answer this question."
			return out
		}
		out := base
		out.Status = StatusAnswered
		out.Topics = []string{TopicProvider}
		out.Answer = boundAnswer(identityLine(in) + "\n\n" + neutralize(resp.Answer, MaxEchoRunes*4))
		return out
	}

	q := strings.ToLower(strings.TrimSpace(in.Question))
	if q == "" {
		out := base
		out.Status = StatusRefused
		out.RefusalReason = RefusalUnsupportedQuestion
		out.Answer = "Ask a question about the stored review, for example \"summarize this review\" or \"explain finding <id>\"."
		return out
	}

	parsed := patch.Parse(in.Snapshot.Patch)
	class := classify(q, in.Findings, parsed)
	if class.refusal != "" {
		out := base
		out.Status = StatusRefused
		out.RefusalReason = class.refusal
		out.Answer = class.refusalText
		return out
	}

	var body string
	var citations []Citation
	switch class.primary {
	case TopicFinding:
		body, citations = answerFinding(in, class.findingID, class.whyIntent)
	case TopicFile:
		body, citations = answerFile(in, parsed, class.path, class.line)
	case TopicSummary:
		body, citations = answerSummary(in, parsed)
	case TopicRisk:
		body, citations = answerRisk(in, parsed)
	case TopicPolicy:
		body, citations = answerPolicy(in)
	case TopicCoverage:
		body, citations = answerCoverage(in, parsed)
	case TopicChecks:
		body, citations = answerChecks(in)
	case TopicImpact:
		body, citations = answerImpact(ctx, in, parsed)
	case TopicFinishingTouches:
		body, citations = answerFinishingTouches(in)
	default:
		out := base
		out.Status = StatusRefused
		out.RefusalReason = RefusalUnsupportedQuestion
		out.Answer = "This question is not supported. Ask about the summary, risk, a finding ID, a changed file, policy, coverage, pre-merge checks, impact or finishing touches."
		return out
	}
	if body == "" {
		// Topic handlers return an empty body only when the stored evidence
		// for the topic is absent; refuse rather than fabricate.
		out := base
		out.Status = StatusRefused
		out.RefusalReason = RefusalNotEnoughEvidence
		out.Answer = "There is not enough stored evidence to answer this question for the exact reviewed head."
		return out
	}
	out := base
	out.Status = StatusAnswered
	out.Topics = class.topics
	out.Answer = boundAnswer(identityLine(in) + "\n\n" + body)
	out.Citations = boundCitations(citations)
	return out
}

// refusal builds a refused output. When leakOK is false the identity fields
// stay empty so a stale-head refusal reveals nothing about the stored review.
func refusal(reason, text string, base *Output) Output {
	out := Output{Status: StatusRefused, RefusalReason: reason, Answer: text}
	if base != nil {
		out.RunID = base.RunID
		out.SnapshotID = base.SnapshotID
		out.HeadSHA = base.HeadSHA
		out.BaseSHA = base.BaseSHA
	}
	return out
}

// identityLine echoes the exact reviewed identity deterministically.
func identityLine(in Input) string {
	repo := "unknown repository"
	prPart := ""
	if in.Repo != nil {
		repo = neutralize(in.Repo.FullName, 200)
	}
	if in.Snapshot.PullRequestNumber > 0 {
		prPart = fmt.Sprintf(" PR #%d", in.Snapshot.PullRequestNumber)
	}
	return fmt.Sprintf("Grounded answer for %s%s - run %s, snapshot %s, head %s, base %s.",
		repo, prPart, in.Run.ID, in.Snapshot.ID, in.Snapshot.Head, in.Snapshot.Base)
}

// boundAnswer caps the answer text deterministically.
func boundAnswer(s string) string {
	if len(s) <= MaxAnswerBytes {
		return s
	}
	return s[:MaxAnswerBytes-len("\n...[answer truncated at bound]")] + "\n...[answer truncated at bound]"
}

// boundCitations deduplicates and caps the citation list, preserving order.
func boundCitations(c []Citation) []Citation {
	seen := map[string]struct{}{}
	out := make([]Citation, 0, len(c))
	for _, cit := range c {
		key := fmt.Sprintf("%s|%s|%s|%d|%d|%s|%s|%s|%s|%s",
			cit.Kind, cit.Path, cit.Side, cit.StartLine, cit.EndLine,
			cit.FindingID, cit.RunID, cit.SnapshotID, cit.CheckID, cit.RecipeID)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cit)
		if len(out) >= MaxCitations {
			break
		}
	}
	return out
}

// neutralize strips control characters from untrusted stored text and bounds
// its rune length. The result is data only: it is never interpreted as
// markdown, HTML, instructions or commands by the engine.
func neutralize(s string, maxRunes int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		if n >= maxRunes {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// classification is the deterministic result of reading one question.
type classification struct {
	primary     string
	topics      []string
	findingID   string
	path        string
	line        int
	whyIntent   bool
	refusal     string
	refusalText string
}

// classify reads the question with deterministic keyword and identifier
// matching only. The question text is never executed or interpreted beyond
// this classification.
func classify(q string, findings []*store.Finding, parsed []patch.File) classification {
	var c classification

	// Explicit finding references: "finding <id>", "why <id>", "explain <id>".
	// Command words may stack ("explain finding <id>"), so the candidate ID
	// is the first non-command token following any command word.
	tokens := strings.Fields(q)
	idByToken := map[string]bool{}
	for _, f := range findings {
		idByToken[strings.ToLower(string(f.ID))] = true
	}
	explicitID := ""
	for i, tok := range tokens {
		word := strings.Trim(tok, ".,;:!?\"'()[]{}")
		if !isCommandWord(word) || i+1 >= len(tokens) {
			continue
		}
		cand := strings.Trim(tokens[i+1], ".,;:!?\"'()[]{}")
		if looksLikeID(cand) && !isCommandWord(cand) && hasIDMarker(cand) {
			explicitID = strings.ToLower(cand)
			if word == "why" {
				c.whyIntent = true
			}
			break
		}
	}
	if explicitID != "" {
		if !idByToken[explicitID] {
			c.refusal = RefusalUnknownFinding
			c.refusalText = fmt.Sprintf("No finding with ID %q exists in the stored review for the exact reviewed head.", neutralize(explicitID, 80))
			return c
		}
		c.primary = TopicFinding
		c.findingID = explicitID
		c.topics = []string{TopicFinding}
		// A finding question can still carry a secondary topic keyword.
		c.topics = append(c.topics, keywordTopics(q, TopicFinding)...)
		return c
	}
	// Any token that exactly matches a stored finding ID.
	for _, tok := range tokens {
		trimmed := strings.ToLower(strings.Trim(tok, ".,;:!?\"'()[]{}"))
		if idByToken[trimmed] {
			c.primary = TopicFinding
			c.findingID = trimmed
			c.topics = append([]string{TopicFinding}, keywordTopics(q, TopicFinding)...)
			return c
		}
	}

	// Changed-file path references: the question contains a changed path.
	bestPath := ""
	for _, pf := range parsed {
		for _, p := range []string{pf.Path, pf.OldPath, pf.BinaryPath} {
			if p == "" {
				continue
			}
			if strings.Contains(q, strings.ToLower(p)) && len(p) > len(bestPath) {
				bestPath = p
			}
		}
	}
	if bestPath != "" {
		c.primary = TopicFile
		c.path = bestPath
		c.line = extractLine(q)
		c.topics = append([]string{TopicFile}, keywordTopics(q, TopicFile)...)
		return c
	}
	// A path-like token (contains "/" and a dotted name) that matches no
	// changed file is out of scope for the stored snapshot: refuse instead
	// of guessing.
	for _, tok := range tokens {
		trimmed := strings.Trim(tok, ".,;:!?\"'()[]{}")
		if strings.Contains(trimmed, "/") && strings.Contains(trimmed, ".") {
			c.refusal = RefusalNotEnoughEvidence
			c.refusalText = fmt.Sprintf("No stored evidence for path %q exists in the captured snapshot for the exact reviewed head.", neutralize(trimmed, 200))
			return c
		}
	}

	kw := keywordTopics(q, "")
	if len(kw) == 0 {
		if strings.Contains(q, "why") {
			c.refusal = RefusalUnsupportedQuestion
			c.refusalText = "To ask why a finding exists, name its finding ID, for example \"why f_pr42_01\". Finding IDs are listed in the review summary and the Review Desk."
			return c
		}
		c.refusal = RefusalUnsupportedQuestion
		c.refusalText = "This question is not supported. Ask about the summary, risk, a finding ID, a changed file, policy, coverage, pre-merge checks, impact or finishing touches."
		return c
	}
	c.primary = kw[0]
	c.topics = kw
	return c
}

// isCommandWord reports whether a token introduces an explicit finding
// reference rather than being a finding ID candidate itself.
func isCommandWord(s string) bool {
	switch s {
	case "finding", "why", "explain":
		return true
	default:
		return false
	}
}

// hasIDMarker reports whether a token carries a digit, dash or underscore,
// the shape real finding IDs have (engine IDs are hex-suffixed). It keeps
// plain words such as "was" from being read as finding references.
func hasIDMarker(s string) bool {
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return true
		}
	}
	return false
}

// looksLikeID reports whether a token has the shape of a finding ID.
func looksLikeID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if i == 0 {
			ok = (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		}
		if !ok {
			return false
		}
	}
	return true
}

// extractLine reads an explicit line reference such as "path.go:47",
// ":47" or "line 47".
func extractLine(q string) int {
	fields := strings.Fields(q)
	for i, f := range fields {
		if f == "line" && i+1 < len(fields) {
			var n int
			if _, err := fmt.Sscanf(fields[i+1], "%d", &n); err == nil && n > 0 {
				return n
			}
		}
		if idx := strings.LastIndex(f, ":"); idx >= 0 && idx+1 < len(f) {
			var n int
			if _, err := fmt.Sscanf(f[idx+1:], "%d", &n); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// keywordTopics returns the matched topic keywords in fixed priority order,
// excluding the already-primary topic.
func keywordTopics(q, exclude string) []string {
	var out []string
	add := func(topic string, matched bool) {
		if matched && topic != exclude {
			out = append(out, topic)
		}
	}
	add(TopicSummary, strings.Contains(q, "summar") || strings.Contains(q, "verdict") || strings.Contains(q, "overview") || strings.Contains(q, "state of") || strings.Contains(q, "explain"))
	add(TopicRisk, strings.Contains(q, "risk"))
	add(TopicPolicy, strings.Contains(q, "polic") || strings.Contains(q, "threshold") || strings.Contains(q, "profile") || strings.Contains(q, "revision"))
	add(TopicChecks, strings.Contains(q, "check") || strings.Contains(q, "pre-merge") || strings.Contains(q, "premerge") || strings.Contains(q, "ignore"))
	add(TopicCoverage, strings.Contains(q, "coverage") || strings.Contains(q, "test gap") || strings.Contains(q, "tests") || strings.Contains(q, "skipped") || strings.Contains(q, "unanalysed") || strings.Contains(q, "analyzed"))
	add(TopicImpact, strings.Contains(q, "impact") || strings.Contains(q, "stack") || strings.Contains(q, "layer") || strings.Contains(q, "dependent") || strings.Contains(q, "blast"))
	add(TopicFinishingTouches, strings.Contains(q, "finishing") || strings.Contains(q, "recipe") || strings.Contains(q, "handoff") || strings.Contains(q, "next step"))
	return out
}

// findStoredFinding returns the stored finding with the exact ID, or nil.
func findStoredFinding(findings []*store.Finding, id string) *store.Finding {
	for _, f := range findings {
		if strings.ToLower(string(f.ID)) == id {
			return f
		}
	}
	return nil
}

// findingCitations builds the citations for one finding: the finding itself
// plus one file citation per evidence anchor (bounded).
func findingCitations(f *store.Finding, runID, snapshotID string) []Citation {
	out := []Citation{{
		Kind:       CitationKindFinding,
		FindingID:  string(f.ID),
		RunID:      runID,
		SnapshotID: snapshotID,
		Label:      fmt.Sprintf("finding %s", f.ID),
	}}
	for i, ev := range f.Evidence {
		if i >= 5 {
			break
		}
		out = append(out, Citation{
			Kind:      CitationKindFile,
			Path:      ev.Path,
			Side:      string(ev.Side),
			StartLine: ev.StartLine,
			EndLine:   ev.EndLine,
			FindingID: string(f.ID),
			Label:     fmt.Sprintf("%s:%d", ev.Path, ev.StartLine),
		})
	}
	return out
}

// answerFinding renders the explain/why answer for one stored finding.
func answerFinding(in Input, id string, why bool) (string, []Citation) {
	f := findStoredFinding(in.Findings, id)
	if f == nil {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Finding %s: [%s] %s - %s.",
		f.ID, f.Severity, neutralize(f.Category, 120), neutralize(f.Message, MaxEchoRunes))
	if why {
		fmt.Fprintf(&b, "\nRaised by the %s check under policy revision %s", neutralize(f.Category, 120), neutralize(in.Run.PolicyRevision, 120))
		if strings.TrimSpace(in.Run.PolicySource) != "" {
			fmt.Fprintf(&b, " (source: %s)", neutralize(in.Run.PolicySource, 200))
		}
		b.WriteString(".")
	}
	if len(f.Evidence) == 0 {
		b.WriteString("\nEvidence: no anchor is stored for this finding.")
	} else {
		parts := make([]string, 0, len(f.Evidence))
		for i, ev := range f.Evidence {
			if i >= 5 {
				break
			}
			anchor := fmt.Sprintf("%s:%d", ev.Path, ev.StartLine)
			if ev.EndLine > ev.StartLine {
				anchor = fmt.Sprintf("%s:%d-%d", ev.Path, ev.StartLine, ev.EndLine)
			}
			parts = append(parts, fmt.Sprintf("%s (%s side)", anchor, ev.Side))
		}
		fmt.Fprintf(&b, "\nEvidence: %s.", strings.Join(parts, "; "))
	}
	if f.Suppressed {
		fmt.Fprintf(&b, "\nSuppressed by policy: %s.", neutralize(f.SuppressionReason, MaxEchoRunes))
	}
	if f.Disposition != "" && f.Disposition != store.DispositionOpen {
		line := fmt.Sprintf("\nDisposition: %s", f.Disposition)
		if f.DispositionBy != "" {
			line += fmt.Sprintf(" by %s", neutralize(f.DispositionBy, 120))
		}
		if f.DispositionNote != "" {
			line += fmt.Sprintf(" (%s)", neutralize(f.DispositionNote, MaxEchoRunes))
		}
		b.WriteString(line + ".")
	}
	if len(f.Suggestions) > 0 {
		fmt.Fprintf(&b, "\nFix suggestions: %d stored; apply manually from the Review Desk (DiffOtter never applies them).", len(f.Suggestions))
	}
	return b.String(), findingCitations(f, string(in.Run.ID), string(in.Snapshot.ID))
}

// fileStatus renders the deterministic status of one parsed patch file.
func fileStatus(pf patch.File) string {
	switch {
	case pf.Binary:
		return "binary"
	case pf.Path == "":
		return "deleted"
	case pf.OldPath == "":
		return "added"
	case pf.OldPath != pf.Path:
		return "renamed"
	default:
		return "modified"
	}
}

// answerFile renders the answer for one changed file path.
func answerFile(in Input, parsed []patch.File, path string, line int) (string, []Citation) {
	var pf *patch.File
	for i := range parsed {
		p := parsed[i]
		if p.Path == path || p.OldPath == path || p.BinaryPath == path {
			pf = &parsed[i]
			break
		}
	}
	if pf == nil {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "File %s: status %s, +%d/-%d lines in the captured patch.",
		path, fileStatus(*pf), len(pf.Added), pf.Deleted)
	var markers []string
	if engine.IsTestPath(path) {
		markers = append(markers, "test")
	}
	if engine.IsCodePath(path) {
		markers = append(markers, "code")
	}
	if engine.IsSensitivePath(path) {
		markers = append(markers, "security-sensitive")
	}
	if engine.IsMigrationPath(path) {
		markers = append(markers, "migration")
	}
	if pf.Binary {
		markers = append(markers, "binary")
	}
	if len(markers) > 0 {
		fmt.Fprintf(&b, "\nMarkers: %s.", strings.Join(markers, ", "))
	}
	if line > 0 {
		if pf.HasNewRange(line, line) {
			fmt.Fprintf(&b, "\nLine %d is visible in the captured new-side diff.", line)
		} else if pf.HasOldRange(line, line) {
			fmt.Fprintf(&b, "\nLine %d is visible in the captured old-side diff.", line)
		} else {
			fmt.Fprintf(&b, "\nLine %d is not visible in the captured diff for this file.", line)
		}
	}
	var onFile []*store.Finding
	for _, f := range in.Findings {
		for _, ev := range f.Evidence {
			if ev.Path == path {
				onFile = append(onFile, f)
				break
			}
		}
	}
	sort.Slice(onFile, func(i, j int) bool { return onFile[i].ID < onFile[j].ID })
	if len(onFile) == 0 {
		b.WriteString("\nNo stored findings are anchored to this file.")
	} else {
		fmt.Fprintf(&b, "\nStored findings on this file: %d.", len(onFile))
		for i, f := range onFile {
			if i >= MaxListedFindings {
				fmt.Fprintf(&b, "\n... and %d more not listed.", len(onFile)-i)
				break
			}
			loc := ""
			for _, ev := range f.Evidence {
				if ev.Path == path {
					loc = fmt.Sprintf(" at line %d", ev.StartLine)
					break
				}
			}
			fmt.Fprintf(&b, "\n- %s [%s] %s%s: %s", f.ID, f.Severity, neutralize(f.Category, 80), loc, neutralize(f.Message, 200))
		}
	}
	citations := []Citation{{
		Kind:       CitationKindFile,
		Path:       path,
		Side:       string(review.SideNew),
		StartLine:  line,
		EndLine:    line,
		SnapshotID: string(in.Snapshot.ID),
		Label:      path,
	}}
	for i, f := range onFile {
		if i >= 5 {
			break
		}
		citations = append(citations, Citation{
			Kind:      CitationKindFinding,
			FindingID: string(f.ID),
			RunID:     string(in.Run.ID),
			Label:     fmt.Sprintf("finding %s", f.ID),
		})
	}
	return b.String(), citations
}

// summaryFindings converts stored findings to engine summary findings.
func summaryFindings(findings []*store.Finding) []engine.SummaryFinding {
	out := make([]engine.SummaryFinding, 0, len(findings))
	for _, f := range findings {
		p := ""
		if len(f.Evidence) > 0 {
			p = f.Evidence[0].Path
		}
		out = append(out, engine.SummaryFinding{
			Severity:   f.Severity,
			Category:   f.Category,
			Path:       p,
			Suppressed: f.Suppressed,
		})
	}
	return out
}

// answerSummary renders the summarize answer from the same stored facts the
// review body uses.
func answerSummary(in Input, parsed []patch.File) (string, []Citation) {
	complete := in.Snapshot.Complete && in.Run.State == review.StateCompleted
	sum := engine.SummarizeSnapshot(string(in.Snapshot.ID), complete, in.Snapshot.IncompleteReasons, parsed, summaryFindings(in.Findings))
	var b strings.Builder
	fmt.Fprintf(&b, "State: %s. Verdict: %s. Policy revision: %s", in.Run.State, in.Run.Verdict, neutralize(in.Run.PolicyRevision, 120))
	if strings.TrimSpace(in.Run.PolicySource) != "" {
		fmt.Fprintf(&b, " (source: %s)", neutralize(in.Run.PolicySource, 200))
	}
	b.WriteString(".")
	if !complete {
		fmt.Fprintf(&b, "\nIncomplete: %s. Risk is not assessed for an incomplete review.", strings.Join(in.Snapshot.IncompleteReasons, "; "))
	}
	if in.Run.MergeRisk != nil {
		fmt.Fprintf(&b, "\nMerge risk: Level %d (%s), score %d.", in.Run.MergeRisk.Level, in.Run.MergeRisk.LevelName, in.Run.MergeRisk.Score)
	} else {
		b.WriteString("\nMerge risk: no rating is stored for this run.")
	}
	fmt.Fprintf(&b, "\nChanges: %d file(s), +%d/-%d lines, %d code file(s), %d test file(s).",
		len(parsed), sum.TotalAdded, sum.TotalDeleted, sum.CodeFilesChanged, sum.TestFilesChanged)
	if in.Run.Coverage == nil {
		b.WriteString("\nCoverage: no coverage record is stored for this run.")
	} else {
		fmt.Fprintf(&b, "\nCoverage: %d/%d file(s) analyzed, %d skipped.",
			in.Run.Coverage.FilesAnalyzed, in.Run.Coverage.FilesSeen, len(in.Run.Coverage.Skipped))
	}
	errorCount, warnCount, infoCount, suppressedCount, dismissedCount := 0, 0, 0, 0, 0
	var active []*store.Finding
	for _, f := range in.Findings {
		switch {
		case f.Suppressed:
			suppressedCount++
		case f.Disposition == store.DispositionDismissed:
			dismissedCount++
		default:
			active = append(active, f)
			switch f.Severity {
			case review.SeverityError:
				errorCount++
			case review.SeverityWarning:
				warnCount++
			default:
				infoCount++
			}
		}
	}
	fmt.Fprintf(&b, "\nFindings: %d error(s), %d warning(s), %d info, %d suppressed by policy, %d dismissed.",
		errorCount, warnCount, infoCount, suppressedCount, dismissedCount)
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	if len(active) == 0 {
		b.WriteString("\nNo active findings.")
	} else {
		b.WriteString("\nActive findings:")
		for i, f := range active {
			if i >= MaxListedFindings {
				fmt.Fprintf(&b, "\n... and %d more not listed.", len(active)-i)
				break
			}
			loc := ""
			if len(f.Evidence) > 0 {
				loc = fmt.Sprintf(" at %s:%d", f.Evidence[0].Path, f.Evidence[0].StartLine)
			}
			fmt.Fprintf(&b, "\n- %s [%s] %s%s: %s", f.ID, f.Severity, neutralize(f.Category, 80), loc, neutralize(f.Message, 200))
		}
	}
	citations := []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "run"},
		{Kind: CitationKindSnapshot, SnapshotID: string(in.Snapshot.ID), Label: "snapshot"},
	}
	for i, f := range active {
		if i >= 5 {
			break
		}
		citations = append(citations, Citation{
			Kind:      CitationKindFinding,
			FindingID: string(f.ID),
			RunID:     string(in.Run.ID),
			Label:     fmt.Sprintf("finding %s", f.ID),
		})
	}
	return b.String(), citations
}

// riskFacts builds the deterministic prereview facts from stored data, the
// same inputs the API summary uses for its derived default rating.
func riskFacts(in Input) prereview.Facts {
	findings := make([]review.Finding, 0, len(in.Findings))
	for _, f := range in.Findings {
		if f.Suppressed {
			continue
		}
		findings = append(findings, review.Finding{
			ID:       string(f.ID),
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
			Evidence: f.Evidence,
		})
	}
	var coverage review.Coverage
	if in.Run.Coverage != nil {
		coverage = *in.Run.Coverage
	}
	return prereview.FactsFromParts(
		in.Snapshot.Patch, in.Snapshot.Complete, in.Snapshot.IncompleteReasons,
		in.Run.State, coverage, findings, in.Run.IncompleteReasons,
		in.Snapshot.PRTitle, in.Snapshot.PRBody, len(in.Snapshot.IssueContext), in.Snapshot.PullRequestNumber > 0,
	)
}

// answerRisk renders the merge-risk answer. A stored rating is used when
// present; otherwise the deterministic default is derived from the stored
// snapshot facts exactly like the snapshot summary endpoint does, and the
// answer says so. An incomplete review never rates low.
func answerRisk(in Input, parsed []patch.File) (string, []Citation) {
	var b strings.Builder
	citations := []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "run"},
	}
	if in.Run.MergeRisk != nil {
		r := in.Run.MergeRisk
		fmt.Fprintf(&b, "Stored merge risk: Level %d (%s), score %d.", r.Level, r.LevelName, r.Score)
		if len(r.Reasons) > 0 {
			b.WriteString("\nReasons:")
			for i, reason := range r.Reasons {
				if i >= MaxListedReasons {
					fmt.Fprintf(&b, "\n... and %d more not listed.", len(r.Reasons)-i)
					break
				}
				fmt.Fprintf(&b, "\n- %s", neutralize(reason, 300))
			}
		}
	} else {
		risk := prereview.EvaluateRisk(riskFacts(in))
		fmt.Fprintf(&b, "No merge-risk rating is stored for this run; the deterministic default derived from the stored snapshot facts is Level %d (%s), score %d.", risk.Level, risk.LevelName, risk.Score)
		if len(risk.Reasons) > 0 {
			b.WriteString("\nReasons:")
			for i, reason := range risk.Reasons {
				if i >= MaxListedReasons {
					fmt.Fprintf(&b, "\n... and %d more not listed.", len(risk.Reasons)-i)
					break
				}
				fmt.Fprintf(&b, "\n- %s", neutralize(reason, 300))
			}
		}
	}
	if !in.Snapshot.Complete || in.Run.State != review.StateCompleted {
		b.WriteString("\nThe review is incomplete, so the rating is never low.")
	}
	for i, pf := range parsed {
		if i >= 5 {
			break
		}
		p := pf.Path
		if p == "" {
			p = pf.OldPath
		}
		if p == "" {
			p = pf.BinaryPath
		}
		if p == "" {
			continue
		}
		citations = append(citations, Citation{
			Kind:       CitationKindFile,
			Path:       p,
			SnapshotID: string(in.Snapshot.ID),
			Label:      p,
		})
	}
	return b.String(), citations
}

// answerPolicy renders the policy answer strictly from the stored revision
// and source metadata. It never invents policy values that are not stored.
func answerPolicy(in Input) (string, []Citation) {
	if strings.TrimSpace(in.Run.PolicyRevision) == "" {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "This run was reviewed under policy revision %s", neutralize(in.Run.PolicyRevision, 120))
	if strings.TrimSpace(in.Run.PolicySource) != "" {
		fmt.Fprintf(&b, " (source: %s)", neutralize(in.Run.PolicySource, 200))
	} else {
		b.WriteString(" (no source is recorded)")
	}
	fmt.Fprintf(&b, ". Verdict: %s. State: %s.", in.Run.Verdict, in.Run.State)
	b.WriteString("\nOnly the stored revision and source are reported; threshold and profile values are not stored on the run and are not invented here.")
	return b.String(), []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "policy revision"},
	}
}

// answerCoverage renders the coverage and test-gap answer.
func answerCoverage(in Input, parsed []patch.File) (string, []Citation) {
	if in.Run.Coverage == nil {
		return "", nil
	}
	cov := in.Run.Coverage
	var b strings.Builder
	fmt.Fprintf(&b, "Coverage: %d of %d seen file(s) analyzed, %d skipped.", cov.FilesAnalyzed, cov.FilesSeen, len(cov.Skipped))
	citations := []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "coverage"},
	}
	if len(cov.Skipped) > 0 {
		b.WriteString("\nSkipped files:")
		for i, sk := range cov.Skipped {
			if i >= MaxListedReasons {
				fmt.Fprintf(&b, "\n... and %d more not listed.", len(cov.Skipped)-i)
				break
			}
			fmt.Fprintf(&b, "\n- %s: %s", sk.Path, neutralize(sk.Reason, 200))
			citations = append(citations, Citation{
				Kind:       CitationKindFile,
				Path:       sk.Path,
				SnapshotID: string(in.Snapshot.ID),
				Label:      sk.Path,
			})
		}
	}
	codeFiles, testFiles := 0, 0
	for _, pf := range parsed {
		p := pf.Path
		if p == "" {
			p = pf.OldPath
		}
		if p == "" {
			continue
		}
		if engine.IsTestPath(p) {
			testFiles++
		} else if engine.IsCodePath(p) {
			codeFiles++
		}
	}
	fmt.Fprintf(&b, "\nChanged files: %d code file(s), %d test file(s).", codeFiles, testFiles)
	if codeFiles > 0 && testFiles == 0 {
		b.WriteString("\nTest gap: code files changed with no test file updates in this snapshot.")
	}
	if len(cov.RelatedFiles) > 0 {
		fmt.Fprintf(&b, "\nRelated-context files recorded: %d.", len(cov.RelatedFiles))
	}
	return b.String(), citations
}

// answerChecks renders the pre-merge checks answer from the stored results.
func answerChecks(in Input) (string, []Citation) {
	if len(in.Run.PreMergeChecks) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Stored pre-merge checks: %d.", len(in.Run.PreMergeChecks))
	citations := []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "pre-merge checks"},
	}
	checks := append([]review.PreMergeCheckResult(nil), in.Run.PreMergeChecks...)
	sort.Slice(checks, func(i, j int) bool { return checks[i].ID < checks[j].ID })
	for _, c := range checks {
		fmt.Fprintf(&b, "\n- %s (%s): %s [%s mode]", neutralize(c.Title, 120), c.ID, c.Status, c.Mode)
		if strings.TrimSpace(c.Detail) != "" {
			fmt.Fprintf(&b, " - %s", neutralize(c.Detail, 300))
		}
		if c.Ignored != nil {
			fmt.Fprintf(&b, " (ignored by %s: %s; the original status is kept)", neutralize(c.Ignored.Actor, 120), neutralize(c.Ignored.Reason, 200))
		}
		citations = append(citations, Citation{
			Kind:    CitationKindCheck,
			CheckID: c.ID,
			RunID:   string(in.Run.ID),
			Label:   fmt.Sprintf("check %s", c.ID),
		})
	}
	return b.String(), citations
}

// answerImpact renders the change-stack and impact answer recomputed from the
// stored snapshot facts with the shared deterministic function, exactly like
// the run export does. Without a local checkout root, direct dependents are
// honestly reported not_analysed.
func answerImpact(ctx context.Context, in Input, parsed []patch.File) (string, []Citation) {
	if len(parsed) == 0 {
		return "", nil
	}
	counts := map[string]int{}
	for _, f := range in.Findings {
		if f.Suppressed {
			continue
		}
		if len(f.Evidence) > 0 && f.Evidence[0].Path != "" {
			counts[f.Evidence[0].Path]++
		}
	}
	complete := in.Snapshot.Complete && in.Run.State == review.StateCompleted
	stack := changestack.Compute(ctx, changestack.Input{
		Parsed:            parsed,
		FindingCounts:     counts,
		Complete:          complete,
		IncompleteReasons: append(append([]string(nil), in.Snapshot.IncompleteReasons...), in.Run.IncompleteReasons...),
		RepoRoot:          "",
	})
	var b strings.Builder
	fmt.Fprintf(&b, "Change stack: %d file(s) in %d layer(s).", len(parsed), len(stack.Layers))
	citations := []Citation{
		{Kind: CitationKindSnapshot, SnapshotID: string(in.Snapshot.ID), Label: "snapshot"},
	}
	for _, layer := range stack.Layers {
		fmt.Fprintf(&b, "\n- %s: %d file(s) (+%d/-%d), %d finding(s). %s",
			layer.Title, layer.FileCount, layer.Added, layer.Deleted, layer.FindingCount, neutralize(layer.Summary, 300))
		for i, f := range layer.Files {
			if i >= 3 {
				break
			}
			citations = append(citations, Citation{
				Kind:       CitationKindFile,
				Path:       f.Path,
				SnapshotID: string(in.Snapshot.ID),
				Label:      f.Path,
			})
		}
	}
	impact := stack.Impact
	fmt.Fprintf(&b, "\nImpact: Go symbols %s; API operations %s; migrations %d path(s); config/security %d config, %d security-sensitive, %d workflow path(s).",
		impact.GoSymbols.Status, impact.APIOperations.Status, impact.Migrations.Count,
		len(impact.ConfigSecurity.ConfigPaths), len(impact.ConfigSecurity.SecurityPaths), len(impact.ConfigSecurity.WorkflowPaths))
	fmt.Fprintf(&b, "\nBlast radius: %s.", neutralize(impact.BlastRadius.Summary, 300))
	fmt.Fprintf(&b, "\nDirect dependents: %s.", impact.DirectDependents.Status)
	if impact.DirectDependents.Reason != "" {
		fmt.Fprintf(&b, " %s", neutralize(impact.DirectDependents.Reason, 200))
	}
	if len(stack.Unsupported) > 0 {
		parts := make([]string, 0, len(stack.Unsupported))
		for _, u := range stack.Unsupported {
			parts = append(parts, fmt.Sprintf("%s (%d file(s))", u.Language, u.Files))
		}
		fmt.Fprintf(&b, "\nUnsupported symbol analysis: %s.", strings.Join(parts, "; "))
	}
	if !complete {
		b.WriteString("\nThe snapshot is incomplete; this stack describes only the captured facts.")
	}
	return b.String(), citations
}

// answerFinishingTouches renders the finishing-touch answer from the stored
// recipe results, with the explicit human-approval-only wording.
func answerFinishingTouches(in Input) (string, []Citation) {
	if len(in.Run.FinishingTouches) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Stored finishing-touch recipes: %d. Human approval only; DiffOtter never applies, commits, or pushes them.", len(in.Run.FinishingTouches))
	citations := []Citation{
		{Kind: CitationKindRun, RunID: string(in.Run.ID), SnapshotID: string(in.Snapshot.ID), Label: "finishing touches"},
	}
	recipes := append([]review.FinishingTouchRecipe(nil), in.Run.FinishingTouches...)
	sort.Slice(recipes, func(i, j int) bool { return recipes[i].ID < recipes[j].ID })
	for _, r := range recipes {
		fmt.Fprintf(&b, "\n- %s (%s, %s): %s - %s", neutralize(r.Name, 80), r.Kind, r.Status, neutralize(r.Title, 120), neutralize(r.Summary, 300))
		if r.Status == "skipped" && r.SkipReason != "" {
			fmt.Fprintf(&b, " Skipped: %s.", neutralize(r.SkipReason, 200))
		}
		citations = append(citations, Citation{
			Kind:     CitationKindRecipe,
			RecipeID: r.ID,
			RunID:    string(in.Run.ID),
			Label:    fmt.Sprintf("recipe %s", r.Name),
		})
		for i, f := range r.Files {
			if i >= 3 {
				break
			}
			citations = append(citations, Citation{
				Kind:       CitationKindFile,
				Path:       f,
				SnapshotID: string(in.Snapshot.ID),
				Label:      f,
			})
		}
	}
	return b.String(), citations
}
