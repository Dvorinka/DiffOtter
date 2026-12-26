// Package prereview deterministically evaluates merge risk and configured
// pre-merge checks from stored snapshot and run facts. It performs no
// network, command execution or provider calls: every input is bounded
// data derived from the captured snapshot, the review result and optional
// pull request metadata.
package prereview

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// Score thresholds mapping a deterministic risk score to a 1-5 level.
// Level 1 Minimal is score 0 (no factors); Level 2 Low is 1-3; Level 3
// Moderate is 4-6; Level 4 High is 7-9; Level 5 Critical is 10 or more.
// An incomplete snapshot or run is forced to at least Level 4 High.
const (
	level2MinScore = 1
	level3MinScore = 4
	level4MinScore = 7
	level5MinScore = 10
)

// Facts is the bounded deterministic input for merge-risk and pre-merge
// check evaluation. Every field derives from the captured snapshot, the
// review result or optional pull request metadata.
type Facts struct {
	// Complete is true only when the snapshot is complete and the run
	// reached a completed state. Incomplete input never rates low risk and
	// never reports clean checks.
	Complete bool
	// IncompleteReasons lists the explicit reasons the input is incomplete.
	IncompleteReasons []string

	Paths           []string
	Added           int
	Deleted         int
	CodeFiles       int
	TestFiles       int
	MigrationPaths  []string
	SensitivePaths  []string
	ErrorFindings   int
	WarningFindings int
	FilesSeen       int
	FilesAnalyzed   int

	// HasPRMetadata distinguishes a local run without pull request
	// metadata from a run whose PR metadata was fetched. PR title,
	// description and linked-issue checks report skipped (never pass)
	// when no PR metadata exists.
	HasPRMetadata    bool
	PRTitle          string
	PRBody           string
	LinkedIssueCount int
}

// FactsFromSnapshot builds the evaluation facts from a captured snapshot
// and its review result. PR metadata fields are optional and bounded by the
// caller.
func FactsFromSnapshot(snap *snapshot.Snapshot, result review.Result, prTitle, prBody string, linkedIssueCount int, hasPRMetadata bool) Facts {
	return FactsFromParts(snap.Patch, snap.Complete, snap.IncompleteReasons, result.State, result.Coverage, result.Findings, result.IncompleteReasons, prTitle, prBody, linkedIssueCount, hasPRMetadata)
}

// FactsFromParts builds the evaluation facts from raw stored pieces: the
// patch bytes, completeness, run state, coverage and findings. It lets API
// and CLI surfaces recompute deterministic results from stored snapshot and
// run facts without fabricating anything.
func FactsFromParts(patchBytes []byte, complete bool, snapshotReasons []string, state review.State, coverage review.Coverage, findings []review.Finding, runReasons []string, prTitle, prBody string, linkedIssueCount int, hasPRMetadata bool) Facts {
	return FactsFromParsed(patch.Parse(patchBytes), complete, snapshotReasons, state, coverage, findings, runReasons, prTitle, prBody, linkedIssueCount, hasPRMetadata)
}

// FactsFromParsed builds the evaluation facts from an already-parsed patch
// slice so callers such as engine.Run avoid parsing the patch repeatedly.
func FactsFromParsed(parsed []patch.File, complete bool, snapshotReasons []string, state review.State, coverage review.Coverage, findings []review.Finding, runReasons []string, prTitle, prBody string, linkedIssueCount int, hasPRMetadata bool) Facts {
	f := Facts{
		Complete:          complete && state == review.StateCompleted,
		IncompleteReasons: append([]string(nil), runReasons...),
		FilesSeen:         coverage.FilesSeen,
		FilesAnalyzed:     coverage.FilesAnalyzed,
		HasPRMetadata:     hasPRMetadata,
		PRTitle:           prTitle,
		PRBody:            prBody,
		LinkedIssueCount:  linkedIssueCount,
	}
	if !complete && len(f.IncompleteReasons) == 0 {
		f.IncompleteReasons = append([]string(nil), snapshotReasons...)
	}
	seenPaths := map[string]struct{}{}
	for _, pf := range parsed {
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
		if _, dup := seenPaths[p]; dup {
			continue
		}
		seenPaths[p] = struct{}{}
		f.Paths = append(f.Paths, p)
		f.Added += len(pf.Added)
		f.Deleted += pf.Deleted
		if pf.Binary {
			continue
		}
		if isTestPath(p) {
			f.TestFiles++
		} else if isCodePath(p) {
			f.CodeFiles++
		}
		if isMigrationPath(p) {
			f.MigrationPaths = append(f.MigrationPaths, p)
		}
		if isSensitivePath(p) {
			f.SensitivePaths = append(f.SensitivePaths, p)
		}
	}
	sort.Strings(f.Paths)
	sort.Strings(f.MigrationPaths)
	sort.Strings(f.SensitivePaths)
	for _, finding := range findings {
		switch finding.Severity {
		case review.SeverityError:
			f.ErrorFindings++
		case review.SeverityWarning:
			f.WarningFindings++
		}
	}
	return f
}

// LevelForScore maps a merge-risk score to its level. An incomplete run is
// raised further by EvaluateRisk.
func LevelForScore(score int) int {
	switch {
	case score >= level5MinScore:
		return review.MergeRiskLevelCritical
	case score >= level4MinScore:
		return review.MergeRiskLevelHigh
	case score >= level3MinScore:
		return review.MergeRiskLevelModerate
	case score >= level2MinScore:
		return review.MergeRiskLevelLow
	default:
		return review.MergeRiskLevelMinimal
	}
}

// EvaluateRisk computes the deterministic merge-risk rating. Incomplete
// input is forced to at least Level 4 High with an explicit reason; it can
// never report Minimal or Low.
func EvaluateRisk(f Facts) review.MergeRisk {
	score := 0
	reasons := make([]string, 0, 8)
	add := func(points int, format string, args ...any) {
		score += points
		reasons = append(reasons, fmt.Sprintf(format, args...))
	}

	if !f.Complete {
		detail := "snapshot or run incomplete"
		if len(f.IncompleteReasons) > 0 {
			detail = fmt.Sprintf("snapshot or run incomplete: %s", strings.Join(f.IncompleteReasons, "; "))
		}
		if len(detail) > review.MaxMergeRiskReasonBytes {
			detail = detail[:review.MaxMergeRiskReasonBytes]
		}
		// A large forced base guarantees at least Level 4 High regardless
		// of every other factor.
		add(level4MinScore, "Incomplete evidence: %s; risk cannot be rated low", detail)
	}
	if f.ErrorFindings > 0 {
		points := 4 * f.ErrorFindings
		if points > 12 {
			points = 12
		}
		add(points, "%d error finding(s) require attention before merge", f.ErrorFindings)
	}
	if f.WarningFindings > 0 {
		points := 2 * f.WarningFindings
		if points > 6 {
			points = 6
		}
		add(points, "%d warning finding(s) anchored in changed lines", f.WarningFindings)
	}
	if len(f.SensitivePaths) > 0 {
		add(3, "%d security-sensitive path(s) touched (auth, webhook, security, secret or publish handling)", len(f.SensitivePaths))
	}
	if len(f.MigrationPaths) > 0 {
		add(3, "%d database migration or SQL file(s) changed; verify forward compatibility and rollback safety", len(f.MigrationPaths))
	}
	if f.CodeFiles > 0 && f.TestFiles == 0 {
		add(3, "%d code file(s) changed with no test file updates", f.CodeFiles)
	}
	churn := f.Added + f.Deleted
	switch {
	case churn > 1000:
		add(2, "Very high diff churn: %d lines changed (+%d/-%d)", churn, f.Added, f.Deleted)
	case churn > 300:
		add(1, "High diff churn: %d lines changed (+%d/-%d)", churn, f.Added, f.Deleted)
	}
	if len(f.Paths) > 20 {
		add(1, "Large change surface: %d files changed", len(f.Paths))
	}
	if f.Complete && f.FilesSeen > f.FilesAnalyzed {
		add(1, "Coverage gap: %d of %d seen file(s) were not analyzed", f.FilesSeen-f.FilesAnalyzed, f.FilesSeen)
	}

	level := LevelForScore(score)
	if !f.Complete && level < review.MergeRiskLevelHigh {
		level = review.MergeRiskLevelHigh
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "No risk factors detected in the changed paths, size, tests, migrations, findings or coverage")
	}
	if len(reasons) > review.MaxMergeRiskReasons {
		reasons = reasons[:review.MaxMergeRiskReasons]
	}
	return review.MergeRisk{
		Level:     level,
		LevelName: review.MergeRiskLevelName(level),
		Score:     score,
		Reasons:   reasons,
	}
}

// EvaluateChecks evaluates every configured pre-merge check against the
// facts. An incomplete run reports all configured checks as unknown, never
// pass. A local run without PR metadata reports the PR title, description
// and linked-issue checks as skipped with an explicit reason.
func EvaluateChecks(cfg *policy.PreMergeChecksPolicy, f Facts) []review.PreMergeCheckResult {
	if cfg == nil || len(cfg.Checks) == 0 {
		return nil
	}
	results := make([]review.PreMergeCheckResult, 0, len(cfg.Checks))
	for _, c := range cfg.Checks {
		results = append(results, evaluateCheck(c, f))
	}
	return results
}

// DefaultCheckTitle returns the deterministic display title for a check
// when the policy did not configure one.
func DefaultCheckTitle(c policy.PreMergeCheckConfig) string {
	if strings.TrimSpace(c.Title) != "" {
		return strings.TrimSpace(c.Title)
	}
	switch c.Kind {
	case policy.PreMergeCheckKindPRTitle:
		return "PR title requirements"
	case policy.PreMergeCheckKindPRDescription:
		return "PR description requirements"
	case policy.PreMergeCheckKindLinkedIssue:
		return "Linked issue"
	case policy.PreMergeCheckKindTestsUpdated:
		return "Tests updated"
	case policy.PreMergeCheckKindChangelogDocs:
		return "Changelog or docs updated"
	case policy.PreMergeCheckKindMigrationSafety:
		return "Migration safety"
	case policy.PreMergeCheckKindSecuritySensitive:
		return "Security-sensitive paths"
	case policy.PreMergeCheckKindCustomPaths:
		return "Custom path requirements"
	default:
		return "Pre-merge check"
	}
}

func evaluateCheck(c policy.PreMergeCheckConfig, f Facts) review.PreMergeCheckResult {
	result := review.PreMergeCheckResult{
		ID:     c.ID,
		Title:  DefaultCheckTitle(c),
		Kind:   c.Kind,
		Mode:   c.Mode,
		Status: review.PreMergeCheckStatusPass,
		Detail: "",
	}
	violation := func(format string, args ...any) {
		result.Detail = fmt.Sprintf(format, args...)
		switch c.Mode {
		case review.PreMergeCheckModeError:
			result.Status = review.PreMergeCheckStatusError
		case review.PreMergeCheckModeWarning:
			result.Status = review.PreMergeCheckStatusWarning
		default:
			result.Status = review.PreMergeCheckStatusSkipped
		}
	}
	pass := func(format string, args ...any) {
		result.Status = review.PreMergeCheckStatusPass
		result.Detail = fmt.Sprintf(format, args...)
	}
	notApplicable := func(format string, args ...any) {
		result.Status = review.PreMergeCheckStatusNotApplicable
		result.Detail = fmt.Sprintf(format, args...)
	}

	if c.Mode == review.PreMergeCheckModeOff {
		result.Status = review.PreMergeCheckStatusSkipped
		result.Detail = "Check disabled by mode off"
		return result
	}
	if !f.Complete {
		// Incomplete snapshots and runs never report clean checks.
		result.Status = review.PreMergeCheckStatusUnknown
		reason := "run incomplete"
		if len(f.IncompleteReasons) > 0 {
			reason = fmt.Sprintf("run incomplete: %s", strings.Join(f.IncompleteReasons, "; "))
		}
		if len(reason) > review.MaxPreMergeCheckDetailBytes {
			reason = reason[:review.MaxPreMergeCheckDetailBytes]
		}
		result.Detail = fmt.Sprintf("Check not evaluated: %s; incomplete runs never report clean checks", reason)
		return result
	}

	switch c.Kind {
	case policy.PreMergeCheckKindPRTitle:
		evaluatePRTitle(c, f, &result, violation, pass)
	case policy.PreMergeCheckKindPRDescription:
		evaluatePRDescription(c, f, &result, violation, pass)
	case policy.PreMergeCheckKindLinkedIssue:
		evaluateLinkedIssue(c, f, &result, violation, pass)
	case policy.PreMergeCheckKindTestsUpdated:
		evaluateTestsUpdated(c, f, &result, violation, pass, notApplicable)
	case policy.PreMergeCheckKindChangelogDocs:
		evaluateCompanionPaths(c, f, &result, violation, pass, notApplicable,
			"changelog or docs", "no changed path requires a changelog or docs update")
	case policy.PreMergeCheckKindMigrationSafety:
		evaluateMigrationSafety(c, f, &result, violation, pass)
	case policy.PreMergeCheckKindSecuritySensitive:
		evaluateSecuritySensitive(c, f, &result, violation, pass)
	case policy.PreMergeCheckKindCustomPaths:
		evaluateCompanionPaths(c, f, &result, violation, pass, notApplicable,
			"companion path", "no changed path matches the configured paths")
	default:
		result.Status = review.PreMergeCheckStatusUnknown
		result.Detail = fmt.Sprintf("Unsupported check kind %q", c.Kind)
	}
	if len(result.Detail) > review.MaxPreMergeCheckDetailBytes {
		result.Detail = result.Detail[:review.MaxPreMergeCheckDetailBytes]
	}
	if len(result.Evidence) > review.MaxPreMergeCheckEvidence {
		result.Evidence = result.Evidence[:review.MaxPreMergeCheckEvidence]
	}
	for i, ev := range result.Evidence {
		if len(ev) > review.MaxPreMergeCheckEvidenceBytes {
			result.Evidence[i] = ev[:review.MaxPreMergeCheckEvidenceBytes]
		}
	}
	return result
}

// noPRMetadata reports the explicit skipped reason for PR metadata checks
// on local runs without pull request metadata.
func noPRMetadata(result *review.PreMergeCheckResult) {
	result.Status = review.PreMergeCheckStatusSkipped
	result.Detail = "Skipped: no pull request metadata is available for this local run; the check is neither passed nor failed"
}

func evaluatePRTitle(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass func(string, ...any)) {
	if !f.HasPRMetadata {
		noPRMetadata(result)
		return
	}
	title := strings.TrimSpace(f.PRTitle)
	var problems []string
	if c.MinLength > 0 && len(title) < c.MinLength {
		problems = append(problems, fmt.Sprintf("title is %d characters, minimum %d", len(title), c.MinLength))
	}
	if c.Pattern != "" {
		if ok, err := path.Match(c.Pattern, title); err != nil || !ok {
			problems = append(problems, fmt.Sprintf("title does not match pattern %q", c.Pattern))
		}
	}
	if c.Template != "" && !strings.Contains(title, c.Template) {
		problems = append(problems, fmt.Sprintf("title does not contain required text %q", c.Template))
	}
	if len(problems) > 0 {
		violation("PR title violates configured requirements: %s", strings.Join(problems, "; "))
		return
	}
	pass("PR title satisfies the configured requirements")
}

func evaluatePRDescription(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass func(string, ...any)) {
	if !f.HasPRMetadata {
		noPRMetadata(result)
		return
	}
	body := f.PRBody
	var problems []string
	if c.MinLength > 0 && len(body) < c.MinLength {
		problems = append(problems, fmt.Sprintf("description is %d characters, minimum %d", len(body), c.MinLength))
	}
	if c.Template != "" && !strings.Contains(body, c.Template) {
		problems = append(problems, fmt.Sprintf("description does not contain required text %q", c.Template))
	}
	for _, section := range c.RequiredSections {
		if !strings.Contains(body, section) {
			problems = append(problems, fmt.Sprintf("description is missing required section %q", section))
		}
	}
	if len(problems) > 0 {
		violation("PR description violates configured requirements: %s", strings.Join(problems, "; "))
		return
	}
	pass("PR description satisfies the configured requirements")
}

func evaluateLinkedIssue(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass func(string, ...any)) {
	if !f.HasPRMetadata {
		noPRMetadata(result)
		return
	}
	if f.LinkedIssueCount < 1 {
		violation("No linked issue was found in the bounded pull request issue context")
		return
	}
	result.Evidence = append(result.Evidence, fmt.Sprintf("%d linked issue(s) in the bounded issue context", f.LinkedIssueCount))
	pass("Pull request links %d issue(s)", f.LinkedIssueCount)
}

func evaluateTestsUpdated(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass, notApplicable func(string, ...any)) {
	if f.CodeFiles == 0 {
		notApplicable("No code files changed; test updates are not required")
		return
	}
	if f.TestFiles == 0 {
		violation("%d code file(s) changed with no test file updates", f.CodeFiles)
		return
	}
	result.Evidence = append(result.Evidence, fmt.Sprintf("%d test file(s) changed alongside %d code file(s)", f.TestFiles, f.CodeFiles))
	pass("Test files were updated alongside code changes")
}

// evaluateCompanionPaths evaluates the changelog_docs and custom_paths
// kinds: changed paths matching Paths require at least one changed path to
// match every CompanionPaths glob.
func evaluateCompanionPaths(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass, notApplicable func(string, ...any), companionLabel, noMatchDetail string) {
	paths := c.Paths
	var matched []string
	if len(paths) == 0 {
		// No selector globs means every changed path is in scope (the
		// changelog_docs default: any change requires the companion).
		matched = append(matched, f.Paths...)
	} else {
		for _, p := range f.Paths {
			for _, glob := range paths {
				if ok, err := path.Match(glob, p); err == nil && ok {
					matched = append(matched, p)
					break
				}
			}
		}
	}
	if len(matched) == 0 {
		notApplicable("%s", noMatchDetail)
		return
	}
	sort.Strings(matched)
	var missing []string
	for _, companion := range c.CompanionPaths {
		found := false
		for _, p := range f.Paths {
			if ok, err := path.Match(companion, p); err == nil && ok {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, companion)
		}
	}
	if len(missing) > 0 {
		result.Evidence = append(result.Evidence, matched...)
		violation("Changed path(s) %s require %s match; missing companion pattern(s): %s",
			strings.Join(boundedList(matched), ", "), companionLabel, strings.Join(missing, ", "))
		return
	}
	result.Evidence = append(result.Evidence, matched...)
	pass("Changed path(s) %s have the required %s companion match", strings.Join(boundedList(matched), ", "), companionLabel)
}

func evaluateMigrationSafety(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass func(string, ...any)) {
	if len(f.MigrationPaths) == 0 {
		pass("No database migration or SQL files changed")
		return
	}
	var missing []string
	for _, companion := range c.CompanionPaths {
		found := false
		for _, p := range f.Paths {
			if ok, err := path.Match(companion, p); err == nil && ok {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, companion)
		}
	}
	result.Evidence = append(result.Evidence, f.MigrationPaths...)
	if len(missing) > 0 {
		violation("Migration file(s) %s changed without the required companion evidence; missing pattern(s): %s",
			strings.Join(boundedList(f.MigrationPaths), ", "), strings.Join(missing, ", "))
		return
	}
	pass("Migration file(s) %s changed with the required companion evidence", strings.Join(boundedList(f.MigrationPaths), ", "))
}

func evaluateSecuritySensitive(c policy.PreMergeCheckConfig, f Facts, result *review.PreMergeCheckResult, violation, pass func(string, ...any)) {
	if len(f.SensitivePaths) == 0 {
		pass("No security-sensitive paths changed")
		return
	}
	var missing []string
	for _, companion := range c.CompanionPaths {
		found := false
		for _, p := range f.Paths {
			if ok, err := path.Match(companion, p); err == nil && ok {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, companion)
		}
	}
	result.Evidence = append(result.Evidence, f.SensitivePaths...)
	if len(missing) > 0 {
		violation("Security-sensitive path(s) %s changed without the required companion evidence; missing pattern(s): %s",
			strings.Join(boundedList(f.SensitivePaths), ", "), strings.Join(missing, ", "))
		return
	}
	pass("Security-sensitive path(s) %s changed with the required companion evidence", strings.Join(boundedList(f.SensitivePaths), ", "))
}

// boundedList caps a list for display inside bounded detail strings.
func boundedList(items []string) []string {
	if len(items) > 10 {
		return append(append([]string(nil), items[:10]...), fmt.Sprintf("... and %d more", len(items)-10))
	}
	return items
}

// Path classifiers mirror the engine's exported classifiers so the
// prereview package stays independent of the engine (which imports it).
func isTestPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasPrefix(lower, "tests/")
}

func isCodePath(p string) bool {
	lower := strings.ToLower(p)
	switch path.Ext(lower) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".sql":
		return true
	default:
		return false
	}
}

func isSensitivePath(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "auth") || strings.Contains(lower, "webhook") ||
		strings.Contains(lower, "security") || strings.Contains(lower, "secret") ||
		strings.Contains(lower, "publish")
}

func isMigrationPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "migrations/") || strings.HasSuffix(lower, ".sql")
}
