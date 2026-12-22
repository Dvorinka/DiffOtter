package pilot

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

type findingKey struct {
	Severity  string
	Category  string
	Path      string
	Side      string
	StartLine int
	EndLine   int
	Message   string
}

func (k findingKey) anchor() string {
	return strings.Join([]string{
		k.Severity, k.Category, k.Path, k.Side,
		fmt.Sprintf("%d", k.StartLine), fmt.Sprintf("%d", k.EndLine),
	}, "\x00")
}

func (k findingKey) full() string {
	return k.anchor() + "\x00" + k.Message
}

type findingRef struct {
	Severity  string
	Category  string
	Path      string
	Side      string
	StartLine int
	EndLine   int
	Message   string
}

func normalizeFindingKey(ref findingRef) findingKey {
	side := ref.Side
	if side == "" {
		side = string(review.SideNew)
	}
	end := ref.EndLine
	if end == 0 {
		end = ref.StartLine
	}
	return findingKey{
		Severity: ref.Severity, Category: ref.Category, Path: ref.Path,
		Side: side, StartLine: ref.StartLine, EndLine: end, Message: ref.Message,
	}
}

func anchorIssue(ref findingRef) string {
	if strings.TrimSpace(ref.Path) == "" {
		return "finding has no path anchor"
	}
	if ref.StartLine <= 0 {
		return fmt.Sprintf("finding anchor has start line %d", ref.StartLine)
	}
	end := ref.EndLine
	if end == 0 {
		end = ref.StartLine
	}
	if end < ref.StartLine {
		return fmt.Sprintf("finding anchor end line %d precedes start line %d", ref.EndLine, ref.StartLine)
	}
	return ""
}

type engineFindings struct {
	matchedFull      map[string]findingKey
	matchedAnchor    map[string][]findingKey
	missedFull       map[string]findingKey
	missedAnchor     map[string][]findingKey
	unexpectedFull   map[string]findingKey
	unexpectedAnchor map[string][]findingKey
}

func newEngineFindings() *engineFindings {
	return &engineFindings{
		matchedFull:      map[string]findingKey{},
		matchedAnchor:    map[string][]findingKey{},
		missedFull:       map[string]findingKey{},
		missedAnchor:     map[string][]findingKey{},
		unexpectedFull:   map[string]findingKey{},
		unexpectedAnchor: map[string][]findingKey{},
	}
}

func (ef *engineFindings) add(key findingKey, bucket string) {
	switch bucket {
	case "matched":
		if _, exists := ef.matchedFull[key.full()]; exists {
			return
		}
		ef.matchedFull[key.full()] = key
		ef.matchedAnchor[key.anchor()] = appendUniqueFinding(ef.matchedAnchor[key.anchor()], key)
	case "missed":
		if _, exists := ef.missedFull[key.full()]; exists {
			return
		}
		ef.missedFull[key.full()] = key
		ef.missedAnchor[key.anchor()] = appendUniqueFinding(ef.missedAnchor[key.anchor()], key)
	case "unexpected":
		if _, exists := ef.unexpectedFull[key.full()]; exists {
			return
		}
		ef.unexpectedFull[key.full()] = key
		ef.unexpectedAnchor[key.anchor()] = appendUniqueFinding(ef.unexpectedAnchor[key.anchor()], key)
	}
}

func appendUniqueFinding(existing []findingKey, key findingKey) []findingKey {
	for _, item := range existing {
		if item.full() == key.full() {
			return existing
		}
	}
	return append(existing, key)
}

func (ef *engineFindings) status(key findingKey) string {
	if _, ok := ef.matchedFull[key.full()]; ok {
		return StatusMatchedExact
	}
	for _, matched := range ef.matchedAnchor[key.anchor()] {
		if matched.full() != key.full() {
			return StatusMatchedVariant
		}
	}
	if _, ok := ef.missedFull[key.full()]; ok {
		return StatusMissed
	}
	for _, missed := range ef.missedAnchor[key.anchor()] {
		if missed.full() != key.full() {
			return StatusMissedOtherMessage
		}
	}
	if _, ok := ef.unexpectedFull[key.full()]; ok {
		return StatusUnexpected
	}
	for _, unexpected := range ef.unexpectedAnchor[key.anchor()] {
		if unexpected.full() != key.full() {
			return StatusUnexpectedOtherMessage
		}
	}
	return StatusAbsent
}

func rowScorable(row Row) (bool, string) {
	if row.Result.State != string(review.StateCompleted) {
		return false, "result state " + row.Result.State
	}
	if row.Ops.Status == "error" || strings.TrimSpace(row.Ops.Error) != "" {
		return false, "ops error"
	}
	if row.Result.Verdict != string(review.VerdictClean) && row.Result.Verdict != string(review.VerdictNeedsAttention) {
		return false, "verdict " + row.Result.Verdict
	}
	return true, ""
}

func compareInput(rows []Row) CompareInputStatus {
	values := func(selector func(Row) string) map[string]struct{} {
		set := make(map[string]struct{})
		for _, row := range rows {
			set[selector(row)] = struct{}{}
		}
		return set
	}
	fields := []struct {
		name string
		get  func(Row) string
	}{
		{"repo", func(row Row) string { return row.Case.Repo }},
		{"base", func(row Row) string { return row.Case.Base }},
		{"head", func(row Row) string { return row.Case.Head }},
		{"patchDigest", func(row Row) string { return row.Case.PatchDigest }},
		{"mode", func(row Row) string { return row.Case.Mode }},
	}
	input := CompareInputStatus{Status: "matched"}
	for _, field := range fields {
		set := values(field.get)
		if len(set) > 1 {
			distinct := sortedKeys(set)
			input.Differences = append(input.Differences, fmt.Sprintf("%s differs: %s", field.name, strings.Join(distinct, " | ")))
		}
	}
	for _, row := range rows {
		if strings.TrimSpace(row.EngineInput.InputDifference) != "" {
			input.Documented = true
			break
		}
	}
	switch {
	case len(input.Differences) == 0:
		input.Status = "matched"
	case input.Documented:
		input.Status = "documented_difference"
	default:
		input.Status = "mismatch"
	}
	return input
}

func collectCaseLabels(rows []Row) CompareLabels {
	labels := CompareLabels{MissingRationale: make([]string, 0, 2)}
	seen := make(map[string]struct{})
	for _, row := range rows {
		hasLabels := strings.TrimSpace(row.Decision.AdjudicatedSeverity) != "" ||
			strings.TrimSpace(row.Decision.Rationale) != "" ||
			strings.TrimSpace(row.Decision.Disagreement) != ""
		if hasLabels {
			labels.EnginesWithLabels++
		}
		if strings.TrimSpace(row.Decision.Disagreement) != "" {
			labels.Disagreement = true
		}
		if hasLabels && strings.TrimSpace(row.Decision.AdjudicatedSeverity) != "" && strings.TrimSpace(row.Decision.Rationale) == "" {
			key := row.CaseID + "/" + row.Engine
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			labels.MissingRationale = append(labels.MissingRationale, key)
		}
	}
	sort.Strings(labels.MissingRationale)
	return labels
}

func caseEvidenceIssues(rows []Row, scorable map[string]bool) []CompareEvidenceIssue {
	issues := make([]CompareEvidenceIssue, 0)
	for _, row := range rows {
		if !scorable[row.Engine] {
			continue
		}
		if row.Result.State == string(review.StateCompleted) && len(row.Result.IncompleteReasons) > 0 {
			issues = append(issues, CompareEvidenceIssue{
				Engine: row.Engine, Kind: "inconsistent_state",
				Detail: "completed run has incomplete reasons: " + strings.Join(row.Result.IncompleteReasons, "; "),
			})
		}
		if row.Result.State == string(review.StateCompleted) && row.Cost.Basis == "provider" && len(row.Result.Skipped) > 0 {
			paths := make([]string, 0, len(row.Result.Skipped))
			for _, skipped := range row.Result.Skipped {
				paths = append(paths, skipped.Path)
			}
			issues = append(issues, CompareEvidenceIssue{
				Engine: row.Engine, Kind: "provider_coverage_gap",
				Detail: fmt.Sprintf("completed provider run skipped %d file(s): %s", len(paths), strings.Join(paths, ", ")),
			})
		}
		for _, f := range row.Decision.MatchedFindings {
			ref := findingRef{Severity: f.Severity, Category: f.Category, Path: f.Path, Side: f.Side, StartLine: f.StartLine, EndLine: f.EndLine, Message: f.Message}
			if detail := anchorIssue(ref); detail != "" {
				issues = append(issues, CompareEvidenceIssue{Engine: row.Engine, Kind: "missing_anchor", Detail: detail})
			}
		}
		for _, f := range row.Decision.Unexpected {
			ref := findingRef{Severity: f.Severity, Category: f.Category, Message: f.Message}
			if len(f.Evidence) > 0 {
				ev := f.Evidence[0]
				ref.Path, ref.Side, ref.StartLine, ref.EndLine = ev.Path, string(ev.Side), ev.StartLine, ev.EndLine
			}
			if detail := anchorIssue(ref); detail != "" {
				issues = append(issues, CompareEvidenceIssue{Engine: row.Engine, Kind: "missing_anchor", Detail: detail})
			}
		}
		for _, f := range row.Decision.Missed {
			if detail := anchorIssue(findingRef(f)); detail != "" {
				issues = append(issues, CompareEvidenceIssue{Engine: row.Engine, Kind: "invalid_expected_anchor", Detail: detail})
			}
		}
	}
	return issues
}

func classifyFindings(rows []Row, scorable map[string]bool, engines []string) CompareFindings {
	rowsByEngine := make(map[string]Row, len(engines))
	for _, row := range rows {
		rowsByEngine[row.Engine] = row
	}
	findings := make(map[string]*engineFindings, len(engines))
	for _, engine := range engines {
		if !scorable[engine] {
			continue
		}
		row := rowsByEngine[engine]
		ef := newEngineFindings()
		for _, f := range row.Decision.MatchedFindings {
			ef.add(normalizeFindingKey(findingRef{Severity: f.Severity, Category: f.Category, Path: f.Path, Side: f.Side, StartLine: f.StartLine, EndLine: f.EndLine, Message: f.Message}), "matched")
		}
		for _, f := range row.Decision.Missed {
			ef.add(normalizeFindingKey(findingRef(f)), "missed")
		}
		for _, f := range row.Decision.Unexpected {
			ref := findingRef{Severity: f.Severity, Category: f.Category, Message: f.Message}
			if len(f.Evidence) > 0 {
				ev := f.Evidence[0]
				ref.Path, ref.Side, ref.StartLine, ref.EndLine = ev.Path, string(ev.Side), ev.StartLine, ev.EndLine
			}
			ef.add(normalizeFindingKey(ref), "unexpected")
		}
		findings[engine] = ef
	}

	universe := make(map[string]findingKey)
	scorableCount := 0
	for _, engine := range engines {
		if !scorable[engine] {
			continue
		}
		scorableCount++
		ef := findings[engine]
		for _, k := range ef.matchedFull {
			universe[k.full()] = k
		}
		for _, k := range ef.missedFull {
			universe[k.full()] = k
		}
		for _, k := range ef.unexpectedFull {
			universe[k.full()] = k
		}
	}

	result := CompareFindings{}
	entries := make([]CompareFindingEntry, 0, len(universe))
	for _, key := range universe {
		statuses := make(map[string]string, len(engines))
		matchedCount := 0
		allExact, allMissed, allUnexpected := true, true, true
		for _, engine := range engines {
			status := StatusNotScored
			if scorable[engine] {
				status = findings[engine].status(key)
				if status == StatusMatchedExact || status == StatusMatchedVariant {
					matchedCount++
					if status != StatusMatchedExact {
						allExact = false
					}
				} else {
					allExact = false
				}
				if status != StatusMissed && status != StatusMissedOtherMessage {
					allMissed = false
				}
				if status != StatusUnexpected && status != StatusUnexpectedOtherMessage {
					allUnexpected = false
				}
			}
			statuses[engine] = status
		}
		bucket := BucketMixed
		switch {
		case matchedCount > 0 && matchedCount == scorableCount:
			if allExact {
				bucket = BucketMatchedAllExact
			} else {
				bucket = BucketMatchedAllVariant
			}
		case matchedCount > 0:
			bucket = BucketMatchedSome
		case matchedCount == 0 && allMissed:
			bucket = BucketMissedAll
		case matchedCount == 0 && allUnexpected:
			bucket = BucketUnexpectedAll
		}
		messageSet := map[string]struct{}{key.Message: {}}
		for _, engine := range engines {
			if !scorable[engine] {
				continue
			}
			ef := findings[engine]
			for _, candidate := range append(append(append([]findingKey{}, ef.matchedAnchor[key.anchor()]...), ef.missedAnchor[key.anchor()]...), ef.unexpectedAnchor[key.anchor()]...) {
				messageSet[candidate.Message] = struct{}{}
			}
		}
		entries = append(entries, CompareFindingEntry{
			Bucket: bucket, Severity: key.Severity, Category: key.Category, Path: key.Path,
			Side: key.Side, StartLine: key.StartLine, EndLine: key.EndLine,
			Message: key.Message, Messages: sortedKeys(messageSet), Engines: statuses,
		})
	}

	entries = mergeVariantGroups(entries)
	for _, entry := range entries {
		switch entry.Bucket {
		case BucketMatchedAllExact:
			result.MatchedAllExact++
		case BucketMatchedAllVariant:
			result.MatchedAllAnchorVariant++
		case BucketMatchedSome:
			result.MatchedSome++
		case BucketMissedAll:
			result.MissedAll++
		case BucketUnexpectedAll:
			result.UnexpectedAll++
		case BucketMixed:
			result.Mixed++
		}
	}
	result.Groups = len(entries)
	result.Entries = entries
	return result
}

func entryAnchorKey(e CompareFindingEntry) string {
	return strings.Join([]string{
		e.Severity, e.Category, e.Path, e.Side,
		fmt.Sprintf("%d", e.StartLine), fmt.Sprintf("%d", e.EndLine),
	}, "\x00")
}

func mergeVariantGroups(entries []CompareFindingEntry) []CompareFindingEntry {
	variantByAnchor := make(map[string][]int)
	for i, e := range entries {
		if e.Bucket == BucketMatchedAllVariant {
			variantByAnchor[entryAnchorKey(e)] = append(variantByAnchor[entryAnchorKey(e)], i)
		}
	}
	used := make([]bool, len(entries))
	merged := make([]CompareFindingEntry, 0, len(entries))
	for i, e := range entries {
		if used[i] {
			continue
		}
		if e.Bucket != BucketMatchedAllVariant {
			merged = append(merged, e)
			continue
		}
		indices := variantByAnchor[entryAnchorKey(e)]
		used[i] = true
		base := e
		msgSet := map[string]struct{}{}
		for _, m := range base.Messages {
			msgSet[m] = struct{}{}
		}
		statuses := make(map[string]string, len(base.Engines))
		for k, v := range base.Engines {
			statuses[k] = v
		}
		for _, idx := range indices {
			if idx == i {
				continue
			}
			used[idx] = true
			for _, m := range entries[idx].Messages {
				msgSet[m] = struct{}{}
			}
			for eng, st := range entries[idx].Engines {
				if st == StatusMatchedExact || st == StatusMatchedVariant {
					statuses[eng] = StatusMatchedVariant
				}
			}
		}
		base.Messages = sortedKeys(msgSet)
		base.Engines = statuses
		merged = append(merged, base)
	}
	sort.Slice(merged, func(i, j int) bool {
		a, b := merged[i], merged[j]
		if a.Bucket != b.Bucket {
			return a.Bucket < b.Bucket
		}
		if a.Severity != b.Severity {
			return a.Severity < b.Severity
		}
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.Message < b.Message
	})
	return merged
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// CompareRows compares deduplicated ledger rows across engines.
func CompareRows(rows []Row, ledgerNames []string, duplicateRows int) CompareReport {
	engines := make(map[string]struct{})
	byCase := make(map[string][]Row)
	order := make([]string, 0, 64)
	for _, row := range rows {
		engines[row.Engine] = struct{}{}
		if _, ok := byCase[row.CaseID]; !ok {
			order = append(order, row.CaseID)
		}
		byCase[row.CaseID] = append(byCase[row.CaseID], row)
	}
	sort.Strings(order)
	cases := make([]CompareCase, 0, len(order))
	for _, caseID := range order {
		caseRows := byCase[caseID]
		caseEngines := make([]string, 0, len(caseRows))
		for _, r := range caseRows {
			caseEngines = append(caseEngines, r.Engine)
		}
		sort.Strings(caseEngines)
		scorable := make(map[string]bool, len(caseEngines))
		scorableCount := 0
		reasons := make([]string, 0, 4)
		summaries := make([]CompareEngine, 0, len(caseRows))
		for _, eng := range caseEngines {
			row := caseRows[0]
			for _, cand := range caseRows {
				if cand.Engine == eng {
					row = cand
					break
				}
			}
			ok, reason := rowScorable(row)
			scorable[eng] = ok
			if ok {
				scorableCount++
			} else {
				reasons = append(reasons, eng+": "+reason)
			}
			hasLabels := strings.TrimSpace(row.Decision.AdjudicatedSeverity) != "" ||
				strings.TrimSpace(row.Decision.Rationale) != "" ||
				strings.TrimSpace(row.Decision.Disagreement) != ""
			summaries = append(summaries, CompareEngine{
				Engine: eng, BuildSHA: row.BuildSHA, ResultState: row.Result.State, OpsStatus: row.Ops.Status,
				Scorable: ok, ScoreReason: reason,
				Matched: len(row.Decision.MatchedFindings), Missed: len(row.Decision.Missed), Unexpected: len(row.Decision.Unexpected),
				Cost: row.Cost.Cost, CostKnown: row.Cost.CostKnown, Currency: row.Cost.Currency, Basis: row.Cost.Basis,
				ExecMS: row.Cost.ExecMS, TokenIn: int64(row.Cost.TokenIn), TokenOut: int64(row.Cost.TokenOut),
				PolicyRevision: row.EngineInput.PolicyRevision, PolicySource: row.EngineInput.PolicySource,
				AdjudicatedSeverity: row.Decision.AdjudicatedSeverity, HasLabels: hasLabels,
			})
		}
		input := compareInput(caseRows)
		evidence := caseEvidenceIssues(caseRows, scorable)
		partial := scorableCount < len(caseRows)
		comparable := input.Status != "mismatch" && scorableCount >= 2 && len(evidence) == 0
		if input.Status == "mismatch" {
			reasons = append(reasons, "input mismatch: "+strings.Join(input.Differences, "; ")+" (document with pilot annotate or exclude)")
		}
		if scorableCount < 2 {
			reasons = append(reasons, fmt.Sprintf("need at least two scorable engines, have %d", scorableCount))
		}
		if len(evidence) > 0 {
			reasons = append(reasons, "evidence loss prevents comparison")
		}
		if partial {
			reasons = append(reasons, fmt.Sprintf("%d engine(s) not scored", len(caseRows)-scorableCount))
		}
		findings := CompareFindings{}
		if scorableCount >= 2 {
			findings = classifyFindings(caseRows, scorable, caseEngines)
		}
		cases = append(cases, CompareCase{
			CaseID: caseID, Input: input, Comparable: comparable, Partial: partial,
			Reasons: reasons, Engines: summaries, Findings: findings,
			EvidenceLoss: evidence, Labels: collectCaseLabels(caseRows),
		})
	}
	summary := CompareSummary{Cases: len(cases), DuplicateRows: duplicateRows, Engines: len(engines)}
	for _, c := range cases {
		if c.Comparable {
			summary.ComparableCases++
		} else {
			summary.NotComparableCases++
		}
		if c.Partial {
			summary.PartialCases++
		}
		summary.MatchedAllExact += c.Findings.MatchedAllExact
		summary.MatchedAllAnchorVariant += c.Findings.MatchedAllAnchorVariant
		summary.MatchedSome += c.Findings.MatchedSome
		summary.MissedAll += c.Findings.MissedAll
		summary.UnexpectedAll += c.Findings.UnexpectedAll
		summary.Mixed += c.Findings.Mixed
		summary.EvidenceLossIssues += len(c.EvidenceLoss)
		if c.Labels.EnginesWithLabels > 0 {
			summary.CasesWithAdjudication++
		}
		if c.Labels.Disagreement {
			summary.CasesWithDisagreement++
		}
		summary.MissingRationale += len(c.Labels.MissingRationale)
	}
	return CompareReport{
		SchemaVersion: CompareSchemaVersion,
		Kind:          "pilot-compare",
		Ledgers:       append([]string(nil), ledgerNames...),
		Summary:       summary,
		Cost:          buildCost(cases),
		Cases:         cases,
		Limitations: []string{
			"Engine agreement is not human adjudication; independent labels and disagreement resolution remain a workflow step.",
			"Finding matching uses the ledger key (severity, category, path, side, start/end, message); same anchor with different wording is an anchor variant, and different anchors are separate groups.",
			"Incomplete, failed, and error rows are retained and excluded from scoring; they are not filtered from the dataset.",
			"Cost and latency aggregates use matched-input, fully scorable cases only and exclude unknown costs; see the cost object for exclusions.",
		},
	}
}

func buildCost(cases []CompareCase) CompareCost {
	type aggregate struct {
		engine      string
		included    int
		known       int
		unknown     int
		costSum     float64
		hasCost     bool
		currency    map[string]struct{}
		basis       string
		execMSSum   int64
		tokenInSum  int64
		tokenOutSum int64
	}
	aggs := make(map[string]*aggregate)
	eligible, excluded := 0, 0
	for _, c := range cases {
		if !c.Comparable || c.Input.Status != "matched" || c.Partial {
			excluded++
			continue
		}
		eligible++
		for _, eng := range c.Engines {
			if !eng.Scorable {
				continue
			}
			a := aggs[eng.Engine]
			if a == nil {
				a = &aggregate{engine: eng.Engine, currency: map[string]struct{}{}}
				aggs[eng.Engine] = a
			}
			a.included++
			a.execMSSum += eng.ExecMS
			a.tokenInSum += eng.TokenIn
			a.tokenOutSum += eng.TokenOut
			if eng.Basis != "" {
				if a.basis == "" {
					a.basis = eng.Basis
				} else if a.basis != eng.Basis {
					a.basis = "mixed"
				}
			}
			if eng.Currency != "" {
				a.currency[eng.Currency] = struct{}{}
			}
			if eng.CostKnown && eng.Cost != nil {
				a.known++
				a.costSum += *eng.Cost
				a.hasCost = true
			} else {
				a.unknown++
			}
		}
	}
	names := make([]string, 0, len(aggs))
	for k := range aggs {
		names = append(names, k)
	}
	sort.Strings(names)
	cost := CompareCost{ExcludedCases: excluded, Limitations: make([]string, 0, 3)}
	for _, name := range names {
		a := aggs[name]
		entry := CompareCostAggregate{
			Engine: a.engine, CasesIncluded: a.included, CostKnown: a.known, CostUnknown: a.unknown,
			Basis: a.basis, ExecMSSum: a.execMSSum, TokenInSum: a.tokenInSum, TokenOutSum: a.tokenOutSum,
		}
		if len(a.currency) == 1 {
			for c := range a.currency {
				entry.Currency = c
			}
		} else if len(a.currency) > 1 {
			entry.Currency = "mixed"
		}
		if a.hasCost {
			sum := a.costSum
			avg := a.costSum / float64(a.known)
			entry.CostSum = &sum
			entry.CostAverage = &avg
		}
		if a.included > 0 {
			entry.ExecMSAverage = a.execMSSum / int64(a.included)
		}
		cost.Engines = append(cost.Engines, entry)
	}
	bases := make(map[string]struct{})
	mixedBasis := false
	unknownTotal := 0
	for _, eng := range cost.Engines {
		if eng.Basis == "mixed" {
			mixedBasis = true
			continue
		}
		if eng.Basis != "" {
			bases[eng.Basis] = struct{}{}
		}
		unknownTotal += eng.CostUnknown
	}
	switch {
	case eligible == 0:
		cost.Comparable = false
		cost.Reason = "no matched-input cases with at least two scorable engines"
	case mixedBasis:
		cost.Comparable = false
		cost.Reason = "an engine's cost basis is mixed across eligible cases"
	case len(bases) > 1:
		cost.Comparable = false
		cost.Reason = "engines use different cost bases: " + strings.Join(sortedKeys(bases), " | ")
	case unknownTotal > 0:
		cost.Comparable = false
		cost.Reason = fmt.Sprintf("%d engine-case(s) have unknown cost and are excluded from totals", unknownTotal)
	default:
		cost.Comparable = true
	}
	if len(bases) == 1 && !mixedBasis {
		for b := range bases {
			cost.Basis = b
		}
	} else {
		cost.Basis = "mixed"
	}
	if excluded > 0 {
		cost.Limitations = append(cost.Limitations, fmt.Sprintf("%d case(s) excluded from matched cost/latency totals (input mismatch, documented difference, partial, or not comparable)", excluded))
	}
	if cost.Comparable {
		cost.Limitations = append(cost.Limitations, "aggregates cover matched inputs and fully scorable engines only; unknown costs would have excluded the aggregate")
	}
	return cost
}
