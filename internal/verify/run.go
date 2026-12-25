package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// RunOptions controls one scenario execution.
type RunOptions struct {
	Repo         string
	ConfigPath   string
	ScenarioID   string
	Base         string // explicit base ref; empty means derive
	ExpectHead   string // expected head SHA; empty means no check
	AllowNetwork bool
	SnapshotID   string
	SnapshotBase string
	SnapshotHead string
}

// boundedBuffer captures up to maxBytes of a stream and reports truncation.
type boundedBuffer struct {
	buf       bytes.Buffer
	maxBytes  int
	truncated bool
	total     int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.total += len(p)
	remaining := b.maxBytes - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *boundedBuffer) Bytes() []byte {
	return b.buf.Bytes()
}

// Run executes one configured scenario and returns deterministic evidence.
// The command argv is passed directly to exec with no shell interpretation.
// Output is captured with per-stream caps; the process is killed on timeout.
// HEAD is re-checked after the run; if it moved the evidence is marked
// staleHead and the status is never pass.
func Run(ctx context.Context, opts RunOptions) (*Evidence, error) {
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = "."
	}
	abs, err := filepathAbs(repo)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve repo path: %v", ErrInvalidConfig, err)
	}
	g := Git{Dir: abs}
	if err := g.RequireRepository(); err != nil {
		return nil, err
	}
	root, err := g.RepoRoot()
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}

	// Resolve head deterministically before running anything.
	head, err := g.HeadSHA()
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}

	// Resolve base: explicit --base, else stored snapshot base, else
	// merge-base with HEAD~1 (deterministic for a linear history).
	var base string
	switch {
	case strings.TrimSpace(opts.Base) != "":
		base, err = g.ResolveRef(opts.Base)
		if err != nil {
			return nil, err
		}
	case strings.TrimSpace(opts.SnapshotBase) != "":
		base = strings.TrimSpace(opts.SnapshotBase)
	default:
		base, err = g.MergeBase(head, "HEAD~1")
		if err != nil {
			// Single-commit repository: base is the empty tree marker.
			base = head
		}
	}

	// Stale-head refusal before running: expected head or stored snapshot
	// head must match the current checkout.
	if opts.ExpectHead != "" && strings.TrimSpace(opts.ExpectHead) != head {
		return nil, fmt.Errorf("%w: expected head %s but checkout is at %s", ErrStaleHead, strings.TrimSpace(opts.ExpectHead), head)
	}
	if opts.SnapshotHead != "" && strings.TrimSpace(opts.SnapshotHead) != head {
		return nil, fmt.Errorf("%w: stored snapshot head %s does not match checkout head %s", ErrStaleHead, strings.TrimSpace(opts.SnapshotHead), head)
	}

	// Load and validate config.
	cfg, err := LoadConfig(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	scenario, err := cfg.FindScenario(opts.ScenarioID)
	if err != nil {
		return nil, err
	}

	// Network refusal: network=true requires explicit --allow-network.
	if scenario.Network && !opts.AllowNetwork {
		return nil, fmt.Errorf("%w: scenario %q declares network=true but --allow-network was not passed", ErrNotAllowed, scenario.ID)
	}

	// Resolve working directory inside the repository.
	cwd, err := g.ResolveCwd(root, scenario.Cwd)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}

	// Execute the scenario.
	redactor := NewRedactor()
	evidence := &Evidence{
		SchemaVersion: SchemaVersion,
		ScenarioID:    scenario.ID,
		ScenarioTitle: scenario.Title,
		Argv:          scenario.Argv,
		Cwd:           scenario.Cwd,
		Base:          base,
		Head:          head,
		SnapshotID:    opts.SnapshotID,
	}

	timeout := time.Duration(scenario.TimeoutSeconds) * time.Second
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, scenario.Argv[0], scenario.Argv[1:]...)
	cmd.Dir = cwd
	// The child inherits the operator environment; evidence redacts outputs.
	cmd.Env = os.Environ()
	// Bound the wait for I/O pipes after the process is killed on timeout:
	// grandchild processes may inherit pipes and keep them open.
	cmd.WaitDelay = 5 * time.Second

	stdoutBuf := &boundedBuffer{maxBytes: scenario.MaxOutputBytes}
	stderrBuf := &boundedBuffer{maxBytes: scenario.MaxOutputBytes}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	runErr := cmd.Run()

	// Capture raw bytes for digests (pre-redaction) and redacted text.
	rawStdout := stdoutBuf.Bytes()
	rawStderr := stderrBuf.Bytes()
	evidence.StdoutBytes = stdoutBuf.total
	evidence.StderrBytes = stderrBuf.total
	evidence.StdoutTrunc = stdoutBuf.truncated
	evidence.StderrTrunc = stderrBuf.truncated
	evidence.StdoutSHA256 = digestHex(rawStdout)
	evidence.StderrSHA256 = digestHex(rawStderr)
	evidence.Stdout = redactor.Redact(string(rawStdout))
	evidence.Stderr = redactor.Redact(string(rawStderr))

	// Determine exit status.
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	evidence.TimedOut = timedOut

	switch {
	case timedOut:
		evidence.Status = StatusTimeout
		evidence.ExitCode = -1
		evidence.Reasons = append(evidence.Reasons, fmt.Sprintf("scenario exceeded timeout of %d seconds and was killed", scenario.TimeoutSeconds))
	case runErr != nil:
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			evidence.ExitCode = exitErr.ExitCode()
			if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				evidence.Signal = status.Signal().String()
			}
			evidence.Status = StatusFail
			evidence.Reasons = append(evidence.Reasons, fmt.Sprintf("command exited with code %d", evidence.ExitCode))
		} else {
			evidence.Status = StatusError
			evidence.ExitCode = -1
			evidence.Reasons = append(evidence.Reasons, fmt.Sprintf("command failed to start: %v", redactError(runErr, redactor)))
		}
	default:
		evidence.Status = StatusPass
		evidence.ExitCode = 0
	}

	// Re-check HEAD after the run. If it moved, mark stale and never pass.
	afterHead, afterErr := g.HeadSHA()
	if afterErr == nil && afterHead != head {
		evidence.StaleHead = true
		evidence.Status = StatusIncomplete
		evidence.Reasons = append(evidence.Reasons, fmt.Sprintf("HEAD moved during run from %s to %s", head, afterHead))
	}

	return evidence, nil
}

// redactError replaces secret-like content in an error message.
func redactError(err error, r *Redactor) string {
	return r.Redact(err.Error())
}

// filepathAbs is a seam for tests.
var filepathAbs = filepath.Abs

// ExitCodeForEvidence maps an evidence status to the CLI exit code:
// 0 pass, 1 fail/timeout/stale/error/incomplete, 2 invalid input/config.
func ExitCodeForEvidence(e *Evidence) int {
	if e == nil {
		return 2
	}
	switch e.Status {
	case StatusPass:
		if e.StaleHead {
			return 1
		}
		return 0
	default:
		return 1
	}
}

// WriteOutput writes evidence to the given path (only on explicit request)
// or returns the bytes for stdout.
func WriteOutput(path string, e *Evidence, format string) error {
	var data []byte
	var err error
	if format == "json" {
		data, err = e.MarshalIndent()
		if err != nil {
			return err
		}
		data = append(data, '\n')
	} else {
		data = []byte(RenderText(e))
	}
	if path == "" {
		return nil
	}
	return os.WriteFile(path, data, 0o644)
}
