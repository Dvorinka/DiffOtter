// Package localcommand implements a DiffOtter-owned review provider that runs
// an operator-configured local command (read-only, no forge write credentials),
// parses its JSON output through deterministic validation rules, and returns
// engine.Candidate objects that the DiffOtter engine validates, anchors, and
// deduplicates. The provider is a translation boundary, not a publisher: it
// emits publication.state: "not_requested" and never writes to a forge.
//
// Local-command provider output (schemaVersion 1):
//
//	{
//	  "schemaVersion": 1,
//	  "status": "completed|incomplete|failed",
//	  "findings": [
//	    {
//	      "severity": "error|warning|info",
//	      "category": "string",
//	      "message": "string",
//	      "file": "repo/relative/path",
//	      "side": "new|old",
//	      "startLine": 1,
//	      "endLine": 1
//	    }
//	  ],
//	  "coverage": {
//	    "filesSeen": 5,
//	    "filesAnalyzed": 4,
//	    "skipped": [
//	      {"path": "binary.png", "reason": "binary"}
//	    ]
//	  },
//	  "incompleteReasons": ["reason"]
//	}
//
// Translation rules:
//
//   - Unrecognized schema versions, statuses, severities, sides, or malformed
//     provider fields fail translation as an error returned from Review (engine
//     maps it to state "failed").
//   - status "failed" fails closed as an error returned from Review; status
//     "incomplete" always emits at least one non-empty incomplete reason.
//   - An evidence anchor is accepted only when its path resolves in the captured
//     snapshot, its side is known, and its line range lies within a visible
//     changed hunk on that side. Anchor validation is performed by the engine,
//     not trusted from the command. Findings with unresolvable anchors are
//     dropped by the engine and reported in incompleteReasons.
//   - Files the command reports as unreviewed or excluded are surfaced as
//     incomplete reasons (provider_skipped). The provider cannot merge command
//     coverage into snapshot coverage; the engine computes coverage from the
//     snapshot.
//   - Command-specific IDs and confidence values are provider metadata and do
//     not replace DiffOtter's finding ID or severity.
package localcommand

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
	// DefaultCommand is intentionally empty: operators configure the local
	// command explicitly through --local-command or Config.Command.
	DefaultCommand = ""
	// DefaultTimeout is the default command timeout.
	DefaultTimeout = 60 * time.Second
	// schemaVersion is the local-command output schema version accepted.
	schemaVersion = 1
	// maxOutputBytes bounds command stdout parsed as the JSON contract.
	maxOutputBytes = 2 * 1024 * 1024
	// maxStderrBytes bounds captured stderr included in error messages.
	maxStderrBytes = 64 * 1024
)

// ErrEmptyPatch reports that a local-command review request supplied an empty patch.
var ErrEmptyPatch = errors.New("local-command: empty patch")

// Config configures the local-command provider.
type Config struct {
	// Command is the local review command to run. It is required.
	Command string
	// Args optionally supplies explicit command arguments. When set, Command is
	// used directly as the executable path without quote splitting.
	Args []string
	// Timeout is the command timeout. Defaults to DefaultTimeout.
	Timeout time.Duration
}

// Adapter translates local-command review output into DiffOtter provider candidates.
type Adapter struct {
	command string
	args    []string
	timeout time.Duration
}

// New creates a local-command provider from config. Zero timeout uses the default.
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
	if a.command == "" {
		return "local-command"
	}
	return "local-command:" + a.command
}

// Review runs the configured local command with the snapshot patch on stdin and
// translates its JSON output into engine.Candidate objects.
func (a *Adapter) Review(ctx context.Context, req engine.Request) (engine.Response, error) {
	if len(req.Patch) == 0 {
		return engine.Response{}, ErrEmptyPatch
	}
	if !utf8.Valid(req.Patch) {
		return engine.Response{}, errors.New("local-command: patch is not valid UTF-8")
	}
	if strings.TrimSpace(a.command) == "" {
		return engine.Response{}, errors.New("local-command: command is empty")
	}

	runCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	cmd, err := a.localCommand(runCtx, req.Patch)
	if err != nil {
		return engine.Response{}, err
	}
	stdout := newBoundedBuffer(maxOutputBytes + 1)
	stderr := newBoundedBuffer(maxStderrBytes)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return engine.Response{}, fmt.Errorf("local-command timed out: %w", runCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			errText := strings.TrimSpace(string(stderr.Bytes()))
			if errText != "" {
				return engine.Response{}, fmt.Errorf("local-command command failed (exit %d): %s", exitErr.ExitCode(), errText)
			}
			return engine.Response{}, fmt.Errorf("local-command command failed (exit %d)", exitErr.ExitCode())
		}
		return engine.Response{}, fmt.Errorf("local-command command error: %v", err)
	}
	out := stdout.Bytes()
	if len(out) > maxOutputBytes {
		return engine.Response{}, fmt.Errorf("local-command output exceeds %d bytes", maxOutputBytes)
	}

	result, err := parseOutput(out)
	if err != nil {
		return engine.Response{}, fmt.Errorf("local-command output: %v", err)
	}

	reasons := make([]string, 0, len(result.IncompleteReasons)+len(result.Coverage.Skipped)+1)
	for _, r := range result.IncompleteReasons {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			reasons = append(reasons, trimmed)
		}
	}
	if result.Status == "failed" {
		if len(reasons) > 0 {
			return engine.Response{}, fmt.Errorf("local-command reported status failed: %s", strings.Join(reasons, "; "))
		}
		return engine.Response{}, errors.New("local-command reported status failed")
	}

	candidates := make([]engine.Candidate, 0, len(result.Findings))
	for _, f := range result.Findings {
		severity, ok := translateSeverity(f.Severity)
		if !ok {
			return engine.Response{}, fmt.Errorf("local-command: unrecognized severity %q in finding for %s", f.Severity, f.File)
		}
		if strings.TrimSpace(f.Category) == "" {
			return engine.Response{}, fmt.Errorf("local-command: missing category in finding for %s", f.File)
		}
		if strings.TrimSpace(f.Message) == "" {
			return engine.Response{}, fmt.Errorf("local-command: missing message in finding for %s", f.File)
		}
		side, ok := translateSide(f.Side)
		if !ok {
			return engine.Response{}, fmt.Errorf("local-command: unrecognized side %q in finding for %s", f.Side, f.File)
		}
		if f.StartLine < 1 {
			return engine.Response{}, fmt.Errorf("local-command: startLine must be >= 1 in finding for %s", f.File)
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
	// snapshot coverage from the capture; command-reported skips are additive
	// signals that the engine records as incomplete reasons.
	for _, skip := range result.Coverage.Skipped {
		reason := strings.TrimSpace(skip.Reason)
		if reason == "" {
			reason = "provider_skipped"
		}
		path := strings.TrimSpace(skip.Path)
		if path != "" {
			reasons = append(reasons, fmt.Sprintf("provider_skipped: %s (%s)", path, reason))
		}
	}
	if result.Status == "incomplete" && len(reasons) == 0 {
		reasons = append(reasons, "local-command reported status incomplete")
	}

	return engine.Response{
		Findings:          candidates,
		IncompleteReasons: reasons,
	}, nil
}

// localCommand builds the exec.Cmd that runs the local command with the patch
// on stdin and without forge, operator, or database credentials in its environment.
func (a *Adapter) localCommand(ctx context.Context, patch []byte) (*exec.Cmd, error) {
	var parts []string
	if len(a.args) > 0 {
		parts = append([]string{a.command}, a.args...)
	} else {
		var err error
		parts, err = splitCommand(a.command)
		if err != nil {
			return nil, fmt.Errorf("local-command command: %w", err)
		}
	}
	if len(parts) == 0 {
		return nil, errors.New("local-command command is empty")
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
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "DIFFOTTER_") ||
			upper == "GH_TOKEN" ||
			strings.HasPrefix(upper, "GITHUB_") ||
			strings.HasPrefix(upper, "GITLAB_") ||
			strings.HasPrefix(upper, "BITBUCKET_") ||
			strings.HasPrefix(upper, "FORGEJO_") ||
			strings.HasPrefix(upper, "AZURE_DEVOPS_") ||
			strings.HasPrefix(upper, "AZDO_") ||
			strings.HasPrefix(upper, "PARCELOT_") ||
			upper == "DATABASE_URL" ||
			upper == "PGPASSWORD" {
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

// parseOutput decodes local-command JSON output into a structured result.
func parseOutput(data []byte) (*outputResult, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty output")
	}
	var raw outputResult
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if raw.SchemaVersion != schemaVersion {
		return nil, fmt.Errorf("unsupported schema version %d (want %d)", raw.SchemaVersion, schemaVersion)
	}
	raw.Status = strings.ToLower(strings.TrimSpace(raw.Status))
	switch raw.Status {
	case "completed", "incomplete", "failed":
	default:
		return nil, fmt.Errorf("unrecognized status %q (want completed, incomplete, or failed)", raw.Status)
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

type outputResult struct {
	SchemaVersion     int             `json:"schemaVersion"`
	Status            string          `json:"status"`
	Findings          []outputFinding `json:"findings"`
	Coverage          outputCoverage  `json:"coverage"`
	IncompleteReasons []string        `json:"incompleteReasons,omitempty"`
}

type outputFinding struct {
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Message   string `json:"message"`
	File      string `json:"file"`
	Side      string `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

type outputCoverage struct {
	FilesSeen     int             `json:"filesSeen"`
	FilesAnalyzed int             `json:"filesAnalyzed"`
	Skipped       []outputSkipped `json:"skipped,omitempty"`
}

type outputSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type boundedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func newBoundedBuffer(limit int) *boundedBuffer {
	return &boundedBuffer{limit: limit}
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if remaining := b.limit - b.buf.Len(); remaining > 0 {
		if len(p) <= remaining {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:remaining])
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) Bytes() []byte {
	return b.buf.Bytes()
}
