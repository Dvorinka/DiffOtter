package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	DefaultLearnWindowDays = 90
	MaxLearnedCandidates   = 20
)

// PastFinding is a store-agnostic historical finding input for learning.
type PastFinding struct {
	ID              string
	Repository      string
	PullNumber      int64
	PRAuthor        string
	Category        string
	Severity        string
	Path            string
	Message         string
	Disposition     string
	DispositionNote string
	DispositionBy   string
	LifecycleState  string
	CreatedAt       time.Time
}

// PastNote is a store-agnostic historical review note input for learning.
type PastNote struct {
	ID         string
	Repository string
	PullNumber int64
	PRAuthor   string
	Author     string
	Path       string
	Body       string
	CreatedAt  time.Time
}

// LearnOptions configures deterministic rule candidate drafting.
type LearnOptions struct {
	WindowDays       int
	ExcludedAuthors  []string
	ExistingRuleKeys map[string]bool
	Now              time.Time
}

// LearnedCandidate is a shadow_only rule candidate drafted from past reviews.
type LearnedCandidate struct {
	RuleKey          string   `json:"ruleKey"`
	Title            string   `json:"title"`
	Category         string   `json:"category"`
	Severity         string   `json:"severity"`
	PathPattern      string   `json:"pathPattern,omitempty"`
	Instruction      string   `json:"instruction"`
	Mode             string   `json:"mode"`   // always "shadow_only"
	Source           string   `json:"source"` // always "learned_reviews"
	Occurrences      int      `json:"occurrences"`
	Attribution      string   `json:"attribution"`
	SourceFindingIDs []string `json:"sourceFindingIds,omitempty"`
	SourceNoteIDs    []string `json:"sourceNoteIds,omitempty"`
}

// LearnSummary summarizes one learning scan over stored review history.
type LearnSummary struct {
	WindowDays      int      `json:"windowDays"`
	Cutoff          string   `json:"cutoff"`
	ExcludedAuthors []string `json:"excludedAuthors"`
	ScannedFindings int      `json:"scannedFindings"`
	ScannedNotes    int      `json:"scannedNotes"`
	ExcludedSkipped int      `json:"excludedSkipped"`
	ExistingSkipped int      `json:"existingSkipped"`
	DraftedCount    int      `json:"draftedCount"`
}

var noteDirectiveCues = []string{
	"always ", "never ", "avoid ", "must ", "verify ", "ensure ",
	"check ", "require ", "prefer ", "don't ", "do not ", "before ", "should ",
}

// LearnFromReviews deterministically scans stored findings, dispositions, and
// review notes within opts.WindowDays, excludes opts.ExcludedAuthors, and
// drafts shadow_only rule candidates with full attribution and zero network calls.
func LearnFromReviews(findings []PastFinding, notes []PastNote, opts LearnOptions) ([]LearnedCandidate, LearnSummary) {
	windowDays := opts.WindowDays
	if windowDays <= 0 {
		windowDays = DefaultLearnWindowDays
	}
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.Add(-time.Duration(windowDays) * 24 * time.Hour)
	excluded := normalizeAuthorSet(opts.ExcludedAuthors)
	excludedList := make([]string, 0, len(excluded))
	for a := range excluded {
		excludedList = append(excludedList, a)
	}
	sort.Strings(excludedList)

	summary := LearnSummary{
		WindowDays:      windowDays,
		Cutoff:          cutoff.Format(time.RFC3339),
		ExcludedAuthors: excludedList,
	}

	type group struct {
		kind       string // dismissed | reinforced
		category   string
		severity   string
		pathGlob   string
		count      int
		notes      []string
		findingIDs []string
		prs        []string
		actors     []string
	}
	groups := map[string]*group{}
	seenPR := map[string]map[string]bool{}
	seenActor := map[string]map[string]bool{}
	addMeta := func(key string, repo string, pr int64, actor string) {
		if pr > 0 {
			if seenPR[key] == nil {
				seenPR[key] = map[string]bool{}
			}
			label := fmt.Sprintf("#%d", pr)
			if repo != "" {
				label = fmt.Sprintf("%s#%d", repo, pr)
			}
			if !seenPR[key][label] {
				seenPR[key][label] = true
				groups[key].prs = append(groups[key].prs, label)
			}
		}
		if a := strings.TrimSpace(actor); a != "" {
			if seenActor[key] == nil {
				seenActor[key] = map[string]bool{}
			}
			if !seenActor[key][a] {
				seenActor[key][a] = true
				groups[key].actors = append(groups[key].actors, a)
			}
		}
	}

	for _, f := range findings {
		ts := f.CreatedAt.UTC()
		if ts.Before(cutoff) || ts.After(now.Add(time.Minute)) {
			continue
		}
		if isExcludedAuthor(f.PRAuthor, excluded) || isExcludedAuthor(f.DispositionBy, excluded) {
			summary.ExcludedSkipped++
			continue
		}
		summary.ScannedFindings++

		kind := ""
		switch {
		case f.Disposition == "dismissed":
			kind = "dismissed"
		case f.Disposition == "accepted" || f.Disposition == "resolved" || f.LifecycleState == "fixed":
			kind = "reinforced"
		default:
			continue
		}
		cat := strings.ToLower(strings.TrimSpace(f.Category))
		if cat == "" {
			cat = "correctness"
		}
		glob := derivePathGlob(f.Path)
		key := kind + "|" + cat + "|" + glob
		g := groups[key]
		if g == nil {
			sev := strings.ToLower(strings.TrimSpace(f.Severity))
			if sev != "error" && sev != "warning" && sev != "info" {
				sev = "warning"
			}
			g = &group{kind: kind, category: cat, severity: sev, pathGlob: glob}
			groups[key] = g
		}
		g.count++
		if f.ID != "" {
			g.findingIDs = append(g.findingIDs, f.ID)
		}
		if note := cleanLearnText(f.DispositionNote, 240); note != "" {
			g.notes = append(g.notes, note)
		}
		addMeta(key, f.Repository, f.PullNumber, f.DispositionBy)
	}

	candidates := []LearnedCandidate{}
	for _, g := range groups {
		hasNote := len(g.notes) > 0
		if g.count < 2 && !hasNote {
			continue
		}
		ruleKey := computeLearnedRuleKey(g.kind, g.category, g.pathGlob, "")
		if opts.ExistingRuleKeys != nil && opts.ExistingRuleKeys[ruleKey] {
			summary.ExistingSkipped++
			continue
		}
		sort.Strings(g.findingIDs)
		sort.Strings(g.prs)
		sort.Strings(g.actors)
		var title, instruction, sev string
		if g.kind == "dismissed" {
			title = fmt.Sprintf("Review exception candidate for %s in %s", g.category, g.pathGlob)
			instruction = fmt.Sprintf("Check whether %s findings matching %s should be downgraded or suppressed.", g.category, g.pathGlob)
			if hasNote {
				instruction = fmt.Sprintf("%s Reviewer rationale: %s", instruction, g.notes[0])
			}
			sev = "info"
		} else {
			title = fmt.Sprintf("Enforce %s checks in %s", g.category, g.pathGlob)
			instruction = fmt.Sprintf("Pay close attention to %s findings matching %s (historically fixed or accepted %d time(s)).", g.category, g.pathGlob, g.count)
			if hasNote {
				instruction = fmt.Sprintf("%s Context: %s", instruction, g.notes[0])
			}
			sev = g.severity
		}
		candidates = append(candidates, LearnedCandidate{
			RuleKey:          ruleKey,
			Title:            cleanLearnText(title, 120),
			Category:         g.category,
			Severity:         sev,
			PathPattern:      g.pathGlob,
			Instruction:      cleanLearnText(instruction, 400),
			Mode:             "shadow_only",
			Source:           "learned_reviews",
			Occurrences:      g.count,
			Attribution:      buildAttribution(g.kind, g.count, g.prs, g.actors),
			SourceFindingIDs: capSlice(g.findingIDs, 10),
		})
	}

	// Scan review notes for reusable reviewer directives.
	seenNoteKeys := map[string]bool{}
	for _, n := range notes {
		ts := n.CreatedAt.UTC()
		if ts.Before(cutoff) || ts.After(now.Add(time.Minute)) {
			continue
		}
		if isExcludedAuthor(n.Author, excluded) || isExcludedAuthor(n.PRAuthor, excluded) {
			summary.ExcludedSkipped++
			continue
		}
		summary.ScannedNotes++
		body := cleanLearnText(n.Body, 320)
		if len(body) < 20 || !containsDirectiveCue(body) {
			continue
		}
		glob := derivePathGlob(n.Path)
		cat := classifyLearnCategory(body)
		ruleKey := computeLearnedRuleKey("note", cat, glob, strings.ToLower(body))
		if seenNoteKeys[ruleKey] {
			continue
		}
		seenNoteKeys[ruleKey] = true
		if opts.ExistingRuleKeys != nil && opts.ExistingRuleKeys[ruleKey] {
			summary.ExistingSkipped++
			continue
		}
		title := body
		if len(title) > 72 {
			title = strings.TrimSpace(title[:69]) + "..."
		}
		var prs []string
		if n.PullNumber > 0 {
			if n.Repository != "" {
				prs = append(prs, fmt.Sprintf("%s#%d", n.Repository, n.PullNumber))
			} else {
				prs = append(prs, fmt.Sprintf("#%d", n.PullNumber))
			}
		}
		var actors []string
		if a := strings.TrimSpace(n.Author); a != "" {
			actors = append(actors, a)
		}
		var noteIDs []string
		if n.ID != "" {
			noteIDs = append(noteIDs, n.ID)
		}
		candidates = append(candidates, LearnedCandidate{
			RuleKey:       ruleKey,
			Title:         title,
			Category:      cat,
			Severity:      "warning",
			PathPattern:   glob,
			Instruction:   body,
			Mode:          "shadow_only",
			Source:        "learned_reviews",
			Occurrences:   1,
			Attribution:   buildAttribution("review_note", 1, prs, actors),
			SourceNoteIDs: noteIDs,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Occurrences != candidates[j].Occurrences {
			return candidates[i].Occurrences > candidates[j].Occurrences
		}
		return candidates[i].RuleKey < candidates[j].RuleKey
	})
	if len(candidates) > MaxLearnedCandidates {
		candidates = candidates[:MaxLearnedCandidates]
	}
	summary.DraftedCount = len(candidates)
	return candidates, summary
}

func normalizeAuthorSet(list []string) map[string]bool {
	out := map[string]bool{}
	for _, raw := range list {
		a := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "@")
		if a != "" {
			out[a] = true
		}
	}
	return out
}

func isExcludedAuthor(raw string, excluded map[string]bool) bool {
	if len(excluded) == 0 {
		return false
	}
	a := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "@")
	return a != "" && excluded[a]
}

func derivePathGlob(relPath string) string {
	p := strings.TrimSpace(relPath)
	if p == "" {
		return "*"
	}
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	dir := path.Dir(p)
	ext := path.Ext(p)
	if dir == "." || dir == "/" || dir == "" {
		if ext != "" {
			return "*" + ext
		}
		return p
	}
	if ext != "" {
		return dir + "/*" + ext
	}
	return dir + "/*"
}

func computeLearnedRuleKey(kind, category, glob, text string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + category + "\x00" + glob + "\x00" + text))
	return "learned." + hex.EncodeToString(sum[:6])
}

func cleanLearnText(raw string, maxBytes int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if maxBytes > 0 && len(s) > maxBytes {
		s = strings.TrimSpace(s[:maxBytes])
	}
	return s
}

func containsDirectiveCue(s string) bool {
	lower := strings.ToLower(s)
	for _, cue := range noteDirectiveCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func classifyLearnCategory(s string) string {
	tl := strings.ToLower(s)
	switch {
	case strings.Contains(tl, "secret") || strings.Contains(tl, "auth") || strings.Contains(tl, "csrf") || strings.Contains(tl, "xss") || strings.Contains(tl, "tls"):
		return "security"
	case strings.Contains(tl, "migration") || strings.Contains(tl, "sql") || strings.Contains(tl, "postgres"):
		return "database"
	case strings.Contains(tl, "timeout") || strings.Contains(tl, "retry") || strings.Contains(tl, "idempoten") || strings.Contains(tl, "clock"):
		return "reliability"
	case strings.Contains(tl, "perf") || strings.Contains(tl, "latency") || strings.Contains(tl, "cache"):
		return "performance"
	case strings.Contains(tl, "test") || strings.Contains(tl, "assert"):
		return "testing"
	default:
		return "correctness"
	}
}

func buildAttribution(kind string, count int, prs, actors []string) string {
	parts := []string{fmt.Sprintf("signal=%s count=%d", kind, count)}
	if len(prs) > 0 {
		parts = append(parts, "prs="+strings.Join(capSlice(prs, 5), ","))
	}
	if len(actors) > 0 {
		parts = append(parts, "actors="+strings.Join(capSlice(actors, 5), ","))
	}
	return strings.Join(parts, " ")
}

func capSlice(in []string, limit int) []string {
	if len(in) <= limit {
		return in
	}
	return in[:limit]
}
