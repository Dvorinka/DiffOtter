package parcelot

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ToolName is the SARIF driver name the bridge normalizes to. Resulting
// finding categories are "sarif:parcelot:<rule>" after sarifingest
// sanitization, and dependency vulnerability rules normalize to
// "dependency:<name>" so the R30-13 posture counts them as dependency
// inputs.
const ToolName = "parcelot"

// MaxNormalizedResults bounds the results emitted into one SARIF document.
// It matches the sarifingest result cap so normalized output always ingests.
const MaxNormalizedResults = 500

// sarifLog is the bounded SARIF 2.1.0 shape the bridge emits. Field order is
// fixed by the struct definitions so output is deterministic.
type sarifLog struct {
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name  string      `json:"name"`
	Rules []sarifRule `json:"rules,omitempty"`
}

type sarifRule struct {
	ID                   string              `json:"id"`
	ShortDescription     *sarifMessage       `json:"shortDescription,omitempty"`
	DefaultConfiguration *sarifDefaultConfig `json:"defaultConfiguration,omitempty"`
}

type sarifDefaultConfig struct {
	Level string `json:"level"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifResult struct {
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level,omitempty"`
	Message   sarifMessage    `json:"message"`
	Locations []sarifLocation `json:"locations,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion          `json:"region,omitempty"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine,omitempty"`
}

// summary is the deterministic JSON summary printed by the CLI
// (--format json) instead of the full SARIF document.
type summary struct {
	SchemaVersion     int      `json:"schemaVersion"`
	Tool              string   `json:"tool"`
	Project           string   `json:"project,omitempty"`
	Findings          int      `json:"findings"`
	Dependencies      int      `json:"dependencies"`
	Vulnerabilities   int      `json:"vulnerabilities"`
	NormalizedResults int      `json:"normalizedResults"`
	Rules             []string `json:"rules"`
	DependencyRules   []string `json:"dependencyRules"`
}

// Normalize converts a parsed export into a bounded SARIF 2.1.0 document
// compatible with sarifingest. Scan findings keep their rule IDs; dependency
// vulnerabilities become results under "dependency:<name>" rules anchored to
// the manifest path when one is recorded. Output is deterministic: rules and
// results are sorted, text is whitespace-collapsed and bounded. More than
// MaxNormalizedResults results is an explicit error, never a silent
// truncation.
func Normalize(exp *Export) ([]byte, error) {
	if exp == nil {
		return nil, errors.New("parcelot export is required")
	}
	if exp.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported parcelot schemaVersion %d (want %d)", exp.SchemaVersion, SchemaVersion)
	}
	type ruleInfo struct {
		title string
		level string
	}
	rules := map[string]ruleInfo{}
	var results []sarifResult
	addResult := func(ruleID, title, severity, message, path string, startLine, endLine int) error {
		if len(results) >= MaxNormalizedResults {
			return fmt.Errorf("parcelot export normalizes to more than %d results (limit %d); narrow the export", MaxNormalizedResults+1, MaxNormalizedResults)
		}
		ruleID = truncateText(strings.TrimSpace(ruleID), MaxRuleIDBytes)
		if ruleID == "" {
			ruleID = "unknown-rule"
		}
		level := sarifLevel(severity)
		msg := normalizeText(firstNonEmpty(message, title))
		if msg == "" {
			msg = "parcelot result for rule " + ruleID
		}
		if _, ok := rules[ruleID]; !ok {
			rules[ruleID] = ruleInfo{title: truncateText(strings.TrimSpace(title), MaxTextBytes), level: level}
		}
		res := sarifResult{RuleID: ruleID, Level: level, Message: sarifMessage{Text: msg}}
		if p := strings.TrimSpace(path); p != "" {
			region := &sarifRegion{StartLine: startLine}
			if startLine <= 0 {
				region = nil
			} else if endLine < startLine {
				region.EndLine = startLine
			} else {
				region.EndLine = endLine
			}
			res.Locations = []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{
				ArtifactLocation: sarifArtifactLocation{URI: truncateText(p, MaxPathBytes)},
				Region:           region,
			}}}
		}
		results = append(results, res)
		return nil
	}
	for _, f := range exp.Findings {
		if err := addResult(f.RuleID, f.Title, f.Severity, f.Message, f.Path, f.StartLine, f.EndLine); err != nil {
			return nil, err
		}
	}
	vulnCount := 0
	for _, d := range exp.Dependencies {
		name := truncateText(strings.TrimSpace(d.Name), MaxRuleIDBytes)
		if name == "" {
			continue
		}
		for _, v := range d.Vulnerabilities {
			vulnCount++
			ruleID := "dependency:" + name
			title := "known vulnerability in dependency " + name
			msg := firstNonEmpty(v.Summary, title)
			if id := strings.TrimSpace(v.ID); id != "" {
				msg = id + ": " + msg
			}
			if ver := strings.TrimSpace(d.Version); ver != "" {
				msg += " (" + name + "@" + ver + ")"
			}
			if err := addResult(ruleID, title, v.Severity, msg, d.ManifestPath, 1, 1); err != nil {
				return nil, err
			}
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.RuleID != b.RuleID {
			return a.RuleID < b.RuleID
		}
		if a.Message.Text != b.Message.Text {
			return a.Message.Text < b.Message.Text
		}
		pa, pb := "", ""
		if len(a.Locations) > 0 {
			pa = a.Locations[0].PhysicalLocation.ArtifactLocation.URI
		}
		if len(b.Locations) > 0 {
			pb = b.Locations[0].PhysicalLocation.ArtifactLocation.URI
		}
		if pa != pb {
			return pa < pb
		}
		la, lb := 0, 0
		if a.Locations[0].PhysicalLocation.Region != nil {
			la = a.Locations[0].PhysicalLocation.Region.StartLine
		}
		if b.Locations[0].PhysicalLocation.Region != nil {
			lb = b.Locations[0].PhysicalLocation.Region.StartLine
		}
		return la < lb
	})
	ruleIDs := make([]string, 0, len(rules))
	for id := range rules {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	sarifRules := make([]sarifRule, 0, len(ruleIDs))
	for _, id := range ruleIDs {
		info := rules[id]
		r := sarifRule{ID: id, DefaultConfiguration: &sarifDefaultConfig{Level: info.level}}
		if info.title != "" {
			r.ShortDescription = &sarifMessage{Text: info.title}
		}
		sarifRules = append(sarifRules, r)
	}
	doc := sarifLog{
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool:    sarifTool{Driver: sarifDriver{Name: ToolName, Rules: sarifRules}},
			Results: results,
		}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal normalized sarif: %w", err)
	}
	return out, nil
}

// Summarize returns the deterministic JSON summary of a parsed export for
// the CLI --format json preview.
func Summarize(exp *Export) ([]byte, error) {
	if exp == nil {
		return nil, errors.New("parcelot export is required")
	}
	ruleSet := map[string]struct{}{}
	depRuleSet := map[string]struct{}{}
	vulns := 0
	for _, f := range exp.Findings {
		ruleSet[strings.TrimSpace(f.RuleID)] = struct{}{}
	}
	for _, d := range exp.Dependencies {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		for range d.Vulnerabilities {
			vulns++
			depRuleSet["dependency:"+name] = struct{}{}
		}
	}
	rules := make([]string, 0, len(ruleSet))
	for r := range ruleSet {
		if r != "" {
			rules = append(rules, r)
		}
	}
	sort.Strings(rules)
	depRules := make([]string, 0, len(depRuleSet))
	for r := range depRuleSet {
		depRules = append(depRules, r)
	}
	sort.Strings(depRules)
	s := summary{
		SchemaVersion:     SchemaVersion,
		Tool:              ToolName,
		Project:           strings.TrimSpace(exp.Project),
		Findings:          len(exp.Findings),
		Dependencies:      len(exp.Dependencies),
		Vulnerabilities:   vulns,
		NormalizedResults: len(exp.Findings) + vulns,
		Rules:             rules,
		DependencyRules:   depRules,
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal parcelot summary: %w", err)
	}
	return append(out, '\n'), nil
}

// sarifLevel maps Parcelot severity vocabulary onto SARIF levels.
func sarifLevel(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error", "critical", "high":
		return "error"
	case "warning", "medium", "moderate":
		return "warning"
	case "info", "note", "low", "none":
		return "note"
	default:
		return "warning"
	}
}

// normalizeText collapses whitespace, strips control characters and bounds
// the result to MaxTextBytes.
func normalizeText(s string) string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r < 0x20 || r == 0x7f
	})
	return truncateText(strings.Join(fields, " "), MaxTextBytes)
}

func truncateText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return s[:maxBytes]
	}
	cut := s[:maxBytes-3]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "..."
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
