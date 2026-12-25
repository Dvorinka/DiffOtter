package verify

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Status is the scenario execution outcome.
type Status string

const (
	StatusPass       Status = "pass"
	StatusFail       Status = "fail"
	StatusTimeout    Status = "timeout"
	StatusError      Status = "error"
	StatusIncomplete Status = "incomplete"
)

// Evidence is the deterministic, versioned record of one scenario run. It
// contains no wall-clock fields: repeated identical runs over unchanged
// base/head with identical command output produce byte-identical evidence.
type Evidence struct {
	SchemaVersion int      `json:"schemaVersion"`
	ScenarioID    string   `json:"scenarioId"`
	ScenarioTitle string   `json:"scenarioTitle"`
	Argv          []string `json:"argv"`
	Cwd           string   `json:"cwd"`
	Base          string   `json:"base"`
	Head          string   `json:"head"`
	Status        Status   `json:"status"`
	ExitCode      int      `json:"exitCode"`
	Signal        string   `json:"signal,omitempty"`
	TimedOut      bool     `json:"timedOut"`
	Stdout        string   `json:"stdout"`
	Stderr        string   `json:"stderr"`
	StdoutSHA256  string   `json:"stdoutSha256"`
	StderrSHA256  string   `json:"stderrSha256"`
	StdoutBytes   int      `json:"stdoutBytes"`
	StderrBytes   int      `json:"stderrBytes"`
	StdoutTrunc   bool     `json:"stdoutTruncated"`
	StderrTrunc   bool     `json:"stderrTruncated"`
	StaleHead     bool     `json:"staleHead"`
	Reasons       []string `json:"reasons,omitempty"`
	SnapshotID    string   `json:"snapshotId,omitempty"`
}

// digestHex returns the SHA-256 hex digest of data.
func digestHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// MarshalIndent returns the deterministic indented JSON encoding.
func (e *Evidence) MarshalIndent() ([]byte, error) {
	return json.MarshalIndent(e, "", "  ")
}

// RenderText renders a human-readable summary of the evidence.
func RenderText(e *Evidence) string {
	var b strings.Builder
	fmt.Fprintf(&b, "scenario: %s (%s)\n", e.ScenarioID, e.ScenarioTitle)
	fmt.Fprintf(&b, "argv: %v\n", e.Argv)
	fmt.Fprintf(&b, "base: %s\n", e.Base)
	fmt.Fprintf(&b, "head: %s\n", e.Head)
	fmt.Fprintf(&b, "status: %s\n", e.Status)
	fmt.Fprintf(&b, "exitCode: %d\n", e.ExitCode)
	if e.Signal != "" {
		fmt.Fprintf(&b, "signal: %s\n", e.Signal)
	}
	if e.TimedOut {
		b.WriteString("timedOut: true\n")
	}
	if e.StaleHead {
		b.WriteString("staleHead: true\n")
	}
	if e.StdoutTrunc {
		b.WriteString("stdoutTruncated: true\n")
	}
	if e.StderrTrunc {
		b.WriteString("stderrTruncated: true\n")
	}
	fmt.Fprintf(&b, "stdoutSha256: %s (%d bytes)\n", e.StdoutSHA256, e.StdoutBytes)
	fmt.Fprintf(&b, "stderrSha256: %s (%d bytes)\n", e.StderrSHA256, e.StderrBytes)
	if len(e.Reasons) > 0 {
		reasons := make([]string, len(e.Reasons))
		copy(reasons, e.Reasons)
		sort.Strings(reasons)
		for _, r := range reasons {
			fmt.Fprintf(&b, "reason: %s\n", r)
		}
	}
	if e.Stdout != "" {
		b.WriteString("--- stdout ---\n")
		b.WriteString(e.Stdout)
		if !strings.HasSuffix(e.Stdout, "\n") {
			b.WriteString("\n")
		}
	}
	if e.Stderr != "" {
		b.WriteString("--- stderr ---\n")
		b.WriteString(e.Stderr)
		if !strings.HasSuffix(e.Stderr, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// WriteEvidence writes evidence to w as indented JSON.
func WriteEvidence(w io.Writer, e *Evidence) error {
	data, err := e.MarshalIndent()
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}
