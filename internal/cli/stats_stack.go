package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"sort"
	"strings"
)

func printStatsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter stats [--demo | --api-url <url>] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--project <id>] [--format text|json]",
		"",
		"Show review completion health, spend/token usage, open vs fixed findings, and noisy rule alerts.",
	)
}

func runStats(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var from, to, project, format string
	var demo bool
	fs.StringVar(&from, "from", "", "")
	fs.StringVar(&to, "to", "", "")
	fs.StringVar(&project, "project", "", "")
	fs.StringVar(&format, "format", "text", "")
	fs.BoolVar(&demo, "demo", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if format != "text" && format != "json" {
		write(stderr, "diffotter: --format must be text or json")
		return 2
	}
	if c.jsonOut {
		format = "json"
	}

	if demo {
		sample := map[string]any{
			"source": "demo",
			"health": map[string]any{
				"total": 8, "completed": 5, "completedClean": 3, "needsAttention": 2,
				"incomplete": 1, "failed": 1, "pending": 1, "completionRate": 71.4,
				"topCauses": []map[string]any{
					{"cause": "provider timeout", "count": 1, "action": "Add a faster fallback provider in Settings -> AI providers."},
				},
			},
			"usage": map[string]any{
				"totalCostUsd": 0.142, "totalCalls": 21, "unknownPriceCalls": 2,
				"totalInputTokens": 318000, "totalCachedTokens": 102000, "totalOutputTokens": 54200,
			},
			"findings": map[string]any{"open": 7, "fixed": 2, "noisyRuleAlerts": 1},
		}
		if format == "json" {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(sample)
			return 0
		}
		renderStatsText(stdout, "demo", 71.4, 5, 1, 1, 0.142, 21, 2, 7, 2, 1)
		return 0
	}

	api, err := c.connect()
	if err != nil {
		return remoteError(stderr, "stats", err)
	}
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	if project != "" {
		q.Set("project", project)
	}
	var health map[string]any
	var usage map[string]any
	if err := api.getJSON("/v1/workspace/completion-health", q, &health); err != nil {
		return remoteError(stderr, "stats health", err)
	}
	if err := api.getJSON("/v1/usage/summary", q, &usage); err != nil {
		return remoteError(stderr, "stats usage", err)
	}
	var overview struct {
		NoisyRuleAlerts int `json:"noisyRuleAlerts"`
		PRs             []struct {
			OpenFindings int `json:"openFindings"`
			FixedOnWay   int `json:"fixedOnWay"`
		} `json:"prs"`
	}
	var openF, fixedF, noisy int
	var hasFindings bool
	if err := api.getJSON("/v1/overview", q, &overview); err == nil {
		hasFindings = true
		noisy = overview.NoisyRuleAlerts
		for _, pr := range overview.PRs {
			openF += pr.OpenFindings
			fixedF += pr.FixedOnWay
		}
	}
	combined := map[string]any{"health": health, "usage": usage}
	if hasFindings {
		combined["findings"] = map[string]any{
			"open":            openF,
			"fixed":           fixedF,
			"noisyRuleAlerts": noisy,
		}
	}
	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(combined)
		return 0
	}
	rate, _ := health["completionRate"].(float64)
	comp, _ := health["completed"].(float64)
	inc, _ := health["incomplete"].(float64)
	fail, _ := health["failed"].(float64)
	cost, _ := usage["totalCostUsd"].(float64)
	calls, _ := usage["totalCalls"].(float64)
	unpriced, _ := usage["unknownPriceCalls"].(float64)
	renderStatsText(stdout, api.base, rate, int(comp), int(inc), int(fail), cost, int(calls), int(unpriced), openF, fixedF, noisy)
	return 0
}

func renderStatsText(w io.Writer, source string, rate float64, comp, inc, fail int, cost float64, calls, unpriced, openF, fixedF, noisy int) {
	barLen := int(rate / 5)
	if barLen < 0 {
		barLen = 0
	}
	if barLen > 20 {
		barLen = 20
	}
	bar := strings.Repeat("#", barLen) + strings.Repeat("-", 20-barLen)
	printf(w, "DiffOtter Stats (%s)\n", source)
	printf(w, "  Completion : [%s] %.1f%% (%d completed, %d incomplete, %d failed)\n", bar, rate, comp, inc, fail)
	printf(w, "  Usage      : $%.4f across %d calls (%d unpriced)\n", cost, calls, unpriced)
	if openF > 0 || fixedF > 0 || noisy > 0 {
		printf(w, "  Findings   : %d open, %d fixed on push, %d noisy rule alert(s)\n", openF, fixedF, noisy)
	}
}

func printStackUsage(w io.Writer) {
	write(w,
		"Usage: diffotter stack [--base <ref>] [--format text|json]",
		"",
		"Detect local Git branch stacks rooted at --base (default: main or origin/main).",
	)
}

type localStackEntry struct {
	Branch string `json:"branch"`
	Parent string `json:"parent"`
	Ahead  int    `json:"ahead"`
}

func detectLocalBranchStack(baseRef string) ([]localStackEntry, error) {
	if baseRef == "" {
		if err := exec.Command("git", "rev-parse", "--verify", "main").Run(); err == nil {
			baseRef = "main"
		} else {
			baseRef = "HEAD~1"
		}
	}
	out, err := exec.Command("git", "for-each-ref", "--format=%(refname:short)", "refs/heads/").Output()
	if err != nil {
		return nil, err
	}
	branches := strings.Fields(string(out))
	var entries []localStackEntry
	for _, br := range branches {
		if br == baseRef {
			continue
		}
		cntOut, err := exec.Command("git", "rev-list", "--count", baseRef+".."+br).Output()
		if err != nil {
			continue
		}
		var ahead int
		_, _ = fmt.Sscanf(strings.TrimSpace(string(cntOut)), "%d", &ahead)
		if ahead > 0 {
			entries = append(entries, localStackEntry{Branch: br, Parent: baseRef, Ahead: ahead})
		}
	}
	for i := range entries {
		bestParent := baseRef
		bestAhead := 0
		for j := range entries {
			if i == j || entries[j].Ahead >= entries[i].Ahead {
				continue
			}
			if err := exec.Command("git", "merge-base", "--is-ancestor", entries[j].Branch, entries[i].Branch).Run(); err == nil {
				if entries[j].Ahead > bestAhead {
					bestAhead = entries[j].Ahead
					bestParent = entries[j].Branch
				}
			}
		}
		entries[i].Parent = bestParent
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Ahead != entries[j].Ahead {
			return entries[i].Ahead < entries[j].Ahead
		}
		return entries[i].Branch < entries[j].Branch
	})
	return entries, nil
}

func runStack(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("stack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var baseRef, format string
	fs.StringVar(&baseRef, "base", "", "")
	fs.StringVar(&format, "format", "text", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	entries, err := detectLocalBranchStack(baseRef)
	if err != nil {
		printf(stderr, "diffotter: stack: %v\n", err)
		return 1
	}
	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"stack": entries, "count": len(entries)})
		return 0
	}
	if len(entries) == 0 {
		write(stdout, "No stacked branches ahead of base.")
		return 0
	}
	for i, e := range entries {
		printf(stdout, "%d. %s (base=%s, +%d commits)\n", i+1, e.Branch, e.Parent, e.Ahead)
	}
	return 0
}
