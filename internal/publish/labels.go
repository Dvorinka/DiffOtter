package publish

import (
	"fmt"
	"html"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// labelAreas are the finding categories with their own frame. Any other
// category stays in the text only, so repository or model text never becomes
// part of an image address.
var labelAreas = map[string]bool{
	"security": true, "correctness": true, "reliability": true, "maintainability": true, "clarity": true, "database": true,
	"secret": true, "supply-chain": true, "debug-leftover": true, "merge-conflict": true,
}

var labelConfidences = []string{"high", "medium", "low"}

// labelSet draws small two-part frames next to a finding. They come from the
// same static folder as the charts, and the zero value is off.
type labelSet struct{ base string }

func labelsFromOutput(out *policy.OutputPolicy) labelSet {
	if out == nil || !out.Appearance.ShowLabels() || out.Appearance.SafeBaseURL() == "" {
		return labelSet{}
	}
	return labelSet{base: html.EscapeString(out.Appearance.SafeBaseURL()) + "/charts/"}
}

// labelText estimates the width of s at 12px, so the renderer knows each
// image's size without reading the file.
func labelText(s string) int {
	tenths := 0
	for _, r := range s {
		switch {
		case strings.ContainsRune("ijl", r):
			tenths += 32
		case strings.ContainsRune("frt- ", r):
			tenths += 44
		case r == 'm' || r == 'w':
			tenths += 105
		default:
			tenths += 70
		}
	}
	return (tenths + 9) / 10
}

// labelWidth is the drawn width of a frame at its full height of 24.
func labelWidth(name, value string, icon bool) int {
	w := labelText(name) + labelText(value) + 32
	if icon {
		w += 18
	}
	return w
}

func (l labelSet) frame(name, value string) string {
	return fmt.Sprintf(`<img src="%slabel-%s-%s.svg" alt="%s: %s" width="%d">`, l.base, name, value, name, value, labelWidth(name, value, name != "area")*5/6)
}

// prefix returns the frames for one finding followed by sep, or nothing.
func (l labelSet) prefix(in ReviewBodyInput, parsed []patch.File, f *store.Finding, sep string) string {
	if l.base == "" {
		return ""
	}
	severity := chartKind(severityRank(f.Severity))
	frames := []string{l.frame("severity", severity)}
	if labelAreas[f.Category] {
		frames = append(frames, l.frame("area", f.Category))
	}
	if conf := confidenceLabel(f); conf != "" {
		frames = append(frames, l.frame("confidence", conf))
	}
	if _, ok := exactLineFix(in, parsed, f); ok && f.Evidence[0].Side != review.SideOld {
		frames = append(frames, l.frame("fix", "ready"))
	}
	return strings.Join(frames, " ") + sep
}

// confidenceLabel returns a bounded confidence frame derived only from stored
// support verification metadata or deterministic rule provenance.
func confidenceLabel(f *store.Finding) string {
	if f.Support != nil && f.Support.Status == "assessed" {
		switch {
		case f.Support.Confidence >= 0.85:
			return "high"
		case f.Support.Confidence >= 0.65:
			return "medium"
		default:
			return "low"
		}
	}
	if strings.HasPrefix(string(f.ID), "local_") {
		return "high"
	}
	return ""
}
