package store

import (
	"context"
	"strconv"
	"time"
)

// Command reply outcomes record what a /diffotter explain/why/summarize/help
// command deterministically produced.
const (
	// CommandOutcomeAnswered means the reply answers from the stored run,
	// snapshot, policy and finding evidence for the exact current head.
	CommandOutcomeAnswered = "answered"
	// CommandOutcomeHelp means the reply is the deterministic command guide.
	CommandOutcomeHelp = "help"
	// CommandOutcomeFindingNotFound means the requested finding ID does not
	// exist in the completed run for the current head.
	CommandOutcomeFindingNotFound = "finding_not_found"
	// CommandOutcomeNoCompletedRun means no completed run is stored for the
	// exact current head of the pull request.
	CommandOutcomeNoCompletedRun = "no_completed_run"
	// CommandOutcomeStaleHead means stored snapshots exist for the pull
	// request but none matches the current live head.
	CommandOutcomeStaleHead = "stale_head"
)

// CommandReply states. They deliberately reuse the publish intent vocabulary:
// previewed (recorded locally, never written externally), pending (claimed
// before the write), published, failed (definite refusal, safe to retry) and
// unknown (ambiguous outcome after a write was attempted).
const (
	CommandReplyStatePreviewed  = PublishStatePreviewed
	CommandReplyStatePending    = PublishStatePending
	CommandReplyStatePublished  = PublishStatePublished
	CommandReplyStateFailed     = PublishStateFailed
	CommandReplyStateUnknown    = PublishStateUnknown
	CommandReplyStateSuperseded = PublishStateSuperseded
)

// CommandReply records one deterministic answer to an authorized PR comment
// command, keyed by repository, pull request, comment, head, command and
// finding. It is the local audit and idempotency record for the reply: when
// publishing gates are closed the row keeps the exact body that would have
// been posted with a clear skipped reason, and when they are open it fences
// the single external write.
type CommandReply struct {
	ID             ID         `json:"id"`
	Forge          string     `json:"forge,omitempty"`
	RepositoryID   ID         `json:"repositoryId"`
	PullNumber     int64      `json:"pullNumber"`
	CommentID      int64      `json:"commentId"`
	HeadSHA        string     `json:"headSha"`
	Command        string     `json:"command"`
	FindingID      string     `json:"findingId,omitempty"`
	Outcome        string     `json:"outcome"`
	State          string     `json:"state"`
	ReplyBody      string     `json:"replyBody"`
	IdempotencyKey string     `json:"idempotencyKey,omitempty"`
	ExternalID     string     `json:"externalId,omitempty"`
	ExternalURL    string     `json:"externalUrl,omitempty"`
	Reconciled     bool       `json:"reconciled,omitempty"`
	Attempts       int        `json:"attempts,omitempty"`
	ClaimExpiresAt *time.Time `json:"claimExpiresAt,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// CommandReplyIdempotencyKey identifies one command reply uniquely: the forge
// comment ID already scopes repo and pull request on GitHub, and the head,
// command and finding ID complete the key so a redelivered or edited command
// can never collide with a different answer.
func CommandReplyIdempotencyKey(forgeName string, commentID int64, headSHA, command, findingID string) string {
	return forgeName + ":cmd:" + strconv.FormatInt(commentID, 10) + ":" + headSHA + ":" + command + ":" + findingID
}

// CommandReplyStore is the additive persistence surface for PR command
// replies. It is separate from Store so existing store implementations and
// test fakes do not need to support command replies; the worker fails closed
// (local outcome line plus audit event only) when it is absent.
type CommandReplyStore interface {
	// ClaimCommandReply atomically inserts or reclaims a reply claim keyed by
	// IdempotencyKey. It returns claimed=true when the caller owns the fresh
	// pending claim, and false for an active claim or published row. Expired
	// pending, unknown and failed rows are reclaimed for another attempt.
	ClaimCommandReply(ctx context.Context, candidate *CommandReply, claimExpiry time.Duration) (*CommandReply, bool, error)
	// FinishCommandReply fences on the claimed attempt, clears the claim
	// lease and stores the terminal or retryable outcome.
	FinishCommandReply(ctx context.Context, id ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*CommandReply, error)
	// RecordCommandReply inserts a terminal local outcome (for example a
	// previewed reply when publishing gates are closed). When the idempotency
	// key already exists it returns the existing row instead of duplicating.
	RecordCommandReply(ctx context.Context, reply *CommandReply) (*CommandReply, error)
	// ListCommandReplies returns the recorded replies for one pull request,
	// newest first, bounded to 200 rows.
	ListCommandReplies(ctx context.Context, repositoryID ID, pullNumber int64) ([]*CommandReply, error)
}
