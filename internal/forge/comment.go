package forge

import (
	"context"
	"fmt"
	"strings"
)

// CommandReplyMarker embeds a bounded idempotency identifier in a PR comment
// reply so redelivered or retried commands never produce duplicate comments.
// The marker is keyed by the forge comment ID, the command, the reviewed head
// and the optional finding ID. Comment text never reaches the marker: the
// finding ID is validated by the command parser before it can appear here.
func CommandReplyMarker(commentID int64, command, headSHA, findingID string) string {
	head := headSHA
	if len(head) > 12 {
		head = head[:12]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- diffotter:cmd=%d:%s:%s", commentID, command, head)
	if findingID != "" {
		fmt.Fprintf(&b, ":f=%s", findingID)
	}
	b.WriteString(" -->")
	return b.String()
}

// IssueCommentReplier is the optional forge capability for posting one
// idempotent issue/PR comment reply. Adapters that do not implement it fail
// closed: the worker records a local preview outcome instead of writing
// externally. Implementations must reconcile on the marker before creating a
// comment so ambiguous write outcomes never duplicate replies.
type IssueCommentReplier interface {
	ReconcileIssueComment(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, expectedHead, marker, body string) (*PublishOutcome, error)
}
