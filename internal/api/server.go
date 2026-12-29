// Package api implements the DiffOtter read API HTTP surface described in
// api/openapi.yaml. It serves authenticated, workspace-scoped reads over the
// Postgres store and reuses the contract types in this package.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/oidc"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// ReadStore is the subset of store.Store the API server needs. The Postgres
// store satisfies it via its store.Store implementation.
type ReadStore interface {
	ListInstallations(ctx context.Context) ([]*store.Installation, error)
	GetInstallation(ctx context.Context, id int64) (*store.Installation, error)
	ListRepositoriesByInstallation(ctx context.Context, installationID int64) ([]*store.Repository, error)
	ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error)
	GetRepository(ctx context.Context, id store.ID) (*store.Repository, error)
	FindRepository(ctx context.Context, owner, name string) (*store.Repository, error)
	GetRepositoryByProvider(ctx context.Context, installationID int64, providerRepository store.ID) (*store.Repository, error)
	GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error)
	ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
	GetRun(ctx context.Context, id store.ID) (*store.Run, error)
	ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error)
	GetFinding(ctx context.Context, id store.ID) (*store.Finding, error)
	ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error)
	ListPreMergeCheckIgnores(ctx context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error)
}

// WorkspaceStore extends ReadStore with human review workspace mutations
// (dispositions, audit trails, file reviews, inline notes, reruns, and dry-run
// publish previews). Both postgres.Store and MemStore satisfy it.
type WorkspaceStore interface {
	ReadStore
	CreateRun(ctx context.Context, r *store.Run) error
	CompleteRun(ctx context.Context, runID store.ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, unanchored []review.UnanchoredFinding, docstrings []review.DocstringSuggestion, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult, finishingTouches []review.FinishingTouchRecipe, findings []*store.Finding) error
	UpdateRunPreReview(ctx context.Context, runID store.ID, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult) error
	IgnorePreMergeCheck(ctx context.Context, ignore *store.PreMergeCheckIgnore) (*store.PreMergeCheckIgnore, error)
	UpdateFindingDisposition(ctx context.Context, id store.ID, expectedVersion int, disposition, note, actor string) (*store.Finding, error)
	ListFindingAudits(ctx context.Context, findingID store.ID) ([]*store.FindingAudit, error)
	UpsertFileReview(ctx context.Context, fr *store.FileReview) (*store.FileReview, error)
	ListFileReviews(ctx context.Context, snapshotID store.ID) ([]*store.FileReview, error)
	CreateReviewNote(ctx context.Context, note *store.ReviewNote) (*store.ReviewNote, error)
	GetReviewNote(ctx context.Context, id store.ID) (*store.ReviewNote, error)
	UpdateReviewNote(ctx context.Context, id store.ID, body string, resolved bool) (*store.ReviewNote, error)
	ListReviewNotes(ctx context.Context, snapshotID store.ID) ([]*store.ReviewNote, error)
	CreatePublishIntent(ctx context.Context, intent *store.PublishIntent) (*store.PublishIntent, error)
	ListPublishIntents(ctx context.Context, runID store.ID) ([]*store.PublishIntent, error)
	ClaimPublishIntent(ctx context.Context, candidate *store.PublishIntent, claimExpiry time.Duration) (*store.PublishIntent, bool, error)
	FinishPublishIntent(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error)
	UpdateRunUsage(ctx context.Context, runID store.ID, usage *store.RunUsage) error
	CreateLearnedRule(ctx context.Context, rule *store.LearnedRule) (*store.LearnedRule, error)
	GetLearnedRule(ctx context.Context, id store.ID) (*store.LearnedRule, error)
	ListLearnedRules(ctx context.Context, workspaceID store.ID) ([]*store.LearnedRule, error)
	UpdateLearnedRuleStatus(ctx context.Context, id store.ID, status, reviewedBy string) (*store.LearnedRule, error)
}

// Server is the DiffOtter read & review workspace API server.
type Server struct {
	store                  ReadStore
	token                  string // bearer token; empty means auth is bypassed (local dev)
	scimToken              string // separate SCIM provisioning credential
	forge                  forge.Forge
	publishGloballyEnabled bool
	teamMode               bool
	configPath             string // operator config file path (.diffotter.config.json)
	oidcProvider           *oidc.Provider
	oidcSessions           *oidc.SessionManager
	oidcStates             *oidc.StateStore
	rerunProviderFn        func(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, pol *policy.Policy, policySource string) error
	metaMu                 sync.RWMutex
	meta                   ServerMeta
	metrics                httpMetrics
	events                 *EventBroker
	eventHeartbeat         time.Duration
	watchMu                sync.Mutex
	watchUsers             int
	watchCancel            context.CancelFunc
	eventListenCancel      context.CancelFunc
}

// ServerOption configures optional server metadata or integrations.
type ServerOption func(*Server)

// WithMeta sets the server mode metadata returned by GET /v1/meta.
func WithMeta(meta ServerMeta) ServerOption {
	return func(s *Server) {
		s.meta = meta
	}
}

// WithPublisher configures the optional gated forge publisher client. When
// globalEnabled is false (the default), publish endpoints always fail closed
// with 409 Conflict to preserve shadow-mode safety.
func WithPublisher(client forge.Forge, globalEnabled bool) ServerOption {
	return func(s *Server) {
		s.forge = client
		s.publishGloballyEnabled = globalEnabled
	}
}

// WithTeamMode enables opt-in team authorization: bearer principals from the
// principals/memberships store are scoped by capability, while the configured
// operator token remains a full-access principal named operator.
func WithTeamMode(enabled bool) ServerOption {
	return func(s *Server) {
		s.teamMode = enabled
	}
}

// WithAPIToken overrides the bearer token loaded from DIFFOTTER_API_TOKEN.
// When empty, the token passed from env or config file is ignored and dev mode applies.
func WithAPIToken(token string) ServerOption {
	return func(s *Server) {
		s.token = strings.TrimSpace(token)
	}
}

// WithSCIMToken configures the separate bearer credential for /scim/v2 routes.
// It is never used as an operator or principal token on normal API routes.
func WithSCIMToken(token string) ServerOption {
	return func(s *Server) {
		s.scimToken = strings.TrimSpace(token)
	}
}

// WithConfigPath sets the operator config file path used by the setup
// endpoints to read/write .diffotter.config.json.
func WithConfigPath(path string) ServerOption {
	return func(s *Server) {
		s.configPath = strings.TrimSpace(path)
	}
}

// WithOIDC configures OpenID Connect single sign-on. The provider must
// already have been discovered via oidc.NewProvider with an explicit redirect
// URL. Session signing uses the supplied secret; secure controls the Secure
// cookie attribute (false for loopback HTTP deployments). OIDC sign-in is only
// active in team mode.
func WithOIDC(provider *oidc.Provider, sessions *oidc.SessionManager, states *oidc.StateStore) ServerOption {
	return func(s *Server) {
		s.oidcProvider = provider
		s.oidcSessions = sessions
		s.oidcStates = states
		if provider != nil {
			s.meta.OIDCEnabled = true
			s.meta.OIDCLoginURL = "/v1/auth/oidc/login"
		}
	}
}

// New builds a Server over store. The bearer token is read from
// DIFFOTTER_API_TOKEN; when unset every request is authenticated (dev mode).
func New(st ReadStore, opts ...ServerOption) *Server {
	s := &Server{
		store:          st,
		events:         newEventBroker(),
		eventHeartbeat: 15 * time.Second,
		token:          strings.TrimSpace(os.Getenv("DIFFOTTER_API_TOKEN")),
		meta: ServerMeta{
			Mode:       "postgres",
			SampleData: false,
			ShadowOnly: true,
			Version:    "2.3.1",
			Workspace:  "shadow",
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if setter, ok := st.(interface{ SetEventSink(store.EventSink) }); ok && st != nil {
		setter.SetEventSink(s.events.Publish)
	}
	if listener, ok := st.(interface {
		ListenEvents(context.Context, func(store.ChangeEvent)) error
	}); ok && st != nil {
		listenCtx, cancel := context.WithCancel(context.Background())
		s.eventListenCancel = cancel
		go func() { _ = listener.ListenEvents(listenCtx, s.events.Publish) }()
	}
	s.meta.AuthRequired = s.token != "" || s.teamMode
	s.meta.PublishGloballyEnabled = s.publishGloballyEnabled
	if s.publishGloballyEnabled {
		s.meta.ShadowOnly = false
	}
	return s
}

func (s *Server) workspaceStore() (WorkspaceStore, bool) {
	ws, ok := s.store.(WorkspaceStore)
	return ws, ok
}

// Close releases server resources. The store is owned by the caller.
func (s *Server) Close() error {
	if s.eventListenCancel != nil {
		s.eventListenCancel()
	}
	if s.events != nil {
		s.events.Close()
	}
	return nil
}

const (
	defaultLimit = 20
	maxLimit     = 100
)

type workspaceFinder interface {
	FindWorkspace(ctx context.Context, idOrName string) (*store.Workspace, error)
}

type workspaceLister interface {
	ListWorkspaces(ctx context.Context) ([]*store.Workspace, error)
}

type workspaceRetentionSetter interface {
	SetWorkspaceRetention(ctx context.Context, id store.ID, days *int) (*store.Workspace, error)
}

type snapshotMetaLister interface {
	ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
}

type deliveryLister interface {
	ListDeliveries(ctx context.Context) ([]*store.Delivery, error)
}

type repoPublishUpdater interface {
	SetRepositoryPublishEnabled(ctx context.Context, repoID store.ID, enabled bool) (*store.Repository, error)
}

type latestRunsBatcher interface {
	ListLatestRunsBySnapshots(ctx context.Context, snapshotIDs []store.ID) (map[store.ID]*store.Run, error)
}

type findingsBatcher interface {
	ListFindingsByRuns(ctx context.Context, runIDs []store.ID) (map[store.ID][]*store.Finding, error)
}

type fileReviewsBatcher interface {
	ListFileReviewsBySnapshots(ctx context.Context, snapshotIDs []store.ID) (map[store.ID][]*store.FileReview, error)
}

type installationStatsBatcher interface {
	ListInstallationStatsBatch(ctx context.Context) (map[int64]store.InstallationStats, error)
}

type workspaceDigestAggregator interface {
	GetWorkspaceDigestStats(ctx context.Context, workspaceID store.ID, rng store.DigestRange) (*store.WorkspaceDigestStats, error)
}

// securityPostureAggregator is implemented by stores that can aggregate
// security posture over an optional inclusive UTC window, optionally narrowed
// to one repository (Postgres and the API MemStore fallback).
type securityPostureAggregator interface {
	GetSecurityPosture(ctx context.Context, workspaceID store.ID, repositoryID store.ID, rng store.DigestRange) (*store.SecurityPosture, error)
}

// usageAggregator is implemented by stores that can aggregate recorded run
// usage over an inclusive UTC window (Postgres and the API MemStore).
type usageAggregator interface {
	AggregateRunUsage(ctx context.Context, workspaceID store.ID, from, to time.Time) ([]*store.UsageRow, error)
}

type repoDataDeleter interface {
	DeleteRepositoryData(ctx context.Context, repositoryID store.ID) (*store.RepoDeleteReport, error)
}

type retentionPruner interface {
	PruneOldData(ctx context.Context, opts store.PruneOptions) (*store.PruneReport, error)
}

type dbStatsReader interface {
	DBStats(ctx context.Context) (*store.DBStats, error)
}

func (s *Server) listSnapshotsMeta(ctx context.Context, repoID store.ID) ([]*store.Snapshot, error) {
	if ml, ok := s.store.(snapshotMetaLister); ok {
		return ml.ListSnapshotsMeta(ctx, repoID)
	}
	return s.store.ListSnapshots(ctx, repoID)
}

func (s *Server) resolveWorkspace(ctx context.Context, raw string) string {
	if raw == "" {
		return ""
	}
	if finder, ok := s.store.(workspaceFinder); ok {
		if ws, err := finder.FindWorkspace(ctx, raw); err == nil && ws != nil {
			return string(ws.ID)
		}
	}
	lister, ok := s.store.(workspaceLister)
	if !ok {
		return raw
	}
	workspaces, err := lister.ListWorkspaces(ctx)
	if err != nil {
		return raw
	}
	for _, ws := range workspaces {
		if ws.ID == store.ID(raw) {
			return raw
		}
	}
	for _, ws := range workspaces {
		if ws.Name == raw {
			return string(ws.ID)
		}
	}
	return raw
}

// authRequired returns the caller's workspace scope (possibly empty) after the
// route wrapper authenticated the request.
func (s *Server) authRequired(r *http.Request) (workspace string, err *Problem) {
	if s.teamMode {
		if callerFromContext(r.Context()) == nil {
			return "", Unauthorized(r.URL.Path, "missing or invalid bearer token")
		}
		return workspaceFromContext(r.Context()), nil
	}
	if c := callerFromContext(r.Context()); c != nil && !c.Operator {
		return workspaceFromContext(r.Context()), nil
	}
	return s.resolveWorkspace(r.Context(), r.URL.Query().Get("workspace")), nil
}

// writeJSON writes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeProblem writes a Problem as application/problem+json.
func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// parseLimit returns a clamped page limit, defaulting to defaultLimit.
func parseLimit(raw string) int {
	if raw == "" {
		return defaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return defaultLimit
	}
	if n > maxLimit {
		return maxLimit
	}
	return n
}

// idExtractor extracts a comparable string ID from an item.
type idExtractor[T any] func(*T) string

// paginate returns the sub-page of items sorted by CreatedAt descending
// (newest first), honoring after/before cursors via strict ID comparison.
// nextCursor is the ID of the last returned item, or "" when there are no more
// pages within this slice.
func paginate[T any](items []*T, ext idExtractor[T], createdAt func(*T) time.Time, after, before string, limit int) (page []*T, nextCursor string) {
	sorted := make([]*T, len(items))
	copy(sorted, items)
	sort.SliceStable(sorted, func(i, j int) bool {
		return createdAt(sorted[i]).After(createdAt(sorted[j]))
	})
	start := 0
	if after != "" {
		// Descending order: skip the cursor element and everything before it.
		skipped := false
		for start = 0; start < len(sorted); start++ {
			if ext(sorted[start]) == after {
				skipped = true
				start++
				break
			}
		}
		if !skipped {
			// Cursor not present in this slice; clamp to the end (no further pages).
			start = len(sorted)
		}
	}
	end := len(sorted)
	if before != "" {
		// Descending order: stop before the cursor element.
		stopped := false
		for end = len(sorted); end > 0; end-- {
			if ext(sorted[end-1]) == before {
				stopped = true
				end--
				break
			}
		}
		if !stopped {
			end = 0
		}
	}
	if start >= end {
		return []*T{}, ""
	}
	page = sorted[start:end]
	if len(page) > limit {
		page = page[:limit]
		nextCursor = ext(page[len(page)-1])
	}
	if page == nil {
		page = []*T{}
	}
	return page, nextCursor
}

// pathValue extracts a path variable from the request context (Go 1.22+ mux).
func pathValue(r *http.Request, key string) string {
	return r.PathValue(key)
}

// routeOf returns a stable instance identifier for problem details.
func routeOf(r *http.Request) string { return r.URL.Path }

// pageCursor returns the after/before cursors from the request.
func pageCursor(r *http.Request) (after, before string) {
	return r.URL.Query().Get("after"), r.URL.Query().Get("before")
}

// handleListRepositories returns repositories in the requested workspace so
// the UI can populate repository pickers and empty/denied states cleanly.
func (s *Server) handleListRepositories(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	stored, err := s.store.ListRepositories(r.Context(), store.ID(workspace))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list repositories: %v", err)))
		return
	}
	stored = s.filterRepositoriesForCaller(r, stored)
	includeInactive, _ := strconv.ParseBool(r.URL.Query().Get("includeInactive"))
	items := make([]*Repository, 0, len(stored))
	for _, repo := range stored {
		if !includeInactive && repo.AccessState == store.RepositoryInactive {
			continue
		}
		items = append(items, toAPIRepository(repo))
	}
	writeJSON(w, http.StatusOK, RepositoryPage{
		Repositories: items,
		Count:        len(items),
	})
}

// internalServerError returns a 500 problem detail.
func internalServerError(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/internal",
		Title:    "Internal Server Error",
		Status:   500,
		Detail:   detail,
		Instance: instance,
	}
}

// healthResponse is the JSON body for GET /v1/health.
type healthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}
