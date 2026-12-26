package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const publishIntentColumns = `id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at`

func scanPublishIntent(scan func(...any) error) (*store.PublishIntent, error) {
	pi := &store.PublishIntent{}
	var actorID, idempotencyKey sql.NullString
	var claimExpiresAt sql.NullTime
	if err := scan(&pi.ID, &pi.RunID, &pi.SnapshotID, &pi.HeadSHA, &pi.Mode, &pi.State,
		&pi.SummaryBody, &pi.InlineCount, &pi.Actor, &actorID, &pi.ExternalID, &pi.ExternalURL, &pi.Reconciled,
		&idempotencyKey, &pi.Attempts, &claimExpiresAt, &pi.LastError, &pi.CreatedAt, &pi.UpdatedAt); err != nil {
		return nil, err
	}
	pi.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	if idempotencyKey.Valid {
		pi.IdempotencyKey = idempotencyKey.String
	}
	if claimExpiresAt.Valid {
		t := claimExpiresAt.Time
		pi.ClaimExpiresAt = &t
	}
	return pi, nil
}

func (s *Store) CreatePublishIntent(ctx context.Context, intent *store.PublishIntent) (*store.PublishIntent, error) {
	if intent.RunID == "" || intent.SnapshotID == "" || intent.HeadSHA == "" || intent.Mode == "" || intent.State == "" {
		return nil, store.ErrInvalidInput
	}
	if intent.ID == "" {
		intent.ID = store.NewID("pi")
	}
	if intent.Actor == "" {
		intent.Actor = "operator"
	}
	now := time.Now().UTC()
	var idempotencyKey any
	if intent.IdempotencyKey != "" {
		idempotencyKey = intent.IdempotencyKey
	}
	var claimExpiresAt any
	if intent.ClaimExpiresAt != nil {
		claimExpiresAt = *intent.ClaimExpiresAt
	}
	out, err := scanPublishIntent(s.db.QueryRowContext(ctx,
		`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		 RETURNING `+publishIntentColumns,
		intent.ID, intent.RunID, intent.SnapshotID, intent.HeadSHA, intent.Mode, intent.State, intent.SummaryBody, intent.InlineCount, intent.Actor, store.NullableActorID(ctx), intent.ExternalID, intent.ExternalURL, intent.Reconciled, idempotencyKey, intent.Attempts, claimExpiresAt, intent.LastError, now, now).Scan)
	if err != nil {
		return nil, fmt.Errorf("create publish intent: %w", err)
	}
	return out, nil
}

func (s *Store) ListPublishIntents(ctx context.Context, runID store.ID) ([]*store.PublishIntent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+publishIntentColumns+` FROM publish_intents WHERE run_id=$1 ORDER BY created_at DESC`,
		runID)
	if err != nil {
		return nil, fmt.Errorf("list publish intents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.PublishIntent, 0)
	for rows.Next() {
		pi, err := scanPublishIntent(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan publish intent: %w", err)
		}
		out = append(out, pi)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate publish intents: %w", err)
	}
	return out, nil
}

// ClaimPublishIntent atomically inserts or reclaims a live publication claim
// keyed by idempotency_key. An active pending claim, published row or
// superseded row is returned with claimed=false. Expired pending, unknown and
// failed rows are reclaimed for another attempt.
func (s *Store) ClaimPublishIntent(ctx context.Context, candidate *store.PublishIntent, claimExpiry time.Duration) (*store.PublishIntent, bool, error) {
	if candidate == nil || candidate.RunID == "" || candidate.SnapshotID == "" || candidate.HeadSHA == "" ||
		candidate.Mode == "" || candidate.IdempotencyKey == "" || claimExpiry <= 0 {
		return nil, false, fmt.Errorf("%w: invalid publish claim", store.ErrInvalidInput)
	}
	for tries := 0; tries < 5; tries++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, false, fmt.Errorf("begin publish claim: %w", err)
		}
		existing, err := scanPublishIntent(tx.QueryRowContext(ctx,
			`SELECT `+publishIntentColumns+` FROM publish_intents WHERE idempotency_key=$1 FOR UPDATE`,
			candidate.IdempotencyKey).Scan)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("lookup publish claim: %w", err)
		}
		if errors.Is(err, sql.ErrNoRows) {
			id := candidate.ID
			if id == "" {
				id = store.NewID("pi")
			}
			actor := candidate.Actor
			if actor == "" {
				actor = "operator"
			}
			now := time.Now().UTC()
			claimExpiresAt := now.Add(claimExpiry)
			inserted, insertErr := scanPublishIntent(tx.QueryRowContext(ctx,
				`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at)
				 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'','',FALSE,$11,1,$12,'',$13,$13)
				 ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
				 RETURNING `+publishIntentColumns,
				id, candidate.RunID, candidate.SnapshotID, candidate.HeadSHA, candidate.Mode,
				store.PublishStatePending, candidate.SummaryBody, candidate.InlineCount, actor,
				store.NullableActorID(ctx), candidate.IdempotencyKey, claimExpiresAt, now).Scan)
			if errors.Is(insertErr, sql.ErrNoRows) {
				_ = tx.Rollback()
				continue
			}
			if insertErr != nil {
				_ = tx.Rollback()
				return nil, false, fmt.Errorf("create publish claim: %w", insertErr)
			}
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim: %w", err)
			}
			return inserted, true, nil
		}
		now := time.Now().UTC()
		switch existing.State {
		case store.PublishStatePublished, store.PublishStateSuperseded:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
			}
			return existing, false, nil
		case store.PublishStatePending:
			if existing.ClaimExpiresAt != nil && now.Before(*existing.ClaimExpiresAt) {
				if err := tx.Commit(); err != nil {
					return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
				}
				return existing, false, nil
			}
		case store.PublishStateUnknown, store.PublishStateFailed:
		default:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
			}
			return existing, false, nil
		}
		claimed, err := scanPublishIntent(tx.QueryRowContext(ctx,
			`UPDATE publish_intents
			 SET state=$2, attempts=attempts+1, claim_expires_at=$3, last_error='', updated_at=$4
			 WHERE id=$1
			 RETURNING `+publishIntentColumns,
			existing.ID, store.PublishStatePending, now.Add(claimExpiry), now).Scan)
		if err != nil {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("reclaim publish intent: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, false, fmt.Errorf("commit publish reclaim: %w", err)
		}
		return claimed, true, nil
	}
	return nil, false, fmt.Errorf("publish claim contention: %w", store.ErrConflict)
}

// FinishPublishIntent updates a claimed pending intent only when its attempt
// still matches. Claim expiry is cleared and the final state and external
// result are recorded.
func (s *Store) FinishPublishIntent(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error) {
	switch state {
	case store.PublishStatePublished, store.PublishStateFailed, store.PublishStateSuperseded, store.PublishStateUnknown:
	default:
		return nil, fmt.Errorf("%w: unsupported publish finish state %q", store.ErrInvalidInput, state)
	}
	now := time.Now().UTC()
	out, err := scanPublishIntent(s.db.QueryRowContext(ctx,
		`UPDATE publish_intents
		 SET state=$3, external_id=$4, external_url=$5, last_error=$6, reconciled=$7,
		     claim_expires_at=NULL, updated_at=$8
		 WHERE id=$1 AND attempts=$2 AND state='pending'
		 RETURNING `+publishIntentColumns,
		id, attempt, state, externalID, externalURL, lastError, reconciled, now).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrClaimLost
	}
	if err != nil {
		return nil, fmt.Errorf("finish publish intent: %w", err)
	}
	return out, nil
}

// Principals and memberships.

const principalColumns = `id, name, token_hash, oidc_issuer, oidc_subject, external_id, display_name, description, last_client, last_connected_at, created_at, updated_at, revoked_at`

func scanPrincipal(scan func(...any) error) (*store.Principal, error) {
	p := &store.Principal{}
	var revokedAt, lastConnectedAt sql.NullTime
	var oidcIssuer, oidcSubject, externalID, displayName sql.NullString
	var description, lastClient sql.NullString
	if err := scan(&p.ID, &p.Name, &p.TokenHash, &oidcIssuer, &oidcSubject, &externalID, &displayName, &description, &lastClient, &lastConnectedAt, &p.CreatedAt, &p.UpdatedAt, &revokedAt); err != nil {
		return nil, err
	}
	if oidcIssuer.Valid {
		p.OIDCIssuer = oidcIssuer.String
	}
	if oidcSubject.Valid {
		p.OIDCSubject = oidcSubject.String
	}
	if externalID.Valid {
		p.ExternalID = externalID.String
	}
	if displayName.Valid {
		p.DisplayName = displayName.String
	}
	if description.Valid {
		p.Description = description.String
	}
	if lastClient.Valid {
		p.LastClient = lastClient.String
	}
	if lastConnectedAt.Valid {
		t := lastConnectedAt.Time
		p.LastConnectedAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time
		p.RevokedAt = &t
	}
	return p, nil
}

func mapDuplicateErr(err error, what string) error {
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return fmt.Errorf("%w: %s", store.ErrDuplicate, what)
	}
	return err
}

func (s *Store) CreatePrincipal(ctx context.Context, principal *store.Principal) error {
	if principal == nil || strings.TrimSpace(principal.Name) == "" || strings.TrimSpace(principal.TokenHash) == "" {
		return fmt.Errorf("%w: principal name and token hash are required", store.ErrInvalidInput)
	}
	if principal.ID == "" {
		principal.ID = store.NewID("pr_")
	}
	principal.CreatedAt = time.Now().UTC()
	principal.UpdatedAt = principal.CreatedAt
	var oidcIssuer, oidcSubject, externalID, displayName any
	var revokedAt, lastConnectedAt any
	description := strings.TrimSpace(principal.Description)
	lastClient := strings.TrimSpace(principal.LastClient)
	if principal.RevokedAt != nil {
		revokedAt = *principal.RevokedAt
	}
	if principal.LastConnectedAt != nil {
		lastConnectedAt = *principal.LastConnectedAt
	}
	if strings.TrimSpace(principal.OIDCIssuer) != "" && strings.TrimSpace(principal.OIDCSubject) != "" {
		oidcIssuer = strings.TrimSpace(principal.OIDCIssuer)
		oidcSubject = strings.TrimSpace(principal.OIDCSubject)
	}
	if strings.TrimSpace(principal.ExternalID) != "" {
		externalID = strings.TrimSpace(principal.ExternalID)
	}
	if strings.TrimSpace(principal.DisplayName) != "" {
		displayName = strings.TrimSpace(principal.DisplayName)
	}
	created, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`INSERT INTO principals (id, name, token_hash, oidc_issuer, oidc_subject, external_id, display_name, description, last_client, last_connected_at, created_at, updated_at, revoked_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		 RETURNING `+principalColumns,
		principal.ID, strings.TrimSpace(principal.Name), principal.TokenHash, oidcIssuer, oidcSubject, externalID, displayName, description, lastClient, lastConnectedAt, principal.CreatedAt, principal.UpdatedAt, revokedAt).Scan)
	if err != nil {
		return fmt.Errorf("create principal: %w", mapDuplicateErr(err, "principal name, token hash, OIDC identity, or external ID already exists"))
	}
	*principal = *created
	return nil
}

func (s *Store) GetPrincipal(ctx context.Context, id store.ID) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByName(ctx context.Context, name string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE name=$1`, strings.TrimSpace(name)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by name: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByTokenHash(ctx context.Context, tokenHash string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE token_hash=$1`, tokenHash).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by token: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByOIDC(ctx context.Context, issuer, subject string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE oidc_issuer=$1 AND oidc_subject=$2`,
		strings.TrimSpace(issuer), strings.TrimSpace(subject)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by oidc: %w", err)
	}
	return p, nil
}

func (s *Store) SetPrincipalOIDC(ctx context.Context, id store.ID, issuer, subject string) (*store.Principal, error) {
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	if (issuer == "") != (subject == "") {
		return nil, fmt.Errorf("%w: oidc issuer and subject must both be set or both be empty", store.ErrInvalidInput)
	}
	var issuerArg, subjectArg any
	if issuer != "" {
		issuerArg = issuer
		subjectArg = subject
	}
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`UPDATE principals SET oidc_issuer=$2, oidc_subject=$3 WHERE id=$1
		 RETURNING `+principalColumns, id, issuerArg, subjectArg).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set principal oidc: %w", mapDuplicateErr(err, "OIDC identity already linked to another principal"))
	}
	return p, nil
}

// RecordPrincipalConnection updates the last-connected timestamp and client
// name for an authenticated scoped agent token.
func (s *Store) RecordPrincipalConnection(ctx context.Context, id store.ID, client string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`UPDATE principals SET last_connected_at=NOW(), last_client=$2 WHERE id=$1
		 RETURNING `+principalColumns, id, strings.TrimSpace(client)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("record principal connection: %w", err)
	}
	return p, nil
}

func (s *Store) ListPrincipals(ctx context.Context) ([]*store.Principal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+principalColumns+` FROM principals ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list principals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Principal, 0)
	for rows.Next() {
		p, err := scanPrincipal(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan principal: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate principals: %w", err)
	}
	return out, nil
}

func (s *Store) RevokePrincipal(ctx context.Context, id store.ID) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`UPDATE principals SET revoked_at = COALESCE(revoked_at, NOW()) WHERE id=$1
		 RETURNING `+principalColumns, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("revoke principal: %w", err)
	}
	return p, nil
}

const membershipColumns = `id, principal_id, workspace_id, repository_id, capability, created_at`

func scanMembership(scan func(...any) error) (*store.Membership, error) {
	m := &store.Membership{}
	var repoID sql.NullString
	if err := scan(&m.ID, &m.PrincipalID, &m.WorkspaceID, &repoID, &m.Capability, &m.CreatedAt); err != nil {
		return nil, err
	}
	if repoID.Valid {
		m.RepositoryID = store.ID(repoID.String)
	}
	return m, nil
}

func (s *Store) CreateMembership(ctx context.Context, membership *store.Membership) (*store.Membership, error) {
	if membership == nil || membership.PrincipalID == "" || membership.WorkspaceID == "" || !store.ValidMembershipCapability(membership.Capability) {
		return nil, fmt.Errorf("%w: principal, workspace and valid capability are required", store.ErrInvalidInput)
	}
	if membership.ID == "" {
		membership.ID = store.NewID("m_")
	}
	membership.CreatedAt = time.Now().UTC()
	var repoID any
	if membership.RepositoryID != "" {
		repoID = string(membership.RepositoryID)
	}
	out, err := scanMembership(s.db.QueryRowContext(ctx,
		`INSERT INTO memberships (id, principal_id, workspace_id, repository_id, capability, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT DO NOTHING
		 RETURNING `+membershipColumns,
		membership.ID, membership.PrincipalID, membership.WorkspaceID, repoID, membership.Capability, membership.CreatedAt).Scan)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("create membership: %w", mapDuplicateErr(err, "membership already exists"))
	}
	existing, lookupErr := scanMembership(s.db.QueryRowContext(ctx,
		`SELECT `+membershipColumns+` FROM memberships
		 WHERE principal_id=$1 AND workspace_id=$2 AND capability=$3
		   AND repository_id IS NOT DISTINCT FROM $4`,
		membership.PrincipalID, membership.WorkspaceID, membership.Capability, repoID).Scan)
	if errors.Is(lookupErr, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if lookupErr != nil {
		return nil, fmt.Errorf("lookup membership: %w", lookupErr)
	}
	return existing, nil
}

func (s *Store) ListMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+membershipColumns+` FROM memberships WHERE principal_id=$1 ORDER BY workspace_id, repository_id NULLS FIRST, capability, created_at`,
		principalID)
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Membership, 0)
	for rows.Next() {
		m, err := scanMembership(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan membership: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memberships: %w", err)
	}
	return out, nil
}

func (s *Store) DeleteMembership(ctx context.Context, id store.ID) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memberships WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete membership: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("membership rows affected: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) CreateLearnedRule(ctx context.Context, rule *store.LearnedRule) (*store.LearnedRule, error) {
	if rule == nil || rule.WorkspaceID == "" || rule.Category == "" || rule.Reason == "" {
		return nil, store.ErrInvalidInput
	}
	if rule.ID == "" {
		rule.ID = store.NewID("lr_")
	}
	if rule.Status == "" {
		rule.Status = store.LearnedRuleProposed
	}
	if !store.ValidLearnedRuleStatus(rule.Status) {
		return nil, store.ErrInvalidInput
	}
	if rule.ProposedBy == "" {
		rule.ProposedBy = "reviewer"
	}
	var repoID sql.NullString
	if rule.RepositoryID != "" {
		repoID = sql.NullString{String: string(rule.RepositoryID), Valid: true}
	}
	now := time.Now().UTC()
	out := &store.LearnedRule{}
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO learned_rules (id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at`,
		rule.ID, rule.WorkspaceID, repoID, rule.Category, rule.PathPattern, rule.Reason, rule.Status, rule.SourceFindingID, rule.ProposedBy, rule.ReviewedBy, store.NullableActorID(ctx), now, now).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) GetLearnedRule(ctx context.Context, id store.ID) (*store.LearnedRule, error) {
	out := &store.LearnedRule{}
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at
		 FROM learned_rules WHERE id=$1`, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) ListLearnedRules(ctx context.Context, workspaceID store.ID) ([]*store.LearnedRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at
		 FROM learned_rules WHERE ($1 = '' OR workspace_id = $1) ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list learned rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.LearnedRule, 0)
	for rows.Next() {
		lr := &store.LearnedRule{}
		var scannedRepo, actorID sql.NullString
		if err := rows.Scan(&lr.ID, &lr.WorkspaceID, &scannedRepo, &lr.Category, &lr.PathPattern, &lr.Reason, &lr.Status, &lr.SourceFindingID, &lr.ProposedBy, &lr.ReviewedBy, &actorID, &lr.CreatedAt, &lr.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan learned rule: %w", err)
		}
		if scannedRepo.Valid {
			lr.RepositoryID = store.ID(scannedRepo.String)
		}
		lr.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
		out = append(out, lr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate learned rules: %w", err)
	}
	return out, nil
}

func (s *Store) UpdateLearnedRuleStatus(ctx context.Context, id store.ID, status, reviewedBy string) (*store.LearnedRule, error) {
	if !store.ValidLearnedRuleStatus(status) {
		return nil, store.ErrInvalidInput
	}
	if reviewedBy == "" {
		reviewedBy = "operator"
	}
	now := time.Now().UTC()
	out := &store.LearnedRule{}
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE learned_rules SET status=$1, reviewed_by=$2, actor_id=$3, updated_at=$4 WHERE id=$5
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at`,
		status, reviewedBy, store.NullableActorID(ctx), now, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update learned rule status: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func idsToStrings(ids []store.ID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}
