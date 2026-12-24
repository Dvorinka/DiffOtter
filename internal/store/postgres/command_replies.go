package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const commandReplyColumns = `id, forge, repository_id, pull_number, comment_id, head_sha, command, finding_id, outcome, state, reply_body, idempotency_key, external_id, external_url, reconciled, attempts, claim_expires_at, last_error, created_at, updated_at`

func scanCommandReply(scan func(...any) error) (*store.CommandReply, error) {
	cr := &store.CommandReply{}
	var idempotencyKey sql.NullString
	var claimExpiresAt sql.NullTime
	if err := scan(&cr.ID, &cr.Forge, &cr.RepositoryID, &cr.PullNumber, &cr.CommentID, &cr.HeadSHA,
		&cr.Command, &cr.FindingID, &cr.Outcome, &cr.State, &cr.ReplyBody, &idempotencyKey,
		&cr.ExternalID, &cr.ExternalURL, &cr.Reconciled, &cr.Attempts, &claimExpiresAt,
		&cr.LastError, &cr.CreatedAt, &cr.UpdatedAt); err != nil {
		return nil, err
	}
	if idempotencyKey.Valid {
		cr.IdempotencyKey = idempotencyKey.String
	}
	if claimExpiresAt.Valid {
		t := claimExpiresAt.Time
		cr.ClaimExpiresAt = &t
	}
	return cr, nil
}

func validCommandReplyCandidate(c *store.CommandReply) error {
	if c == nil || c.RepositoryID == "" || c.PullNumber <= 0 || c.CommentID <= 0 ||
		c.HeadSHA == "" || c.Command == "" || c.Outcome == "" || c.State == "" {
		return fmt.Errorf("%w: invalid command reply", store.ErrInvalidInput)
	}
	return nil
}

// ClaimCommandReply atomically inserts or reclaims a command reply claim
// keyed by idempotency_key, mirroring the publish intent claim semantics: an
// active pending claim or published row is returned with claimed=false, and
// expired pending, unknown and failed rows are reclaimed for another attempt.
func (s *Store) ClaimCommandReply(ctx context.Context, candidate *store.CommandReply, claimExpiry time.Duration) (*store.CommandReply, bool, error) {
	if err := validCommandReplyCandidate(candidate); err != nil {
		return nil, false, err
	}
	if candidate.IdempotencyKey == "" || claimExpiry <= 0 {
		return nil, false, fmt.Errorf("%w: invalid command reply claim", store.ErrInvalidInput)
	}
	for tries := 0; tries < 5; tries++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, false, fmt.Errorf("begin command reply claim: %w", err)
		}
		existing, err := scanCommandReply(tx.QueryRowContext(ctx,
			`SELECT `+commandReplyColumns+` FROM command_replies WHERE idempotency_key=$1 FOR UPDATE`,
			candidate.IdempotencyKey).Scan)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("lookup command reply claim: %w", err)
		}
		if errors.Is(err, sql.ErrNoRows) {
			id := candidate.ID
			if id == "" {
				id = store.NewID("cr")
			}
			now := time.Now().UTC()
			claimExpiresAt := now.Add(claimExpiry)
			inserted, insertErr := scanCommandReply(tx.QueryRowContext(ctx,
				`INSERT INTO command_replies (id, forge, repository_id, pull_number, comment_id, head_sha, command, finding_id, outcome, state, reply_body, idempotency_key, external_id, external_url, reconciled, attempts, claim_expires_at, last_error, created_at, updated_at)
				 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,'','',FALSE,1,$12,'',$13,$13)
				 ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
				 RETURNING `+commandReplyColumns,
				id, candidate.Forge, candidate.RepositoryID, candidate.PullNumber, candidate.CommentID,
				candidate.HeadSHA, candidate.Command, candidate.FindingID, candidate.Outcome,
				candidate.ReplyBody, candidate.IdempotencyKey, claimExpiresAt, now).Scan)
			if errors.Is(insertErr, sql.ErrNoRows) {
				_ = tx.Rollback()
				continue
			}
			if insertErr != nil {
				_ = tx.Rollback()
				return nil, false, fmt.Errorf("create command reply claim: %w", insertErr)
			}
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit command reply claim: %w", err)
			}
			return inserted, true, nil
		}
		now := time.Now().UTC()
		switch existing.State {
		case store.CommandReplyStatePublished:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit command reply claim lookup: %w", err)
			}
			return existing, false, nil
		case store.CommandReplyStatePending:
			if existing.ClaimExpiresAt != nil && now.Before(*existing.ClaimExpiresAt) {
				if err := tx.Commit(); err != nil {
					return nil, false, fmt.Errorf("commit command reply claim lookup: %w", err)
				}
				return existing, false, nil
			}
		case store.CommandReplyStateUnknown, store.CommandReplyStateFailed:
		default:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit command reply claim lookup: %w", err)
			}
			return existing, false, nil
		}
		claimed, err := scanCommandReply(tx.QueryRowContext(ctx,
			`UPDATE command_replies
			 SET state='pending', attempts=attempts+1, claim_expires_at=$2, last_error='', updated_at=$3
			 WHERE id=$1
			 RETURNING `+commandReplyColumns,
			existing.ID, now.Add(claimExpiry), now).Scan)
		if err != nil {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("reclaim command reply: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, false, fmt.Errorf("commit command reply reclaim: %w", err)
		}
		return claimed, true, nil
	}
	return nil, false, fmt.Errorf("command reply claim contention: %w", store.ErrConflict)
}

// FinishCommandReply updates a claimed pending reply only when its attempt
// still matches, clearing the claim lease and storing the outcome.
func (s *Store) FinishCommandReply(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.CommandReply, error) {
	switch state {
	case store.CommandReplyStatePublished, store.CommandReplyStateFailed, store.CommandReplyStateUnknown, store.CommandReplyStateSuperseded:
	default:
		return nil, fmt.Errorf("%w: unsupported command reply finish state %q", store.ErrInvalidInput, state)
	}
	now := time.Now().UTC()
	out, err := scanCommandReply(s.db.QueryRowContext(ctx,
		`UPDATE command_replies
		 SET state=$3, external_id=$4, external_url=$5, last_error=$6, reconciled=$7,
		     claim_expires_at=NULL, updated_at=$8
		 WHERE id=$1 AND attempts=$2 AND state='pending'
		 RETURNING `+commandReplyColumns,
		id, attempt, state, externalID, externalURL, lastError, reconciled, now).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrClaimLost
	}
	if err != nil {
		return nil, fmt.Errorf("finish command reply: %w", err)
	}
	return out, nil
}

// RecordCommandReply inserts a terminal local outcome such as a previewed
// reply recorded while publishing gates are closed. When the idempotency key
// already exists, the existing row is returned instead of a duplicate.
func (s *Store) RecordCommandReply(ctx context.Context, reply *store.CommandReply) (*store.CommandReply, error) {
	if err := validCommandReplyCandidate(reply); err != nil {
		return nil, err
	}
	if reply.ID == "" {
		reply.ID = store.NewID("cr")
	}
	now := time.Now().UTC()
	var idempotencyKey any
	if reply.IdempotencyKey != "" {
		idempotencyKey = reply.IdempotencyKey
	}
	out, err := scanCommandReply(s.db.QueryRowContext(ctx,
		`INSERT INTO command_replies (id, forge, repository_id, pull_number, comment_id, head_sha, command, finding_id, outcome, state, reply_body, idempotency_key, external_id, external_url, reconciled, attempts, claim_expires_at, last_error, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULL,$17,$18,$18)
		 ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		 RETURNING `+commandReplyColumns,
		reply.ID, reply.Forge, reply.RepositoryID, reply.PullNumber, reply.CommentID, reply.HeadSHA,
		reply.Command, reply.FindingID, reply.Outcome, reply.State, reply.ReplyBody, idempotencyKey,
		reply.ExternalID, reply.ExternalURL, reply.Reconciled, reply.Attempts, reply.LastError, now).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		existing, selectErr := scanCommandReply(s.db.QueryRowContext(ctx,
			`SELECT `+commandReplyColumns+` FROM command_replies WHERE idempotency_key=$1`,
			reply.IdempotencyKey).Scan)
		if selectErr != nil {
			return nil, fmt.Errorf("record command reply: existing row lookup: %w", selectErr)
		}
		return existing, nil
	}
	if err != nil {
		return nil, fmt.Errorf("record command reply: %w", err)
	}
	return out, nil
}

// ListCommandReplies returns the recorded replies for one pull request,
// newest first, bounded to 200 rows.
func (s *Store) ListCommandReplies(ctx context.Context, repositoryID store.ID, pullNumber int64) ([]*store.CommandReply, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+commandReplyColumns+` FROM command_replies WHERE repository_id=$1 AND pull_number=$2 ORDER BY created_at DESC LIMIT 200`,
		repositoryID, pullNumber)
	if err != nil {
		return nil, fmt.Errorf("list command replies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.CommandReply, 0)
	for rows.Next() {
		cr, err := scanCommandReply(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan command reply: %w", err)
		}
		out = append(out, cr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate command replies: %w", err)
	}
	return out, nil
}

var _ store.CommandReplyStore = (*Store)(nil)
