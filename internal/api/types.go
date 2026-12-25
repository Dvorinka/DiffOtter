// Package api defines the DiffOtter read API contract: request/response
// types, validation, and fixtures for the authenticated, paginated,
// workspace-authorized read endpoints described in docs/ARCHITECTURE.md
// and api/openapi.yaml.
//
// These types are stdlib-only so the package compiles offline without a
// Postgres or HTTP server dependency. They are the machine contract for the
// shadow-mode read API planned for R02-01.
package api

// Mode is the snapshot capture mode.
type Mode string

const (
	ModeWorkingTree Mode = "working_tree"
	ModeStaged      Mode = "staged"
	ModeBase        Mode = "base"
)

// Valid reports whether m is a known snapshot mode.
func (m Mode) Valid() bool {
	switch m {
	case ModeWorkingTree, ModeStaged, ModeBase:
		return true
	}
	return false
}

// State is the durable processing state of a run.
type State string

const (
	StatePending    State = "pending"
	StateCompleted  State = "completed"
	StateIncomplete State = "incomplete"
	StateFailed     State = "failed"
	StateSuperseded State = "superseded"
	StateCanceled   State = "canceled"
)

// Valid reports whether s is a known run state.
func (s State) Valid() bool {
	switch s {
	case StatePending, StateCompleted, StateIncomplete, StateFailed, StateSuperseded, StateCanceled:
		return true
	}
	return false
}

// Verdict is the policy conclusion of a completed run.
type Verdict string

const (
	VerdictUnknown        Verdict = "unknown"
	VerdictClean          Verdict = "clean"
	VerdictNeedsAttention Verdict = "needs_attention"
)

// Valid reports whether v is a known verdict.
func (v Verdict) Valid() bool {
	switch v {
	case VerdictUnknown, VerdictClean, VerdictNeedsAttention:
		return true
	}
	return false
}

// Severity is a finding's priority.
type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Valid reports whether sev is a known severity.
func (sev Severity) Valid() bool {
	switch sev {
	case SeverityInfo, SeverityWarning, SeverityError:
		return true
	}
	return false
}

// Side selects the old or new side of a snapshot for an evidence anchor.
type Side string

const (
	SideOld Side = "old"
	SideNew Side = "new"
)

// Valid reports whether side is old or new.
func (side Side) Valid() bool {
	switch side {
	case SideOld, SideNew:
		return true
	}
	return false
}

// RepositorySelection is how a GitHub App installation scopes repository access.
type RepositorySelection string

const (
	RepositorySelectionAll      RepositorySelection = "all"
	RepositorySelectionSelected RepositorySelection = "selected"
)

// Valid reports whether sel is a known repository selection.
func (sel RepositorySelection) Valid() bool {
	switch sel {
	case RepositorySelectionAll, RepositorySelectionSelected:
		return true
	}
	return false
}

// AccessState is the access state of an installation or repository.
type AccessState string

const (
	InstallationActive    AccessState = "active"
	InstallationSuspended AccessState = "suspended"
	InstallationDeleted   AccessState = "deleted"
	InstallationUnknown   AccessState = "unknown"

	RepositoryActive   AccessState = "active"
	RepositoryInactive AccessState = "inactive"
	RepositoryUnknown  AccessState = "unknown"
)

var validAccessStateStrings = []string{
	string(InstallationActive),
	string(InstallationSuspended),
	string(InstallationDeleted),
	string(RepositoryActive),
	string(RepositoryInactive),
	string(InstallationUnknown),
	string(RepositoryUnknown),
}

// Valid reports whether as is a known access state.
func (as AccessState) Valid() bool {
	s := string(as)
	for _, v := range validAccessStateStrings {
		if s == v {
			return true
		}
	}
	return false
}
