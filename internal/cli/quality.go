package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/quality"
)

func printQualityUsage(w io.Writer) {
	write(w,
		"Usage: diffotter quality report [--format text|json] [--output <path>] [--gate]",
		"                               [--corpus <dir>] [--measure-latency]",
		"",
		"Run the offline synthetic review-quality corpus and calibration report.",
		"Executes the deterministic engine over embedded synthetic fixtures and",
		"measures precision, recall, duplicate suppression, labeling and citation",
		"accuracy, no-actionable rate, unsupported-language handling, and",
		"incomplete-reporting honesty. No model, provider or network is used;",
		"token cost is explicitly unknown.",
		"",
		"Options:",
		"  --format text|json   Output format (default text)",
		"  --output <path>      Write report to a file instead of stdout",
		"  --gate               Exit 1 when any regression gate fails",
		"  --corpus <dir>       Load a custom corpus directory (default: embedded)",
		"  --measure-latency    Attach non-deterministic wall-clock measurements",
		"",
		"Exit codes: 0 gates pass (or --gate not set), 1 gate failure with --gate,",
		"2 invalid input, corpus, or report.",
	)
}

func runQuality(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("quality", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printQualityUsage(stderr) }

	format := fs.String("format", "text", "")
	output := fs.String("output", "", "")
	gate := fs.Bool("gate", false, "")
	corpusDir := fs.String("corpus", "", "")
	measureLatency := fs.Bool("measure-latency", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	// Subcommand dispatch.
	rest := fs.Args()
	if len(rest) == 0 {
		printQualityUsage(stderr)
		return 2
	}
	switch rest[0] {
	case "report":
		return runQualityReport(rest[1:], *format, *output, *gate, *corpusDir, *measureLatency, stdout, stderr)
	case "help":
		printQualityUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter quality: unknown subcommand %q (want report)\n", rest[0])
		printQualityUsage(stderr)
		return 2
	}
}

func runQualityReport(args []string, format, output string, gate bool, corpusDir string, measureLatency bool, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("quality report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printQualityUsage(stderr) }
	formatFlag := fs.String("format", format, "")
	outputFlag := fs.String("output", output, "")
	gateFlag := fs.Bool("gate", gate, "")
	corpusFlag := fs.String("corpus", corpusDir, "")
	measureFlag := fs.Bool("measure-latency", measureLatency, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter quality report: unexpected arguments %v\n", fs.Args())
		return 2
	}

	// Load the corpus.
	var corpus *quality.Corpus
	var err error
	if strings.TrimSpace(*corpusFlag) != "" {
		corpus, err = quality.LoadFile(*corpusFlag)
	} else {
		corpus, err = quality.LoadEmbedded()
	}
	if err != nil {
		printf(stderr, "diffotter quality: corpus error: %v\n", err)
		return 2
	}

	// Generate the report.
	report, err := quality.GenerateReport(context.Background(), corpus, *measureFlag)
	if err != nil {
		printf(stderr, "diffotter quality: report error: %v\n", err)
		return 2
	}

	// Format output.
	var buf strings.Builder
	switch strings.ToLower(strings.TrimSpace(*formatFlag)) {
	case "json":
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			printf(stderr, "diffotter quality: encode report: %v\n", err)
			return 2
		}
		buf.Write(data)
		buf.WriteByte('\n')
	case "text":
		writeQualityText(&buf, report)
	default:
		printf(stderr, "diffotter quality: unsupported format %q (want text or json)\n", *formatFlag)
		return 2
	}

	// Write output.
	if strings.TrimSpace(*outputFlag) != "" {
		if err := os.WriteFile(*outputFlag, []byte(buf.String()), 0o644); err != nil {
			printf(stderr, "diffotter quality: write output: %v\n", err)
			return 2
		}
		printf(stderr, "diffotter quality: report written to %s\n", *outputFlag)
	} else {
		if _, err := io.WriteString(stdout, buf.String()); err != nil {
			printf(stderr, "diffotter quality: write stdout: %v\n", err)
			return 1
		}
	}

	// Gate exit code.
	if *gateFlag && !report.Summary.AllGatesPass {
		printf(stderr, "diffotter quality: %d gate(s) failed\n", report.Summary.GatesFailed)
		return 1
	}
	return 0
}

// writeQualityText renders the human-readable text summary.
func writeQualityText(buf *strings.Builder, r *quality.Report) {
	fmt.Fprintf(buf, "DiffOtter Quality Calibration Report\n")
	fmt.Fprintf(buf, "=====================================\n\n")
	fmt.Fprintf(buf, "Corpus: %s\n", r.CorpusName)
	fmt.Fprintf(buf, "Digest: %s\n", r.CorpusDigest)
	fmt.Fprintf(buf, "Source: %s\n", r.CorpusSource)
	fmt.Fprintf(buf, "Cases:  %d total, %d passed, %d failed\n\n",
		r.Summary.TotalCases, r.Summary.PassedCases, r.Summary.FailedCases)

	fmt.Fprintf(buf, "Metrics\n")
	fmt.Fprintf(buf, "-------\n")
	fmt.Fprintf(buf, "  Precision:          %.4f (%d/%d)\n",
		r.Metrics.Precision, r.Metrics.PrecisionNumerator, r.Metrics.PrecisionDenominator)
	fmt.Fprintf(buf, "  False positives:    %d\n", r.Metrics.FalsePositives)
	fmt.Fprintf(buf, "  Recall:             %.4f (%d/%d)\n",
		r.Metrics.Recall, r.Metrics.RecallNumerator, r.Metrics.RecallDenominator)
	fmt.Fprintf(buf, "  Duplicate findings: %d\n", r.Metrics.DuplicateFindings)
	fmt.Fprintf(buf, "  Severity accuracy:  %.4f (%d/%d)\n",
		r.Metrics.SeverityAccuracy, r.Metrics.SeverityAccuracyNumerator, r.Metrics.SeverityAccuracyDenominator)
	fmt.Fprintf(buf, "  Category accuracy:  %.4f (%d/%d)\n",
		r.Metrics.CategoryAccuracy, r.Metrics.CategoryAccuracyNumerator, r.Metrics.CategoryAccuracyDenominator)
	fmt.Fprintf(buf, "  Citation accuracy:  %.4f (%d/%d)\n",
		r.Metrics.CitationAccuracy, r.Metrics.CitationNumerator, r.Metrics.CitationDenominator)
	fmt.Fprintf(buf, "  No-actionable:      %d cases, %d violations\n",
		r.Metrics.NoActionableCases, r.Metrics.NoActionableViolations)
	fmt.Fprintf(buf, "  Unsupported:        %d cases, %d not_analysed\n",
		r.Metrics.UnsupportedCases, r.Metrics.UnsupportedNotAnalysed)
	fmt.Fprintf(buf, "  Incomplete:         %d cases, %d never-clean\n",
		r.Metrics.IncompleteCases, r.Metrics.IncompleteNeverClean)
	fmt.Fprintf(buf, "  Prompt checks:      %d/%d passed\n",
		r.Metrics.PromptChecksPassed, r.Metrics.PromptChecksTotal)
	if r.Metrics.TokenCostKnown {
		fmt.Fprintf(buf, "  Token cost:         known\n")
	} else {
		fmt.Fprintf(buf, "  Token cost:         unknown (%s)\n", r.Metrics.TokenUnknownReason)
	}
	fmt.Fprintf(buf, "\n")

	fmt.Fprintf(buf, "Gates\n")
	fmt.Fprintf(buf, "-----\n")
	for _, g := range r.Gates {
		status := "PASS"
		if !g.Passed {
			status = "FAIL"
		}
		fmt.Fprintf(buf, "  [%s] %-28s threshold=%-24s actual=%s\n",
			status, g.ID, g.Threshold, g.Actual)
		if g.Details != "" {
			fmt.Fprintf(buf, "         %s\n", g.Details)
		}
	}
	fmt.Fprintf(buf, "\n")

	fmt.Fprintf(buf, "Cases\n")
	fmt.Fprintf(buf, "-----\n")
	for _, c := range r.Cases {
		fmt.Fprintf(buf, "  %-28s [%s] %s state=%s verdict=%s matched=%d",
			c.ID, c.Kind, c.Status, c.State, c.Verdict, c.Matched)
		if len(c.Missed) > 0 {
			fmt.Fprintf(buf, " missed=%d", len(c.Missed))
		}
		if len(c.Unexpected) > 0 {
			fmt.Fprintf(buf, " unexpected=%d", len(c.Unexpected))
		}
		if len(c.CitationErrors) > 0 {
			fmt.Fprintf(buf, " citationErrors=%d", len(c.CitationErrors))
		}
		if len(c.NotAnalysed) > 0 {
			fmt.Fprintf(buf, " notAnalysed=%s", strings.Join(c.NotAnalysed, ","))
		}
		fmt.Fprintf(buf, "\n")
		for _, d := range c.Differences {
			fmt.Fprintf(buf, "    ! %s\n", d)
		}
	}
	fmt.Fprintf(buf, "\n")

	fmt.Fprintf(buf, "Summary: %d/%d gates passed, allGatesPass=%t\n",
		r.Summary.GatesPassed, r.Summary.GatesTotal, r.Summary.AllGatesPass)
	if r.Measured != nil {
		fmt.Fprintf(buf, "Measured (non-deterministic): total=%dms\n", r.Measured.TotalLatencyMs)
	}
}
