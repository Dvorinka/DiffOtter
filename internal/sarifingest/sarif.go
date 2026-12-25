// Package sarifingest parses bounded external SARIF 2.1.0 results and anchors
// them to lines visible in a captured diff. DiffOtter never executes tools or
// commands named in a SARIF file: it only reads untrusted result data.
package sarifingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const (
	// MaxInputBytes bounds a SARIF input document read from disk.
	MaxInputBytes = 4 * 1024 * 1024
	// MaxResults bounds the total results accepted across all runs.
	MaxResults = 500
	// MaxRuns bounds the runs array accepted in one document.
	MaxRuns = 64
	// MaxLocationsPerResult bounds locations inspected for one result.
	MaxLocationsPerResult = 8
	// MaxMessageBytes bounds a normalized finding message.
	MaxMessageBytes = 2000
	// MaxPathBytes bounds a normalized repository-relative path.
	MaxPathBytes = 1024
	// MaxIdentifierBytes bounds a sanitized tool or rule identifier.
	MaxIdentifierBytes = 96
)

// Log is the bounded subset of a SARIF 2.1.0 document DiffOtter reads.
type Log struct {
	Version string `json:"version"`
	Runs    []Run  `json:"runs"`
}

// Run is one SARIF run with its tool metadata and results.
type Run struct {
	Tool    Tool     `json:"tool"`
	Results []Result `json:"results"`
}

// Tool is the driver identity of a SARIF run. Extensions contribute rule
// metadata only; result tool identifiers always carry the driver name.
type Tool struct {
	Driver     Driver   `json:"driver"`
	Extensions []Driver `json:"extensions,omitempty"`
}

// Driver carries a tool name and rule metadata.
type Driver struct {
	Name  string `json:"name"`
	Rules []Rule `json:"rules,omitempty"`
}

// Rule carries a SARIF rule id, description and default level.
type Rule struct {
	ID               string `json:"id"`
	DefaultLevel     string `json:"defaultLevel,omitempty"`
	ShortDescription string `json:"shortDescription,omitempty"`
}

// Result is one SARIF result narrowed to the fields DiffOtter uses.
type Result struct {
	RuleID       string     `json:"ruleId,omitempty"`
	RuleIndex    int        `json:"ruleIndex,omitempty"`
	HasRuleIndex bool       `json:"hasRuleIndex,omitempty"`
	Level        string     `json:"level,omitempty"`
	Message      string     `json:"message,omitempty"`
	Locations    []Location `json:"locations,omitempty"`
}

// Location is a physical file location narrowed to path and region.
type Location struct {
	URI       string `json:"uri,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
}

// Ingested is the result of anchoring external SARIF results to a diff.
type Ingested struct {
	Findings    []review.Finding
	Unanchored  []review.UnanchoredFinding
	ToolNames   []string
	ResultsSeen int
}

// rawLog mirrors the SARIF fields DiffOtter reads. Unknown fields are ignored
// so files from common producers remain readable.
type rawLog struct {
	Version string   `json:"version"`
	Runs    []rawRun `json:"runs"`
}

type rawRun struct {
	Tool    rawTool     `json:"tool"`
	Results []rawResult `json:"results"`
}

type rawTool struct {
	Driver     rawDriver   `json:"driver"`
	Extensions []rawDriver `json:"extensions"`
}

type rawDriver struct {
	Name  string    `json:"name"`
	Rules []rawRule `json:"rules"`
}

type rawRule struct {
	ID                   string `json:"id"`
	DefaultConfiguration *struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
	ShortDescription *rawMessage `json:"shortDescription"`
}

type rawResult struct {
	RuleID string `json:"ruleId"`
	Rule   *struct {
		ID    string `json:"id"`
		Index *int   `json:"index"`
	} `json:"rule"`
	Level     string        `json:"level"`
	Message   rawMessage    `json:"message"`
	Locations []rawLocation `json:"locations"`
}

type rawMessage struct {
	Text     string `json:"text"`
	Markdown string `json:"markdown"`
}

type rawLocation struct {
	PhysicalLocation *struct {
		ArtifactLocation *struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region *struct {
			StartLine int `json:"startLine"`
			EndLine   int `json:"endLine"`
		} `json:"region"`
	} `json:"physicalLocation"`
}

// ReadFile reads a SARIF file within MaxInputBytes.
func ReadFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat sarif input: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("sarif input path is a directory")
	}
	if info.Size() > MaxInputBytes {
		return nil, fmt.Errorf("sarif input is %d bytes (limit %d)", info.Size(), MaxInputBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read sarif input: %w", err)
	}
	if len(data) > MaxInputBytes {
		return nil, fmt.Errorf("sarif input is %d bytes (limit %d)", len(data), MaxInputBytes)
	}
	return data, nil
}

// Parse decodes and bounds a SARIF 2.1.0 document. Malformed JSON, unsupported
// versions and over-limit result/run counts are errors.
func Parse(data []byte) (*Log, error) {
	if len(data) == 0 {
		return nil, errors.New("sarif input is empty")
	}
	if len(data) > MaxInputBytes {
		return nil, fmt.Errorf("sarif input is %d bytes (limit %d)", len(data), MaxInputBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("sarif input is not valid UTF-8")
	}
	var raw rawLog
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("malformed sarif JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("sarif input has trailing data after the JSON document")
	}
	if strings.TrimSpace(raw.Version) != "2.1.0" {
		return nil, fmt.Errorf("unsupported sarif version %q (want 2.1.0)", raw.Version)
	}
	if len(raw.Runs) > MaxRuns {
		return nil, fmt.Errorf("sarif has %d runs (limit %d)", len(raw.Runs), MaxRuns)
	}
	log := &Log{Version: raw.Version, Runs: make([]Run, 0, len(raw.Runs))}
	total := 0
	for ri, rr := range raw.Runs {
		if len(rr.Results) > MaxResults || total+len(rr.Results) > MaxResults {
			return nil, fmt.Errorf("sarif has more than %d results (limit %d)", total+len(rr.Results), MaxResults)
		}
		total += len(rr.Results)
		run := Run{
			Tool:    Tool{Driver: convertDriver(rr.Tool.Driver)},
			Results: make([]Result, 0, len(rr.Results)),
		}
		for _, ext := range rr.Tool.Extensions {
			run.Tool.Extensions = append(run.Tool.Extensions, convertDriver(ext))
		}
		for _, res := range rr.Results {
			converted := Result{
				RuleID:  strings.TrimSpace(res.RuleID),
				Level:   strings.TrimSpace(res.Level),
				Message: firstNonEmpty(res.Message.Text, res.Message.Markdown),
			}
			if res.Rule != nil {
				if converted.RuleID == "" {
					converted.RuleID = strings.TrimSpace(res.Rule.ID)
				}
				if res.Rule.Index != nil {
					converted.RuleIndex = *res.Rule.Index
					converted.HasRuleIndex = true
				}
			}
			for i, loc := range res.Locations {
				if i >= MaxLocationsPerResult {
					break
				}
				var l Location
				if loc.PhysicalLocation != nil {
					if loc.PhysicalLocation.ArtifactLocation != nil {
						l.URI = loc.PhysicalLocation.ArtifactLocation.URI
					}
					if loc.PhysicalLocation.Region != nil {
						l.StartLine = loc.PhysicalLocation.Region.StartLine
						l.EndLine = loc.PhysicalLocation.Region.EndLine
					}
				}
				converted.Locations = append(converted.Locations, l)
			}
			run.Results = append(run.Results, converted)
		}
		log.Runs = append(log.Runs, run)
		_ = ri
	}
	return log, nil
}

func convertDriver(d rawDriver) Driver {
	out := Driver{Name: strings.TrimSpace(d.Name), Rules: make([]Rule, 0, len(d.Rules))}
	for _, r := range d.Rules {
		conv := Rule{ID: strings.TrimSpace(r.ID)}
		if r.DefaultConfiguration != nil {
			conv.DefaultLevel = strings.TrimSpace(r.DefaultConfiguration.Level)
		}
		if r.ShortDescription != nil {
			conv.ShortDescription = firstNonEmpty(r.ShortDescription.Text, r.ShortDescription.Markdown)
		}
		out.Rules = append(out.Rules, conv)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Ingest parses, normalizes, deduplicates and anchors external SARIF results
// against the visible lines of a captured snapshot. It performs no writes and
// executes nothing described by the input.
func Ingest(data []byte, snap *snapshot.Snapshot, parsed []patch.File) (Ingested, error) {
	log, err := Parse(data)
	if err != nil {
		return Ingested{}, err
	}
	if snap == nil {
		return Ingested{}, errors.New("snapshot is required")
	}
	anchor := newDiffAnchor(snap, parsed)
	out := Ingested{}
	toolSet := map[string]struct{}{}
	unanchoredSeen := map[string]struct{}{}
	seenKey := map[string]int{}
	for _, run := range log.Runs {
		tool := sanitizeIdentifier(run.Tool.Driver.Name, "unknown-tool")
		toolSet[tool] = struct{}{}
		ruleByID, rules := ruleIndex(run.Tool)
		for _, res := range run.Results {
			out.ResultsSeen++
			ruleID := res.RuleID
			if ruleID == "" && res.HasRuleIndex && res.RuleIndex >= 0 && res.RuleIndex < len(rules) {
				ruleID = rules[res.RuleIndex].ID
			}
			rule := ruleByID[ruleID]
			ruleName := sanitizeIdentifier(ruleID, "unknown-rule")
			category := "sarif:" + tool + ":" + ruleName
			severity := sarifSeverity(res.Level, rule.DefaultLevel)
			message := normalizeMessage(firstNonEmpty(res.Message, rule.ShortDescription))
			if message == "" {
				message = "external SARIF result for rule " + ruleName
			}
			if len(res.Locations) == 0 {
				addUnanchored(&out, unanchoredSeen, review.UnanchoredFinding{
					Category: category, Tool: tool, RuleID: ruleName, Severity: severity,
					Message: message, Reason: "missing_location",
				})
				continue
			}
			var evidence []review.Evidence
			var firstFailed *review.UnanchoredFinding
			for _, loc := range res.Locations {
				path, reason := normalizePath(loc.URI)
				if reason != "" {
					if firstFailed == nil {
						rawPath := truncateString(strings.TrimSpace(loc.URI), MaxPathBytes)
						firstFailed = &review.UnanchoredFinding{
							Category: category, Tool: tool, RuleID: ruleName, Severity: severity,
							Message: message, Path: rawPath, StartLine: positiveOrZero(loc.StartLine),
							EndLine: positiveOrZero(loc.EndLine), Reason: reason,
						}
					}
					continue
				}
				start, end, lineReason := normalizeLines(loc.StartLine, loc.EndLine)
				if lineReason != "" {
					if firstFailed == nil {
						firstFailed = &review.UnanchoredFinding{
							Category: category, Tool: tool, RuleID: ruleName, Severity: severity,
							Message: message, Path: path, StartLine: start, EndLine: end, Reason: lineReason,
						}
					}
					continue
				}
				anchored, anchorReason := anchor.anchor(path, start, end)
				if anchorReason != "" {
					if firstFailed == nil {
						firstFailed = &review.UnanchoredFinding{
							Category: category, Tool: tool, RuleID: ruleName, Severity: severity,
							Message: message, Path: path, StartLine: start, EndLine: end, Reason: anchorReason,
						}
					}
					continue
				}
				if !hasEvidence(evidence, anchored) {
					evidence = append(evidence, anchored)
				}
			}
			if len(evidence) == 0 {
				if firstFailed == nil {
					firstFailed = &review.UnanchoredFinding{
						Category: category, Tool: tool, RuleID: ruleName, Severity: severity,
						Message: message, Reason: "no_anchorable_location",
					}
				}
				addUnanchored(&out, unanchoredSeen, *firstFailed)
				continue
			}
			finding := review.Finding{
				Severity: severity,
				Category: category,
				Message:  message,
				Evidence: evidence,
			}
			finding.ID = findingID(finding)
			key := MergeKey(finding)
			if idx, ok := seenKey[key]; ok {
				if severityRank(finding.Severity) < severityRank(out.Findings[idx].Severity) {
					out.Findings[idx].Severity = finding.Severity
				}
				continue
			}
			seenKey[key] = len(out.Findings)
			out.Findings = append(out.Findings, finding)
		}
	}
	out.ToolNames = make([]string, 0, len(toolSet))
	for name := range toolSet {
		out.ToolNames = append(out.ToolNames, name)
	}
	sort.Strings(out.ToolNames)
	sortFindings(out.Findings)
	sort.SliceStable(out.Unanchored, func(i, j int) bool {
		a, b := out.Unanchored[i], out.Unanchored[j]
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.Message != b.Message {
			return a.Message < b.Message
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		if a.EndLine != b.EndLine {
			return a.EndLine < b.EndLine
		}
		return a.Reason < b.Reason
	})
	return out, nil
}

func addUnanchored(out *Ingested, seen map[string]struct{}, u review.UnanchoredFinding) {
	key := u.Category + "\x00" + u.Message + "\x00" + u.Path + "\x00" +
		fmt.Sprintf("%d\x00%d\x00", u.StartLine, u.EndLine) + u.Reason
	if _, ok := seen[key]; ok {
		return
	}
	seen[key] = struct{}{}
	out.Unanchored = append(out.Unanchored, u)
}

func positiveOrZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func ruleIndex(tool Tool) (map[string]Rule, []Rule) {
	byID := map[string]Rule{}
	rules := make([]Rule, 0, len(tool.Driver.Rules))
	for _, r := range tool.Driver.Rules {
		conv := convertDriverRule(r)
		rules = append(rules, conv)
		if conv.ID != "" {
			if _, exists := byID[conv.ID]; !exists {
				byID[conv.ID] = conv
			}
		}
	}
	for _, ext := range tool.Extensions {
		for _, r := range ext.Rules {
			conv := convertDriverRule(r)
			if conv.ID == "" {
				continue
			}
			if _, exists := byID[conv.ID]; !exists {
				byID[conv.ID] = conv
			}
		}
	}
	return byID, rules
}

func convertDriverRule(r Rule) Rule {
	return Rule{ID: strings.TrimSpace(r.ID), DefaultLevel: strings.TrimSpace(r.DefaultLevel), ShortDescription: r.ShortDescription}
}

func sarifSeverity(resultLevel, ruleLevel string) review.Severity {
	level := strings.ToLower(strings.TrimSpace(resultLevel))
	if level == "" {
		level = strings.ToLower(strings.TrimSpace(ruleLevel))
	}
	if level == "" {
		level = "warning"
	}
	switch level {
	case "error":
		return review.SeverityError
	case "warning":
		return review.SeverityWarning
	case "note", "none":
		return review.SeverityInfo
	default:
		return review.SeverityWarning
	}
}

func normalizeMessage(s string) string {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return ""
	}
	return truncateString(strings.Join(fields, " "), MaxMessageBytes)
}

func truncateString(s string, maxBytes int) string {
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

func sanitizeIdentifier(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if unicode.IsSpace(r) || r == '/' || r == ':' || r == '\\' {
			b.WriteByte('_')
		} else if r >= 0x21 && r <= 0x7e {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return fallback
	}
	if len(out) > MaxIdentifierBytes {
		out = truncateString(out, MaxIdentifierBytes)
	}
	return out
}

// normalizePath converts a SARIF artifact URI into a bounded repository-
// relative path. Absolute paths, traversals, URLs and control characters are
// refused with an explicit reason.
func normalizePath(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "missing_location_path"
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "file:") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "file" {
			return "", "unsupported_location_uri"
		}
		s = u.Path
	}
	if unescaped, err := url.PathUnescape(s); err == nil {
		s = unescaped
	} else {
		return "", "malformed_location_uri"
	}
	if strings.ContainsAny(s, "\\") {
		return "", "unsafe_path"
	}
	for {
		if strings.HasPrefix(s, "./") {
			s = s[2:]
			continue
		}
		break
	}
	if s == "" {
		return "", "missing_location_path"
	}
	if len(s) > MaxPathBytes {
		return "", "path_too_long"
	}
	if strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		return "", "absolute_path"
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", "unsafe_path"
		}
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "unsafe_path"
		}
	}
	return s, ""
}

func normalizeLines(start, end int) (int, int, string) {
	if start < 0 || end < 0 {
		return positiveOrZero(start), positiveOrZero(end), "invalid_region"
	}
	if start == 0 {
		return 0, positiveOrZero(end), "missing_line"
	}
	if end == 0 || end < start {
		end = start
	}
	if end-start > 10000 {
		return start, start + 10000, ""
	}
	return start, end, ""
}

func hasEvidence(existing []review.Evidence, candidate review.Evidence) bool {
	for _, ev := range existing {
		if ev == candidate {
			return true
		}
	}
	return false
}

func findingID(f review.Finding) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", f.Severity, f.Category, f.Message, evidenceSignature(f.Evidence))
	return "sarif_" + hex.EncodeToString(h.Sum(nil)[:8])
}

func evidenceSignature(evidence []review.Evidence) string {
	var b strings.Builder
	for _, anchor := range evidence {
		fmt.Fprintf(&b, "%d:%s|%s|%d|%d\x00", len(anchor.Path), anchor.Path, anchor.Side, anchor.StartLine, anchor.EndLine)
	}
	return b.String()
}

// MergeKey is the deterministic dedup key for external and built-in findings:
// normalized message plus sorted anchor set, independent of source and severity.
func MergeKey(f review.Finding) string {
	msg := strings.ToLower(strings.Join(strings.Fields(f.Message), " "))
	anchors := append([]review.Evidence(nil), f.Evidence...)
	sort.SliceStable(anchors, func(i, j int) bool {
		a, b := anchors[i], anchors[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Side != b.Side {
			return a.Side < b.Side
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.EndLine < b.EndLine
	})
	return msg + "\x00" + evidenceSignature(anchors)
}

func severityRank(severity review.Severity) int {
	switch severity {
	case review.SeverityError:
		return 0
	case review.SeverityWarning:
		return 1
	case review.SeverityInfo:
		return 2
	default:
		return 3
	}
}

func sortFindings(findings []review.Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := severityRank(findings[i].Severity), severityRank(findings[j].Severity)
		if ri != rj {
			return ri < rj
		}
		ai, aj := firstAnchor(findings[i]), firstAnchor(findings[j])
		if ai.Path != aj.Path {
			return ai.Path < aj.Path
		}
		if ai.Side != aj.Side {
			return ai.Side < aj.Side
		}
		if ai.StartLine != aj.StartLine {
			return ai.StartLine < aj.StartLine
		}
		if ai.EndLine != aj.EndLine {
			return ai.EndLine < aj.EndLine
		}
		if findings[i].Category != findings[j].Category {
			return findings[i].Category < findings[j].Category
		}
		if findings[i].Message != findings[j].Message {
			return findings[i].Message < findings[j].Message
		}
		return findings[i].ID < findings[j].ID
	})
}

func firstAnchor(f review.Finding) review.Evidence {
	if len(f.Evidence) == 0 {
		return review.Evidence{}
	}
	return f.Evidence[0]
}

// diffAnchor resolves file paths and line ranges against the snapshot files
// and parsed patch hunks.
type diffAnchor struct {
	skipped  map[string]string
	newFiles map[string][]patch.File
	oldFiles map[string][]patch.File
}

func newDiffAnchor(snap *snapshot.Snapshot, parsed []patch.File) *diffAnchor {
	a := &diffAnchor{
		skipped:  map[string]string{},
		newFiles: map[string][]patch.File{},
		oldFiles: map[string][]patch.File{},
	}
	for _, f := range snap.Files {
		if f.Skipped || f.Binary {
			reason := f.SkipReason
			if reason == "" {
				if f.Binary {
					reason = "binary"
				} else {
					reason = "skipped"
				}
			}
			if f.Path != "" {
				a.skipped[f.Path] = reason
			}
			if f.OldPath != "" {
				a.skipped[f.OldPath] = reason
			}
		}
	}
	for _, f := range parsed {
		if f.Path != "" {
			a.newFiles[f.Path] = append(a.newFiles[f.Path], f)
		}
		if f.OldPath != "" {
			a.oldFiles[f.OldPath] = append(a.oldFiles[f.OldPath], f)
		}
	}
	return a
}

func (a *diffAnchor) anchor(path string, start, end int) (review.Evidence, string) {
	if reason := a.skipped[path]; reason != "" {
		return review.Evidence{}, "file_not_analyzed"
	}
	if files := a.newFiles[path]; len(files) > 0 {
		for _, f := range files {
			if f.Binary {
				return review.Evidence{}, "file_not_analyzed"
			}
			for _, h := range f.Hunks {
				if h.NewCount <= 0 {
					continue
				}
				lo := max(start, h.NewStart)
				hi := min(end, h.NewStart+h.NewCount-1)
				if lo >= h.NewStart && lo <= hi && hi < h.NewStart+h.NewCount {
					return review.Evidence{Path: path, Side: review.SideNew, StartLine: lo, EndLine: hi}, ""
				}
			}
		}
		return review.Evidence{}, "lines_not_visible"
	}
	if files := a.oldFiles[path]; len(files) > 0 {
		for _, f := range files {
			if f.Binary {
				return review.Evidence{}, "file_not_analyzed"
			}
			// Only anchor to the old side when the path is not the new path of
			// the same file (deletions and rename sources).
			if f.Path == path {
				continue
			}
			for _, h := range f.Hunks {
				if h.OldCount <= 0 {
					continue
				}
				lo := max(start, h.OldStart)
				hi := min(end, h.OldStart+h.OldCount-1)
				if lo >= h.OldStart && lo <= hi && hi < h.OldStart+h.OldCount {
					return review.Evidence{Path: path, Side: review.SideOld, StartLine: lo, EndLine: hi}, ""
				}
			}
		}
		return review.Evidence{}, "lines_not_visible"
	}
	return review.Evidence{}, "path_not_in_diff"
}
