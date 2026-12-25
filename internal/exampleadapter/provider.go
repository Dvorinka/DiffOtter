package exampleadapter

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Provider is a synthetic engine.Provider example. It implements the
// provider boundary with a deterministic local rule (flag added lines that
// contain "TODO") so contributors can see the exact Request/Response
// contract without any external calls, credentials or model access.
//
// A real provider must send only the bounded patch, treat all patch and
// context content as untrusted data, anchor every candidate to exact
// visible old/new-side line ranges, cap its response, retry only transient
// statuses, and report usage honestly (unknown is never zero).
type Provider struct {
	id string
}

// NewProvider returns the synthetic example provider.
func NewProvider() *Provider {
	return &Provider{id: "example-provider"}
}

// ID names the provider route without including credentials.
func (p *Provider) ID() string { return p.id }

// Review scans the bounded patch for added lines containing "TODO" and
// returns at most one anchored candidate. It enforces the shared patch
// budget and fails closed on context cancellation.
func (p *Provider) Review(ctx context.Context, req engine.Request) (engine.Response, error) {
	if err := ctx.Err(); err != nil {
		return engine.Response{}, err
	}
	if len(req.Patch) > engine.MaxProviderPatchBytes {
		return engine.Response{}, fmt.Errorf("patch exceeds %d bytes", engine.MaxProviderPatchBytes)
	}
	usage := &review.Usage{
		Provider:      p.id,
		UsageKnown:    false,
		UnknownReason: "example provider records no token usage",
	}
	candidate, ok := scanAddedTODO(req.Patch)
	if !ok {
		return engine.Response{Findings: []engine.Candidate{}, Usage: usage}, nil
	}
	return engine.Response{
		Findings: []engine.Candidate{candidate},
		Usage:    usage,
	}, nil
}

// scanAddedTODO walks a unified diff minimally, tracking the current file
// from "+++" headers and the new-side line number from "@@" hunk headers,
// and returns the first added line containing "TODO" as an anchored
// candidate. Real providers rely on the engine to re-validate every anchor
// against the visible patch; this example only illustrates the shape.
func scanAddedTODO(patch []byte) (engine.Candidate, bool) {
	path := ""
	newLine := 0
	for _, line := range strings.Split(string(patch), "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			path = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			if path == "/dev/null" {
				path = ""
			}
		case strings.HasPrefix(line, "@@"):
			newLine = hunkNewStart(line)
		case strings.HasPrefix(line, "+"):
			if path != "" && newLine > 0 && strings.Contains(line, "TODO") {
				return engine.Candidate{
					Severity: "info",
					Category: "example-todo",
					Message:  "added line contains a TODO marker (synthetic example rule)",
					Evidence: []review.Evidence{{
						Path:      path,
						Side:      review.SideNew,
						StartLine: newLine,
						EndLine:   newLine,
					}},
				}, true
			}
			newLine++
		case strings.HasPrefix(line, " "):
			newLine++
		}
	}
	return engine.Candidate{}, false
}

// hunkNewStart extracts the new-side start line from a "@@ -a,b +c,d @@"
// header, returning 0 when the header is malformed.
func hunkNewStart(header string) int {
	end := strings.Index(header[2:], "@@")
	if end < 0 {
		return 0
	}
	parts := strings.Fields(header[2 : 2+end])
	for _, part := range parts {
		if strings.HasPrefix(part, "+") {
			n, err := strconv.Atoi(strings.TrimPrefix(strings.SplitN(part, ",", 2)[0], "+"))
			if err != nil {
				return 0
			}
			return n
		}
	}
	return 0
}

// Compile-time assertion: the example satisfies the provider boundary.
var _ engine.Provider = (*Provider)(nil)
