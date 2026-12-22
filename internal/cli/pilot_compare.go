package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/pilot"
)

type compareReport = pilot.CompareReport
type compareCase = pilot.CompareCase
type compareEngine = pilot.CompareEngine

func loadCompareRows(paths []string) ([]pilot.Row, int, error) {
	all := make([]pilot.Row, 0, 128)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, fmt.Errorf("read ledger %s: %w", path, err)
		}
		rows, err := pilot.ParseLedgerReader(bytes.NewReader(data), path)
		if err != nil {
			return nil, 0, fmt.Errorf("read %w", err)
		}
		all = append(all, rows...)
	}
	deduped, duplicates := pilot.DedupRows(all)
	return deduped, duplicates, nil
}

func runPilotCompare(ledgerPaths []string, format string, stdout, stderr io.Writer) int {
	if format != "text" && format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", format)
		return 2
	}
	if len(ledgerPaths) == 0 {
		printf(stderr, "diffotter: pilot compare requires at least one --ledger path\n")
		return 2
	}
	rows, duplicates, err := loadCompareRows(ledgerPaths)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	report := pilot.CompareRows(rows, ledgerPaths, duplicates)
	if format == "json" {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			printf(stderr, "diffotter: encode compare report: %v\n", err)
			return 1
		}
		if _, err := io.WriteString(stdout, string(raw)+"\n"); err != nil {
			printf(stderr, "diffotter: write compare report: %v\n", err)
			return 1
		}
		return 0
	}
	printCompareReport(stdout, report)
	return 0
}

func printCompareReport(w io.Writer, report pilot.CompareReport) {
	summary := report.Summary
	printf(w, "pilot compare: %d cases, %d comparable, %d partial, %d not comparable\n",
		summary.Cases, summary.ComparableCases, summary.PartialCases, summary.NotComparableCases)
	printf(w, "findings: matched_all_exact=%d matched_all_variant=%d matched_some=%d missed_all=%d unexpected_all=%d mixed=%d\n",
		summary.MatchedAllExact, summary.MatchedAllAnchorVariant, summary.MatchedSome,
		summary.MissedAll, summary.UnexpectedAll, summary.Mixed)
	if summary.DuplicateRows > 0 {
		printf(w, "duplicate rows: %d (last row wins)\n", summary.DuplicateRows)
	}
	if summary.EvidenceLossIssues > 0 {
		printf(w, "evidence-loss issues: %d\n", summary.EvidenceLossIssues)
	}
	for _, caseEntry := range report.Cases {
		status := "COMPARABLE"
		if !caseEntry.Comparable {
			status = "NOT COMPARABLE"
		}
		if caseEntry.Partial {
			status += " (partial)"
		}
		printf(w, "%s %s [%s] input=%s\n", strings.ToUpper(caseEntry.CaseID), status, caseEntry.CaseID, caseEntry.Input.Status)
		for _, eng := range caseEntry.Engines {
			printf(w, "  %s: state=%s scorable=%t matched=%d missed=%d unexpected=%d cost_known=%t basis=%s exec_ms=%d labels=%t\n",
				eng.Engine, eng.ResultState, eng.Scorable, eng.Matched, eng.Missed, eng.Unexpected,
				eng.CostKnown, eng.Basis, eng.ExecMS, eng.HasLabels,
			)
		}
		findings := caseEntry.Findings
		printf(w, "  findings: groups=%d exact=%d variant=%d some=%d missed_all=%d unexpected_all=%d mixed=%d\n",
			findings.Groups, findings.MatchedAllExact, findings.MatchedAllAnchorVariant,
			findings.MatchedSome, findings.MissedAll, findings.UnexpectedAll, findings.Mixed,
		)
		if len(caseEntry.EvidenceLoss) > 0 {
			for _, issue := range caseEntry.EvidenceLoss {
				printf(w, "    evidence %s/%s: %s\n", issue.Engine, issue.Kind, issue.Detail)
			}
		}
		for _, reason := range caseEntry.Reasons {
			printf(w, "  note: %s\n", reason)
		}
		if len(caseEntry.Findings.Entries) > 0 {
			shown := 0
			for _, entry := range caseEntry.Findings.Entries {
				if entry.Bucket == pilot.BucketMatchedAllExact || entry.Bucket == pilot.BucketMissedAll || entry.Bucket == pilot.BucketUnexpectedAll {
					continue
				}
				if shown >= 20 {
					printf(w, "    ... and %d more non-trivial entries\n", len(caseEntry.Findings.Entries)-shown)
					break
				}
				printf(w, "    [%s] %s/%s %s %s %d-%d: %s (%s)\n",
					entry.Bucket, entry.Severity, entry.Category, entry.Path, entry.Side,
					entry.StartLine, entry.EndLine, entry.Message, formatEngineStatuses(entry.Engines),
				)
				shown++
			}
		}
	}
	cost := report.Cost
	printf(w, "cost: comparable=%t", cost.Comparable)
	if cost.Reason != "" {
		printf(w, " reason=%q", cost.Reason)
	}
	printf(w, " basis=%s excluded_cases=%d\n", cost.Basis, cost.ExcludedCases)
	for _, eng := range cost.Engines {
		printf(w, "  %s: included=%d cost_known=%d cost_unknown=%d basis=%s", eng.Engine, eng.CasesIncluded, eng.CostKnown, eng.CostUnknown, eng.Basis)
		if eng.CostSum != nil {
			printf(w, " cost_sum=%g cost_avg=%g", *eng.CostSum, eng.CostAverageOrZero())
		}
		printf(w, " exec_ms_sum=%d exec_ms_avg=%d", eng.ExecMSSum, eng.ExecMSAverage)
		if eng.TokenInSum != 0 || eng.TokenOutSum != 0 {
			printf(w, " tokens=%d/%d", eng.TokenInSum, eng.TokenOutSum)
		}
		printf(w, "\n")
	}
	for _, limitation := range cost.Limitations {
		printf(w, "  cost note: %s\n", limitation)
	}
	printf(w, "labels: cases_with_adjudication=%d cases_with_disagreement=%d missing_rationale=%d\n",
		summary.CasesWithAdjudication, summary.CasesWithDisagreement, summary.MissingRationale)
	for _, limitation := range report.Limitations {
		printf(w, "note: %s\n", limitation)
	}
}

func formatEngineStatuses(statuses map[string]string) string {
	engines := make([]string, 0, len(statuses))
	for eng := range statuses {
		engines = append(engines, eng)
	}
	sort.Strings(engines)
	parts := make([]string, 0, len(engines))
	for _, eng := range engines {
		parts = append(parts, fmt.Sprintf("%s=%s", eng, statuses[eng]))
	}
	return strings.Join(parts, ", ")
}

func runPilotCompareArgs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pilot compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		printf(stderr, "diffotter: pilot compare requires at least one ledger path\n")
		return 2
	}
	return runPilotCompare(fs.Args(), *format, stdout, stderr)
}

// runPilotAnnotate records an operator-documented input difference on one
// ledger row without changing the result or adjudication fields.
func runPilotAnnotate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pilot annotate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ledgerPath := fs.String("ledger", "", "")
	caseID := fs.String("case", "", "")
	engineName := fs.String("engine", "", "")
	difference := fs.String("input-difference", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if strings.TrimSpace(*ledgerPath) == "" || strings.TrimSpace(*caseID) == "" || strings.TrimSpace(*engineName) == "" || strings.TrimSpace(*difference) == "" {
		printf(stderr, "diffotter: pilot annotate requires --ledger, --case, --engine, and --input-difference\n")
		return 2
	}
	rows, err := readLedger(*ledgerPath)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	index := -1
	for i := range rows {
		if rows[i].CaseID == *caseID && rows[i].Engine == *engineName {
			index = i
			break
		}
	}
	if index < 0 {
		printf(stderr, "diffotter: no ledger row for case %q engine %q\n", *caseID, *engineName)
		return 1
	}
	rows[index].EngineInput.InputDifference = *difference
	if err := writeLedger(*ledgerPath, rows); err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	printf(stdout, "updated %s/%s input difference\n", *caseID, *engineName)
	return 0
}
