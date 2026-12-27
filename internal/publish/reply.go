package publish

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Deterministic bounds for PR comment command replies. GitHub caps a comment
// body at 65536 characters; replies stay far below that and bound every
// repeatable section so one oversized stored value can never produce an
// unbounded or unstable reply.
const (
	maxCommandReplyBytes     = 8000
	maxReplyMessageRunes     = 500
	maxReplyEvidenceAnchors  = 5
	maxReplyFindingsListed   = 10
	maxReplyRiskSignalTitles = 6
)

// CommandReplyInput carries the stored facts for one explain/why/summarize
// answer. Every field is read-only input; the renderer never mutates it and
// never calls a provider. The command text from the comment never reaches
// this input: only the parser-validated command name and finding ID do.
type CommandReplyInput struct {
	Command   string
	FindingID string
	Marker    string
	Run       *store.Run
	Snapshot  *store.Snapshot
	Repo      *store.Repository
	Findings  []*store.Finding
}

// CommandReplyOutput is one deterministic reply body and its outcome.
type CommandReplyOutput struct {
	Body    string
	Outcome string
}

// BuildCommandReply renders the deterministic answer for an authorized
// /diffotter explain, why or summarize command strictly from the stored run,
// snapshot, policy revision and finding evidence of the exact reviewed head.
// All untrusted stored text (messages, categories, paths, reasons, actor
// names) is Markdown-escaped and HTML-comment-neutralized, every section is
// bounded and sorted, and the idempotency marker is appended last so
// truncation can never destroy it. An unknown finding ID yields a bounded
// not-found refusal that reveals nothing beyond the requested ID itself.
func BuildCommandReply(in CommandReplyInput) CommandReplyOutput {
	run, snap, repo := in.Run, in.Snapshot, in.Repo
	header := fmt.Sprintf("DiffOtter %s for %s PR #%d (head %s)",
		review.MDEscape(in.Command), review.MDEscape(repo.FullName), snap.PullRequestNumber, review.MDCode(shortSHA(snap.Head)))

	if in.Command == forge.CommandSummarize {
		body := header + "\n\n" + renderSummarizeFacts(run, snap, in.Findings)
		return CommandReplyOutput{Body: finishCommandReply(body, in.Marker), Outcome: store.CommandOutcomeAnswered}
	}

	finding := findStoredFinding(in.Findings, in.FindingID)
	if finding == nil {
		body := fmt.Sprintf("%s\n\nNo finding with ID %s exists in the completed review for the current head of this pull request. Finding IDs are listed in the review summary and the Review Desk.",
			header, review.MDCode(neutralizeComments(in.FindingID)))
		return CommandReplyOutput{Body: finishCommandReply(body, in.Marker), Outcome: store.CommandOutcomeFindingNotFound}
	}

	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n\n")
	switch in.Command {
	case forge.CommandExplain:
		renderExplainFinding(&b, finding)
	case forge.CommandWhy:
		renderWhyFinding(&b, finding, run)
	default:
		// Unreachable through the worker dispatch; fail closed with a
		// bounded refusal rather than rendering something unexpected.
		b.WriteString("This command is not supported for stored-evidence replies.")
		return CommandReplyOutput{Body: finishCommandReply(b.String(), in.Marker), Outcome: store.CommandOutcomeFindingNotFound}
	}
	return CommandReplyOutput{Body: finishCommandReply(b.String(), in.Marker), Outcome: store.CommandOutcomeAnswered}
}

// BuildCommandRefusal renders the bounded refusal for a command that cannot
// be answered because no completed review is stored for the exact current
// head. It deliberately contains no stored head SHA, finding data or other
// stale details: only the repository, pull request number and command name,
// all of which the comment author already knows.
func BuildCommandRefusal(repo *store.Repository, pullNumber int64, command, outcome, marker string) string {
	var reason string
	switch outcome {
	case store.CommandOutcomeStaleHead:
		reason = "the stored review is for a different head than the current pull request head"
	case store.CommandOutcomeNoCompletedRun:
		reason = "no completed review is stored for the current head of this pull request"
	default:
		reason = "no completed review is stored for the current head of this pull request"
	}
	body := fmt.Sprintf("DiffOtter %s for %s PR #%d\n\nCannot answer yet: %s. Run `/diffotter review` on the current head first, then ask again.",
		review.MDEscape(command), review.MDEscape(repo.FullName), pullNumber, review.MDEscape(reason))
	return finishCommandReply(body, marker)
}

// BuildCommandHelp renders the deterministic /diffotter help reply. It works
// without a stored review for the head: the list is static, the repository
// and pull number are escaped, and the marker is appended last so repeated
// deliveries reconcile instead of duplicating.
func BuildCommandHelp(repo *store.Repository, pullNumber int64, marker string) string {
	body := fmt.Sprintf("DiffOtter commands for %s PR #%d\n\n", review.MDEscape(repo.FullName), pullNumber) +
		"- `/diffotter review` or `/diffotter rerun`: run a fresh review of the current head.\n" +
		"- `/diffotter summarize`: summarize the stored review for the exact current head.\n" +
		"- `/diffotter explain <finding-id>`: show the stored evidence for one finding.\n" +
		"- `/diffotter why <finding-id>`: explain why DiffOtter raised one finding.\n" +
		"- `/diffotter help`: show this command list.\n\n" +
		"`@diffotter` works in place of `/diffotter`. A command must start a plain-text line outside code fences. Repository owners, members, and collaborators can run commands; bots and edited comments are ignored.\n\n" +
		"Replies post only when publishing is enabled globally and for this repository and the GitHub App has issues or pull_requests write permission. In shadow mode, open the DiffOtter Review Desk and use Ask for grounded Q&A. DiffOtter is advisory and never approves, merges, or blocks a pull request."
	return finishCommandReply(body, marker)
}

// finishCommandReply bounds the body and appends the marker last, preserving
// it through truncation exactly like the review body renderer.
func finishCommandReply(body, marker string) string {
	if marker == "" {
		if len(body) > maxCommandReplyBytes {
			body = truncateUTF8(body, maxCommandReplyBytes-len(truncationNote)) + truncationNote
		}
		return strings.TrimRight(body, "\n") + "\n"
	}
	if len(body)+len(marker)+2 > maxCommandReplyBytes {
		keep := maxCommandReplyBytes - len(marker) - len(truncationNote) - 2
		body = truncateUTF8(body, keep) + truncationNote
	}
	return strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
}

func findStoredFinding(findings []*store.Finding, id string) *store.Finding {
	if id == "" {
		return nil
	}
	for _, f := range findings {
		if string(f.ID) == id {
			return f
		}
	}
	return nil
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

// renderExplainFinding renders the finding context and evidence for
// /diffotter explain: severity, category, message, evidence anchors,
// disposition and actor when a reviewer set them, suppression reason when
// policy withheld the finding, and the stored fix suggestions when present.
func renderExplainFinding(b *strings.Builder, f *store.Finding) {
	fmt.Fprintf(b, "Finding %s\n", review.MDCode(neutralizeComments(string(f.ID))))
	fmt.Fprintf(b, "- Severity: %s | Category: %s\n", review.MDEscape(string(f.Severity)), review.MDEscape(f.Category))
	fmt.Fprintf(b, "- Message: %s\n", review.MDEscape(truncateRunes(f.Message, maxReplyMessageRunes)))
	renderEvidenceAnchors(b, f)
	if f.Suppressed {
		fmt.Fprintf(b, "- Suppressed by policy: %s\n", review.MDEscape(truncateRunes(f.SuppressionReason, maxReplyMessageRunes)))
	}
	if f.Disposition != "" && f.Disposition != store.DispositionOpen {
		line := fmt.Sprintf("- Disposition: %s", review.MDEscape(f.Disposition))
		if f.DispositionBy != "" {
			line += fmt.Sprintf(" by %s", review.MDEscape(f.DispositionBy))
		}
		if f.DispositionNote != "" {
			line += fmt.Sprintf(" (%s)", review.MDEscape(truncateRunes(f.DispositionNote, maxReplyMessageRunes)))
		}
		b.WriteString(line + "\n")
	}
	if len(f.Suggestions) > 0 {
		first := f.Suggestions[0]
		fmt.Fprintf(b, "- Fix suggestions: %d stored; first: %s at %s (apply manually from the Review Desk)\n",
			len(f.Suggestions), review.MDEscape(truncateRunes(first.Title, 200)),
			review.MDCode(neutralizeComments(fmt.Sprintf("%s:%d-%d", first.Path, first.StartLine, first.EndLine))))
	}
}

// renderWhyFinding renders the rule, category, anchor and evidence reason
// for /diffotter why: which stored check category raised the finding, under
// which policy revision, anchored where, and the stored reason text.
func renderWhyFinding(b *strings.Builder, f *store.Finding, run *store.Run) {
	fmt.Fprintf(b, "Finding %s was raised by the %s check under policy %s",
		review.MDCode(neutralizeComments(string(f.ID))), review.MDCode(neutralizeComments(f.Category)),
		review.MDCode(neutralizeComments(run.PolicyRevision)))
	if strings.TrimSpace(run.PolicySource) != "" {
		fmt.Fprintf(b, " (source: %s)", review.MDEscape(run.PolicySource))
	}
	b.WriteString(".\n")
	fmt.Fprintf(b, "- Severity: %s\n", review.MDEscape(string(f.Severity)))
	renderEvidenceAnchors(b, f)
	fmt.Fprintf(b, "- Reason: %s\n", review.MDEscape(truncateRunes(f.Message, maxReplyMessageRunes)))
	if f.Suppressed {
		fmt.Fprintf(b, "- Suppressed by policy: %s\n", review.MDEscape(truncateRunes(f.SuppressionReason, maxReplyMessageRunes)))
	}
}

func renderEvidenceAnchors(b *strings.Builder, f *store.Finding) {
	if len(f.Evidence) == 0 {
		b.WriteString("- Evidence: no anchor stored.\n")
		return
	}
	parts := make([]string, 0, maxReplyEvidenceAnchors)
	for i, ev := range f.Evidence {
		if i >= maxReplyEvidenceAnchors {
			break
		}
		anchor := fmt.Sprintf("%s:%d", ev.Path, ev.StartLine)
		if ev.EndLine > ev.StartLine {
			anchor = fmt.Sprintf("%s:%d-%d", ev.Path, ev.StartLine, ev.EndLine)
		}
		parts = append(parts, fmt.Sprintf("%s (%s side)", review.MDCode(neutralizeComments(anchor)), review.MDEscape(string(ev.Side))))
	}
	line := "- Evidence: " + strings.Join(parts, "; ")
	if len(f.Evidence) > maxReplyEvidenceAnchors {
		line += fmt.Sprintf("; +%d more anchor(s) not listed", len(f.Evidence)-maxReplyEvidenceAnchors)
	}
	b.WriteString(line + "\n")
}

// renderSummarizeFacts renders the /diffotter summarize answer from the same
// stored facts the R30-02 review body uses: state, verdict, policy, risk,
// change counts, coverage and a bounded findings summary.
func renderSummarizeFacts(run *store.Run, snap *store.Snapshot, findings []*store.Finding) string {
	parsed := patch.Parse(snap.Patch)
	complete := snap.Complete && run.State == review.StateCompleted

	sumFindings := make([]engine.SummaryFinding, 0, len(findings))
	type ranked struct {
		f    *store.Finding
		path string
		line int
	}
	var active []ranked
	errorCount, warnCount, infoCount, suppressedCount, dismissedCount := 0, 0, 0, 0, 0
	for _, f := range findings {
		path, line := "", 0
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
			line = f.Evidence[0].StartLine
		}
		if f.Suppressed {
			suppressedCount++
			sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: path, Suppressed: true})
			continue
		}
		if f.Disposition == store.DispositionDismissed {
			dismissedCount++
			continue
		}
		active = append(active, ranked{f: f, path: path, line: line})
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: path})
		switch f.Severity {
		case review.SeverityError:
			errorCount++
		case review.SeverityWarning:
			warnCount++
		default:
			infoCount++
		}
	}
	sort.Slice(active, func(i, j int) bool {
		a, b := active[i], active[j]
		if a.path != b.path {
			return a.path < b.path
		}
		if a.line != b.line {
			return a.line < b.line
		}
		if severityRank(a.f.Severity) != severityRank(b.f.Severity) {
			return severityRank(a.f.Severity) < severityRank(b.f.Severity)
		}
		if a.f.Category != b.f.Category {
			return a.f.Category < b.f.Category
		}
		if a.f.Message != b.f.Message {
			return a.f.Message < b.f.Message
		}
		return a.f.ID < b.f.ID
	})

	sum := engine.SummarizeSnapshot(string(snap.ID), complete, snap.IncompleteReasons, parsed, sumFindings)

	var b strings.Builder
	fmt.Fprintf(&b, "- State: %s | Verdict: %s | Policy: %s", run.State, run.Verdict, review.MDEscape(run.PolicyRevision))
	if strings.TrimSpace(run.PolicySource) != "" {
		fmt.Fprintf(&b, " (source: %s)", review.MDEscape(run.PolicySource))
	}
	b.WriteString("\n")
	if complete {
		fmt.Fprintf(&b, "- Risk: %s (score %d)", sum.RiskLevel, sum.RiskScore)
		if len(sum.RiskSignals) > 0 {
			titles := make([]string, 0, maxReplyRiskSignalTitles)
			for i, sig := range sum.RiskSignals {
				if i >= maxReplyRiskSignalTitles {
					break
				}
				titles = append(titles, review.MDEscape(sig.Title))
			}
			fmt.Fprintf(&b, ": %s", strings.Join(titles, "; "))
		}
		b.WriteString("\n")
	} else {
		b.WriteString("- Risk: not assessed (incomplete snapshot or run)\n")
	}
	fmt.Fprintf(&b, "- Changes: %d file(s) (+%d / -%d), %d code file(s), %d test file(s)\n",
		len(parsed), sum.TotalAdded, sum.TotalDeleted, sum.CodeFilesChanged, sum.TestFilesChanged)
	if run.Coverage == nil {
		b.WriteString("- Coverage: unavailable (no coverage record stored for this run).\n")
	} else {
		fmt.Fprintf(&b, "- Coverage: %d/%d file(s) analyzed, %d skipped\n",
			run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen, len(run.Coverage.Skipped))
	}
	fmt.Fprintf(&b, "- Findings: %d error(s), %d warning(s), %d info, %d suppressed by policy, %d dismissed\n",
		errorCount, warnCount, infoCount, suppressedCount, dismissedCount)
	if len(active) == 0 {
		b.WriteString("- No active findings.\n")
	} else {
		b.WriteString("- Active findings:\n")
		listed := 0
		for _, a := range active {
			if listed >= maxReplyFindingsListed {
				break
			}
			listed++
			f := a.f
			if a.path != "" {
				fmt.Fprintf(&b, "  - [%s] %s at %s: %s\n", f.Severity, review.MDEscape(f.Category),
					review.MDCode(neutralizeComments(fmt.Sprintf("%s:%d", a.path, a.line))),
					review.MDEscape(truncateRunes(f.Message, maxReplyMessageRunes)))
			} else {
				fmt.Fprintf(&b, "  - [%s] %s: %s\n", f.Severity, review.MDEscape(f.Category),
					review.MDEscape(truncateRunes(f.Message, maxReplyMessageRunes)))
			}
		}
		if len(active) > listed {
			fmt.Fprintf(&b, "  - ... and %d more finding(s) not listed (row bound %d).\n", len(active)-listed, maxReplyFindingsListed)
		}
	}
	return b.String()
}
