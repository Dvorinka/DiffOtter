package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// RiskSignal explains one factor contributing to a snapshot's computed risk level.
type RiskSignal struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"` // info, warning, error
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

// SubsystemGroup rolls up changed files and findings under a logical package or folder.
type SubsystemGroup struct {
	Name         string   `json:"name"`
	Files        []string `json:"files"`
	Added        int      `json:"added"`
	Deleted      int      `json:"deleted"`
	FindingCount int      `json:"findingCount"`
}

// SummaryFinding is the lightweight finding view used by SummarizeSnapshot.
type SummaryFinding struct {
	Severity   review.Severity
	Category   string
	Path       string
	Suppressed bool
}

// SnapshotSummary captures a deterministic walkthrough and explainable risk profile.
type SnapshotSummary struct {
	SnapshotID       string           `json:"snapshotId"`
	RiskLevel        string           `json:"riskLevel"` // low, medium, high
	RiskScore        int              `json:"riskScore"`
	RiskSignals      []RiskSignal     `json:"riskSignals"`
	Subsystems       []SubsystemGroup `json:"subsystems"`
	TestFilesChanged int              `json:"testFilesChanged"`
	CodeFilesChanged int              `json:"codeFilesChanged"`
	TotalAdded       int              `json:"totalAdded"`
	TotalDeleted     int              `json:"totalDeleted"`
	Walkthrough      []string         `json:"walkthrough"`
	// ChangeStack is the additive deterministic change-stack and impact
	// view computed by the shared changestack function from the stored
	// snapshot facts and findings. Direct dependents are not_analysed here
	// because a stored snapshot carries no local checkout root.
	ChangeStack *review.ChangeStack `json:"changeStack,omitempty"`
}

// SummarizeSnapshot deterministically groups changed files, evaluates risk
// signals, and builds concise walkthrough notes without calling any model.
func SummarizeSnapshot(snapshotID string, complete bool, incompleteReasons []string, parsed []patch.File, findings []SummaryFinding) SnapshotSummary {
	subMap := map[string]*SubsystemGroup{}
	findingByPath := map[string]int{}
	errorCount, warnCount, suppressedCount := 0, 0, 0
	for _, f := range findings {
		if f.Suppressed {
			suppressedCount++
			continue
		}
		if f.Path != "" {
			findingByPath[f.Path]++
		}
		switch f.Severity {
		case review.SeverityError:
			errorCount++
		case review.SeverityWarning:
			warnCount++
		}
	}

	totalAdded, totalDeleted := 0, 0
	codeFiles, testFiles, binaryFiles := 0, 0, 0
	securityPaths, migrationPaths, workflowPaths := 0, 0, 0

	for _, f := range parsed {
		p := f.Path
		if p == "" {
			p = f.OldPath
		}
		if p == "" && f.BinaryPath != "" {
			p = f.BinaryPath
		}
		if p == "" {
			continue
		}
		sub := classifySubsystem(p)
		grp, ok := subMap[sub]
		if !ok {
			grp = &SubsystemGroup{Name: sub, Files: []string{}}
			subMap[sub] = grp
		}
		grp.Files = append(grp.Files, p)
		grp.Added += len(f.Added)
		grp.Deleted += f.Deleted
		grp.FindingCount += findingByPath[p]

		totalAdded += len(f.Added)
		totalDeleted += f.Deleted
		if f.Binary {
			binaryFiles++
			continue
		}
		if IsTestPath(p) {
			testFiles++
		} else if IsCodePath(p) {
			codeFiles++
		}
		if IsSensitivePath(p) {
			securityPaths++
		}
		if IsMigrationPath(p) {
			migrationPaths++
		}
		if strings.Contains(strings.ToLower(p), ".github/workflows/") {
			workflowPaths++
		}
	}

	subsystems := make([]SubsystemGroup, 0, len(subMap))
	for _, g := range subMap {
		sort.Strings(g.Files)
		subsystems = append(subsystems, *g)
	}
	sort.Slice(subsystems, func(i, j int) bool {
		if subsystems[i].FindingCount != subsystems[j].FindingCount {
			return subsystems[i].FindingCount > subsystems[j].FindingCount
		}
		return subsystems[i].Name < subsystems[j].Name
	})

	signals := make([]RiskSignal, 0, 6)
	score := 0
	if !complete {
		score += 4
		signals = append(signals, RiskSignal{
			Kind: "incomplete_capture", Severity: "warning",
			Title:  "Incomplete snapshot capture",
			Detail: "Patch capture is incomplete; risk and findings cannot be treated as clean.",
		})
	}
	if errorCount > 0 {
		score += 4 + errorCount
		signals = append(signals, RiskSignal{
			Kind: "error_findings", Severity: "error",
			Title:  fmt.Sprintf("%d error finding(s)", errorCount),
			Detail: "Deterministic or provider checks flagged high-severity defects requiring attention.",
		})
	}
	if warnCount > 0 {
		score += 2
		signals = append(signals, RiskSignal{
			Kind: "warning_findings", Severity: "warning",
			Title:  fmt.Sprintf("%d warning finding(s)", warnCount),
			Detail: "Review warnings anchored in the changed lines before approving.",
		})
	}
	if securityPaths > 0 {
		score += 2
		signals = append(signals, RiskSignal{
			Kind: "sensitive_paths", Severity: "warning",
			Title:  fmt.Sprintf("%d sensitive path(s) touched", securityPaths),
			Detail: "Changes touch auth, webhook, security, secret, or publish-handling paths.",
		})
	}
	if migrationPaths > 0 {
		score += 2
		signals = append(signals, RiskSignal{
			Kind: "migrations", Severity: "warning",
			Title:  fmt.Sprintf("%d database/SQL file(s)", migrationPaths),
			Detail: "Verify forward compatibility, locks, and rollback safety.",
		})
	}
	if workflowPaths > 0 {
		score += 1
		signals = append(signals, RiskSignal{
			Kind: "workflows", Severity: "info",
			Title:  fmt.Sprintf("%d CI workflow file(s)", workflowPaths),
			Detail: "Check action SHA pinning and secret scoping.",
		})
	}
	if codeFiles > 0 && testFiles == 0 {
		score += 2
		signals = append(signals, RiskSignal{
			Kind: "missing_tests", Severity: "warning",
			Title:  "Code changed without test updates",
			Detail: fmt.Sprintf("%d code file(s) changed with 0 test files in this snapshot.", codeFiles),
		})
	}
	if totalAdded+totalDeleted > 300 {
		score += 1
		signals = append(signals, RiskSignal{
			Kind: "high_churn", Severity: "info",
			Title:  "High diff churn",
			Detail: fmt.Sprintf("%d lines changed (+%d / -%d).", totalAdded+totalDeleted, totalAdded, totalDeleted),
		})
	}
	if binaryFiles > 0 {
		signals = append(signals, RiskSignal{
			Kind: "binary_files", Severity: "info",
			Title:  fmt.Sprintf("%d binary file(s) skipped", binaryFiles),
			Detail: "Binary assets are excluded from line-level checks.",
		})
	}

	riskLevel := "low"
	switch {
	case score >= 5:
		riskLevel = "high"
	case score >= 2:
		riskLevel = "medium"
	}

	walkthrough := make([]string, 0, 5)
	if len(parsed) == 0 {
		walkthrough = append(walkthrough, "No file changes are visible in this snapshot.")
	} else {
		topNames := make([]string, 0, min(3, len(subsystems)))
		for i := 0; i < len(subsystems) && i < 3; i++ {
			topNames = append(topNames, subsystems[i].Name)
		}
		walkthrough = append(walkthrough, fmt.Sprintf("Touches %d file(s) (+%d / -%d) across %d subsystem(s), led by %s.", len(parsed), totalAdded, totalDeleted, len(subsystems), strings.Join(topNames, ", ")))
	}
	if codeFiles > 0 || testFiles > 0 {
		walkthrough = append(walkthrough, fmt.Sprintf("Includes %d code file(s) and %d test file(s).", codeFiles, testFiles))
	}
	if errorCount > 0 || warnCount > 0 {
		walkthrough = append(walkthrough, fmt.Sprintf("Flagged %d active error(s) and %d warning(s) (%d suppressed by policy).", errorCount, warnCount, suppressedCount))
	} else if complete {
		walkthrough = append(walkthrough, fmt.Sprintf("Zero active errors or warnings detected (%d suppressed by policy).", suppressedCount))
	}
	if migrationPaths > 0 || securityPaths > 0 {
		walkthrough = append(walkthrough, "Prioritize reviewing sensitive security/auth/migration paths first.")
	}

	findingCounts := make(map[string]int, len(findings))
	for _, f := range findings {
		if f.Suppressed || f.Path == "" {
			continue
		}
		findingCounts[f.Path]++
	}
	stack := changestack.Compute(context.Background(), changestack.Input{
		Parsed:            parsed,
		FindingCounts:     findingCounts,
		Complete:          complete,
		IncompleteReasons: incompleteReasons,
		RepoRoot:          "",
	})

	return SnapshotSummary{
		SnapshotID:       snapshotID,
		RiskLevel:        riskLevel,
		RiskScore:        score,
		RiskSignals:      signals,
		Subsystems:       subsystems,
		TestFilesChanged: testFiles,
		CodeFilesChanged: codeFiles,
		TotalAdded:       totalAdded,
		TotalDeleted:     totalDeleted,
		Walkthrough:      walkthrough,
		ChangeStack:      &stack,
	}
}

func classifySubsystem(p string) string {
	slash := filepath.ToSlash(p)
	parts := strings.Split(slash, "/")
	if len(parts) == 1 {
		return "root"
	}
	if len(parts) >= 3 && (parts[0] == "internal" || parts[0] == "cmd" || parts[0] == "pkg" || parts[0] == "web") {
		return parts[0] + "/" + parts[1]
	}
	if parts[0] == ".github" && len(parts) >= 2 {
		return ".github/" + parts[1]
	}
	return parts[0]
}

func isTestFile(lower string) bool {
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasPrefix(lower, "tests/")
}

// IsTestPath reports whether a repository-relative path looks like a test file.
func IsTestPath(p string) bool {
	return isTestFile(strings.ToLower(p))
}

// IsCodePath reports whether a repository-relative path is a supported code file.
func IsCodePath(p string) bool {
	return isCodeFile(strings.ToLower(p))
}

// IsSensitivePath reports whether a repository-relative path touches auth,
// webhook, security, secret or publish handling.
func IsSensitivePath(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "auth") || strings.Contains(lower, "webhook") ||
		strings.Contains(lower, "security") || strings.Contains(lower, "secret") ||
		strings.Contains(lower, "publish")
}

// IsMigrationPath reports whether a repository-relative path is a database
// migration or SQL file.
func IsMigrationPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "migrations/") || strings.HasSuffix(lower, ".sql")
}

func isCodeFile(lower string) bool {
	switch filepath.Ext(lower) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".sql":
		return true
	default:
		return false
	}
}
