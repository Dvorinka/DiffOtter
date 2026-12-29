package integrations

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	checkboxRe = regexp.MustCompile(`^[-*]\s+\[[ xX]\]\s+(.+)$`)
	bulletRe   = regexp.MustCompile(`^[-*]\s+(.+)$`)
	wordRe     = regexp.MustCompile(`[a-z0-9_./-]{3,}`)
)

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true, "this": true,
	"from": true, "when": true, "then": true, "into": true, "over": true, "under": true,
	"must": true, "should": true, "shall": true, "will": true, "without": true,
	"have": true, "has": true, "are": true, "was": true, "were": true, "not": true,
	"all": true, "any": true, "can": true, "may": true, "add": true, "use": true,
	"set": true, "get": true, "new": true, "run": true, "fix": true,
}

// ExtractAcceptanceCriteria pulls bounded checklist/requirement bullets from
// an issue description (falling back to the title when concise).
func ExtractAcceptanceCriteria(title, description string) []string {
	var checkboxes []string
	var sectionBullets []string
	var plainBullets []string
	inSection := false

	for _, raw := range strings.Split(description, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(line, "#") || strings.HasSuffix(lower, ":") {
			inSection = strings.Contains(lower, "acceptance") ||
				strings.Contains(lower, "criteria") ||
				strings.Contains(lower, "requirement") ||
				strings.Contains(lower, "expected")
			continue
		}
		if m := checkboxRe.FindStringSubmatch(line); m != nil {
			checkboxes = append(checkboxes, clipText(m[1], 180))
			continue
		}
		if m := bulletRe.FindStringSubmatch(line); m != nil {
			txt := clipText(m[1], 180)
			if inSection {
				sectionBullets = append(sectionBullets, txt)
			} else if len(txt) >= 12 {
				plainBullets = append(plainBullets, txt)
			}
		}
	}

	var chosen []string
	switch {
	case len(checkboxes) > 0:
		chosen = checkboxes
	case len(sectionBullets) > 0:
		chosen = sectionBullets
	case len(plainBullets) > 0:
		chosen = plainBullets
	case strings.TrimSpace(title) != "":
		chosen = []string{clipText(title, 180)}
	}
	if len(chosen) > 10 {
		chosen = chosen[:10]
	}
	return chosen
}

// EvaluateDeliveredAsAsked deterministically compares issue acceptance criteria
// against PR metadata, changed files, and added diff lines.
func EvaluateDeliveredAsAsked(in AcceptanceInput) AcceptanceResult {
	criteria := in.Issue.Criteria
	if len(criteria) == 0 {
		criteria = ExtractAcceptanceCriteria(in.Issue.Title, in.Issue.Description)
	}
	res := AcceptanceResult{
		IssueKey: in.Issue.Key,
		Provider: in.Issue.Provider,
	}
	if res.Provider == "" {
		res.Provider = "git_issues"
	}
	if len(criteria) == 0 {
		res.Status = "no_criteria"
		res.Summary = "No explicit acceptance criteria found in linked issue."
		return res
	}

	var evidenceBuf strings.Builder
	evidenceBuf.WriteString(strings.ToLower(in.PRTitle))
	evidenceBuf.WriteByte(' ')
	evidenceBuf.WriteString(strings.ToLower(in.PRBody))
	evidenceBuf.WriteByte(' ')
	for _, f := range in.ChangedFiles {
		evidenceBuf.WriteString(strings.ToLower(f))
		evidenceBuf.WriteByte(' ')
	}
	for _, line := range strings.Split(in.PatchText, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			evidenceBuf.WriteString(strings.ToLower(line[1:]))
			evidenceBuf.WriteByte(' ')
		}
	}
	corpus := evidenceBuf.String()

	res.Checks = make([]CriterionCheck, 0, len(criteria))
	for _, crit := range criteria {
		terms := significantTerms(crit)
		if len(terms) == 0 {
			continue
		}
		hits := 0
		var hitTerms []string
		for _, term := range terms {
			if strings.Contains(corpus, term) {
				hits++
				if len(hitTerms) < 3 {
					hitTerms = append(hitTerms, term)
				}
			}
		}
		need := 1
		if len(terms) >= 3 {
			need = 2
		}
		passed := hits >= need
		ev := "no matching evidence in PR text or added diff lines"
		if passed {
			ev = "matched: " + strings.Join(hitTerms, ", ")
			res.Passed++
		}
		res.Checked++
		res.Checks = append(res.Checks, CriterionCheck{
			Criterion: crit,
			Passed:    passed,
			Evidence:  ev,
		})
	}
	if res.Checked == 0 {
		res.Status = "no_criteria"
		res.Summary = "No evaluable acceptance criteria terms found."
		return res
	}
	switch {
	case res.Passed == res.Checked:
		res.Status = "met"
		res.Summary = fmt.Sprintf("All %d/%d acceptance criteria show matching PR or diff evidence.", res.Passed, res.Checked)
	case res.Passed > 0:
		res.Status = "partial"
		res.Summary = fmt.Sprintf("%d/%d acceptance criteria show matching evidence; review remaining items manually.", res.Passed, res.Checked)
	default:
		res.Status = "missing"
		res.Summary = fmt.Sprintf("0/%d acceptance criteria matched visible PR or diff evidence.", res.Checked)
	}
	return res
}

func significantTerms(text string) []string {
	raw := wordRe.FindAllString(strings.ToLower(text), -1)
	seen := map[string]bool{}
	var out []string
	for _, tok := range raw {
		tok = strings.Trim(tok, "._-/")
		if len(tok) < 3 || stopWords[tok] || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
		if len(out) >= 8 {
			break
		}
	}
	return out
}
