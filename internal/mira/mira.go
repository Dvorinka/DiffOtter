// Package mira implements a DiffOtter review provider adapter for Mira.
// It runs a pinned Mira review command (read-only, no forge write credentials),
// parses its JSON output through fixture-tested translation rules, and returns
// engine.Candidate objects that the DiffOtter engine validates, anchors, and
// deduplicates. The adapter is a translation boundary, not a publisher: it
// emits publication.state: "not_requested" and never writes to GitHub.
//
// Mira wire format (schema_version 1):
//
//	{
//	  "schema_version": 1,
//	  "status": "completed|incomplete|failed",
//	  "findings": [
//	    {
//	      "severity": "error|warning|info",
//	      "category": "string",
//	      "message": "string",
//	      "file": "repo/relative/path",
//	      "side": "new|old",
//	      "start_line": 1,
//	      "end_line": 1
//	    }
//	  ],
//	  "coverage": {
//	    "files_seen": 5,
//	    "files_analyzed": 4,
//	    "skipped": [
//	      {"path": "binary.png", "reason": "binary"}
//	    ]
//	  },
//	  "incomplete_reasons": ["reason"]
//	}
//
// Translation rules (ARCHITECTURE.md "Mira adapter translation and evidence loss"):
//
//   - Unrecognized severities or malformed provider fields fail translation as
//     an error returned from Review (engine maps it to state "failed").
//   - An evidence anchor is accepted only when its path resolves in the captured
//     snapshot, its side is known, and its line range lies within a visible
//     changed hunk on that side. Anchor validation is performed by the engine,
//     not trusted from Mira. Findings with unresolvable anchors are dropped by
//     the engine and reported in incomplete_reasons.
//   - Files Mira reports as unreviewed or excluded are surfaced as incomplete
//     reasons (provider_skipped). The adapter cannot merge provider coverage into
//     snapshot coverage; the engine computes coverage from the snapshot.
//   - Mira-specific IDs and confidence values are adapter metadata and do not
//     replace DiffOtter's finding ID or severity.
package mira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

const (
	// DefaultCommand is the pinned Mira review command.
	DefaultCommand = "mira review"
	// DefaultTimeout is the default command timeout.
	DefaultTimeout = 60 * time.Second
	// schemaVersion is the Mira output schema version the adapter accepts.
	schemaVersion = 1
)

// ErrEmptyPatch reports that a Mira review request supplied an empty patch.
var ErrEmptyPatch = errors.New("mira: empty patch")

// Config configures the Mira adapter.
type Config struct {
	// Command is the Mira review command to run. Defaults to DefaultCommand.
	Command string
	// Args optionally supplies explicit command arguments. When set, Command is
	// used directly as the executable path without quote splitting.
	Args []string
	// Timeout is the command timeout. Defaults to DefaultTimeout.
	Timeout time.Duration
}

// Adapter translates Mira review output into DiffOtter provider candidates.
type Adapter struct {
	command string
	args    []string
	timeout time.Duration
}

// New creates a Mira adapter from config. Zero values use defaults.
func New(cfg Config) *Adapter {
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		command = DefaultCommand
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	var args []string
	if len(cfg.Args) > 0 {
		args = append([]string(nil), cfg.Args...)
	}
	return &Adapter{command: command, args: args, timeout: timeout}
}

// ID names the provider route without including credentials.
func (a *Adapter) ID() string {
	return "mira:" + a.command
}

// Review runs the pinned Mira review command with the snapshot patch and
// translates its JSON output into engine.Candidate objects.
func (a *Adapter) Review(ctx context.Context, req engine.Request) (engine.Response, error) {
	if len(req.Patch) == 0 {
		return engine.Response{}, ErrEmptyPatch
	}
	if !utf8.Valid(req.Patch) {
		return engine.Response{}, errors.New("mira: patch is not valid UTF-8")
	}

	runCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	cmd, err := a.miraCommand(runCtx, req.Patch)
	if err != nil {
		return engine.Response{}, err
	}
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return engine.Response{}, fmt.Errorf("mira command timed out: %w", runCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr := strings.TrimSpace(string(exitErr.Stderr))
			if stderr != "" {
				return engine.Response{}, fmt.Errorf("mira command failed (exit %d): %s", exitErr.ExitCode(), stderr)
			}
			return engine.Response{}, fmt.Errorf("mira command failed (exit %d)", exitErr.ExitCode())
		}
		return engine.Response{}, fmt.Errorf("mira command error: %v", err)
	}

	result, err := parseMiraOutput(out)
	if err != nil {
		return engine.Response{}, fmt.Errorf("mira output: %v", err)
	}

	candidates := make([]engine.Candidate, 0, len(result.Findings))
	for _, f := range result.Findings {
		severity, ok := translateSeverity(f.Severity)
		if !ok {
			return engine.Response{}, fmt.Errorf("mira: unrecognized severity %q in finding for %s", f.Severity, f.File)
		}
		if strings.TrimSpace(f.Category) == "" {
			return engine.Response{}, fmt.Errorf("mira: missing category in finding for %s", f.File)
		}
		if strings.TrimSpace(f.Message) == "" {
			return engine.Response{}, fmt.Errorf("mira: missing message in finding for %s", f.File)
		}
		side, ok := translateSide(f.Side)
		if !ok {
			return engine.Response{}, fmt.Errorf("mira: unrecognized side %q in finding for %s", f.Side, f.File)
		}
		if f.StartLine < 1 {
			return engine.Response{}, fmt.Errorf("mira: start_line must be >= 1 in finding for %s", f.File)
		}
		endLine := f.EndLine
		if endLine < f.StartLine {
			endLine = f.StartLine
		}
		candidates = append(candidates, engine.Candidate{
			Severity: string(severity),
			Category: f.Category,
			Message:  f.Message,
			Evidence: []review.Evidence{
				{Path: f.File, Side: side, StartLine: f.StartLine, EndLine: endLine},
			},
		})
	}

	// Surface provider coverage gaps as incomplete reasons. The engine computes
	// snapshot coverage from the capture; provider-reported skips are additive
	// signals that the engine records as incomplete reasons.
	for _, skip := range result.Coverage.Skipped {
		reason := strings.TrimSpace(skip.Reason)
		if reason == "" {
			reason = "provider_skipped"
		}
		path := strings.TrimSpace(skip.Path)
		if path != "" {
			result.IncompleteReasons = append(result.IncompleteReasons, fmt.Sprintf("provider_skipped: %s (%s)", path, reason))
		}
	}

	return engine.Response{
		Findings:          candidates,
		IncompleteReasons: result.IncompleteReasons,
	}, nil
}

// miraCommand builds the exec.Cmd that runs Mira with the patch on stdin and
// without GitHub or forge credentials in its environment.
func (a *Adapter) miraCommand(ctx context.Context, patch []byte) (*exec.Cmd, error) {
	var parts []string
	if len(a.args) > 0 {
		parts = append([]string{a.command}, a.args...)
	} else {
		var err error
		parts, err = splitCommand(a.command)
		if err != nil {
			return nil, fmt.Errorf("mira command: %w", err)
		}
	}
	if len(parts) == 0 {
		return nil, errors.New("mira command is empty")
	}
	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	cmd.Stdin = bytes.NewReader(patch)
	cmd.Env = filteredChildEnv(os.Environ())
	return cmd, nil
}

func filteredChildEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key == "GH_TOKEN" ||
			strings.HasPrefix(key, "GITHUB_") ||
			strings.HasPrefix(key, "DIFFOTTER_GITHUB_") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// splitCommand parses a command line respecting single and double quotes
// without invoking a shell.
func splitCommand(input string) ([]string, error) {
	var args []string
	var buf strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	tokenStarted := false

	for i := 0; i < len(input); i++ {
		c := input[i]
		if escaped {
			buf.WriteByte(c)
			escaped = false
			tokenStarted = true
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			tokenStarted = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			tokenStarted = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			tokenStarted = true
			continue
		}
		if (c == ' ' || c == '\t' || c == '\n' || c == '\r') && !inSingle && !inDouble {
			if tokenStarted {
				args = append(args, buf.String())
				buf.Reset()
				tokenStarted = false
			}
			continue
		}
		buf.WriteByte(c)
		tokenStarted = true
	}
	if escaped {
		return nil, errors.New("trailing escape character")
	}
	if inSingle || inDouble {
		return nil, errors.New("unterminated quote")
	}
	if tokenStarted {
		args = append(args, buf.String())
	}
	return args, nil
}

// parseMiraOutput decodes Mira's JSON output into a structured result.
func parseMiraOutput(data []byte) (*miraResult, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty output")
	}
	var raw miraResult
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if raw.SchemaVersion != schemaVersion {
		return nil, fmt.Errorf("unsupported schema version %d (want %d)", raw.SchemaVersion, schemaVersion)
	}
	return &raw, nil
}

func translateSeverity(s string) (review.Severity, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "error":
		return review.SeverityError, true
	case "warning":
		return review.SeverityWarning, true
	case "info":
		return review.SeverityInfo, true
	default:
		return "", false
	}
}

func translateSide(s string) (review.Side, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "new":
		return review.SideNew, true
	case "old":
		return review.SideOld, true
	default:
		return "", false
	}
}

type miraResult struct {
	SchemaVersion     int           `json:"schema_version"`
	Status            string        `json:"status"`
	Findings          []miraFinding `json:"findings"`
	Coverage          miraCoverage  `json:"coverage"`
	IncompleteReasons []string      `json:"incomplete_reasons,omitempty"`
}

type miraFinding struct {
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Message   string `json:"message"`
	File      string `json:"file"`
	Side      string `json:"side"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type miraCoverage struct {
	FilesSeen     int           `json:"files_seen"`
	FilesAnalyzed int           `json:"files_analyzed"`
	Skipped       []miraSkipped `json:"skipped,omitempty"`
}

type miraSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}
