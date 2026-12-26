package store

// ChangeEvent is a bounded, secret-free invalidation notification published
// after a store mutation. It carries only entity identifiers and an event
// type; never raw source, messages, credentials, or user content.
type ChangeEvent struct {
	Type         string
	WorkspaceID  ID
	RepositoryID ID
	SnapshotID   ID
	RunID        ID
	FindingID    ID
}

// Event type identifiers emitted by the Postgres and in-memory stores.
const (
	EventSnapshotCaptured          = "snapshot.captured"
	EventSnapshotUpdated           = "snapshot.updated"
	EventRunUpdated                = "run.updated"
	EventFindingDispositionUpdated = "finding.disposition.updated"
	EventLocalCheckoutChanged      = "local.checkout.changed"
)

// EventSink receives store change events. It must not block or panic.
type EventSink func(ChangeEvent)
