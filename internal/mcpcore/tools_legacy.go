package mcpcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Tool name prefix. Every tool is read-only except the opt-in proposal tool.
const toolPrefix = "diffotter_"

// Bounds for list tools.
const (
	// MaxListReviews bounds list_reviews results.
	MaxListReviews = 50
	// MaxListFindings bounds list_findings results.
	MaxListFindings = 100
	// MaxMessageRunes bounds one echoed finding message.
	MaxMessageRunes = 500
	// MaxEvidenceAnchors bounds evidence anchors per finding in list output.
	MaxEvidenceAnchors = 8
	// MaxAudits bounds finding audits returned by get_finding.
	MaxAudits = 20
	// MaxSuggestionSummaries bounds suggestion summaries per finding.
	MaxSuggestionSummaries = 10
	// MaxReasonItems bounds reason/detail lists in summaries.
	MaxReasonItems = 20
	// MaxProposalReasonBytes bounds the reason text on a write proposal.
	MaxProposalReasonBytes = 2000
)

// toolDef is one MCP tool definition with its handler and annotations.
type toolDef struct {
	name        string
	title       string
	description string
	inputSchema map[string]any
	call        func(ctx context.Context, s *Server, args json.RawMessage) (any, *Error)
	readOnly    bool
	destructive bool
	idempotent  bool
}

// buildTools returns the task-shaped tool catalog plus the six legacy tool
// names kept as aliases for one release. The legacy write-proposal tool is
// included only when explicitly enabled.
func buildTools(cfg Config) []toolDef {
	allowWriteProposals := cfg.AllowWriteProposals
	tools := []toolDef{
		{
			name:        toolPrefix + "list_reviews",
			description: "List bounded review summaries (repository, PR, snapshot, run, head/base, state, verdict, risk, checks). Read-only.",
			inputSchema: schemaObject(map[string]any{
				"limit":      schemaInteger(1, MaxListReviews),
				"workspace":  schemaString("Workspace ID or name filter."),
				"repository": schemaString("Repository full name filter (owner/name)."),
				"state":      schemaEnum("Run state filter.", "pending", "completed", "incomplete", "failed", "canceled"),
				"verdict":    schemaEnum("Run verdict filter.", "unknown", "clean", "needs_attention"),
			},
				[]string{}),
			call: callListReviews,
		},
		{
			name:        toolPrefix + "list_findings",
			description: "List bounded findings for one run or snapshot, with severity/category filters and truncated messages plus evidence anchors. Read-only.",
			inputSchema: schemaObject(map[string]any{
				"runId":      schemaString("Run ID (required unless snapshotId is given)."),
				"snapshotId": schemaString("Snapshot ID (required unless runId is given)."),
				"severity":   schemaEnum("Severity filter.", "info", "warning", "error"),
				"category":   schemaString("Category filter (exact match)."),
				"limit":      schemaInteger(1, MaxListFindings),
			}, []string{}),
			call: callListFindings,
		},
		{
			name:        toolPrefix + "get_finding",
			description: "Get one finding with evidence anchors, disposition, bounded audits and suggestion summaries. No raw patch or diff source. Read-only.",
			inputSchema: schemaObject(map[string]any{
				"findingId": schemaString("Finding ID (required)."),
			}, []string{"findingId"}),
			call: callGetFinding,
		},
		{
			name:        toolPrefix + "get_policy",
			description: "Get the effective review policy for an optional workspace/repository: built-in plus stored policy overrides via the existing hierarchy, with layer/source summaries and feature toggles. Never returns secrets, tokens or DSNs. Read-only.",
			inputSchema: schemaObject(map[string]any{
				"workspace":  schemaString("Workspace ID or name (optional)."),
				"repository": schemaString("Repository full name (owner/name), optional; scopes the policy to one repository."),
			}, []string{}),
			call: callGetPolicy,
		},
		{
			name:        toolPrefix + "get_review_summary",
			description: "Get a deterministic review summary (risk, checks, coverage, change stack, finishing touches) for an exact reviewed SHA. Refuses stale head/base mismatches explicitly. Read-only.",
			inputSchema: schemaObject(map[string]any{
				"runId":        schemaString("Run ID (required unless snapshotId is given)."),
				"snapshotId":   schemaString("Snapshot ID (required unless runId is given)."),
				"expectedHead": schemaString("Expected exact 40-hex head SHA. Mismatch refuses with stale_head."),
				"expectedBase": schemaString("Expected exact 40-hex base SHA. Mismatch refuses with stale_head."),
			}, []string{}),
			call: callGetReviewSummary,
		},
		{
			name:        toolPrefix + "get_handoff",
			description: "Get the existing supervised handoff bundle JSON for a run/snapshot with an exact head guard. Accepted findings only; explicit refusal when none or stale. Read-only.",
			inputSchema: schemaObject(map[string]any{
				"runId":        schemaString("Run ID (required unless snapshotId is given)."),
				"snapshotId":   schemaString("Snapshot ID (required unless runId is given)."),
				"expectedHead": schemaString("Expected exact 40-hex head SHA. Mismatch refuses with stale_head."),
			}, []string{}),
			call: callGetHandoff,
		},
	}
	if allowWriteProposals {
		tools = append(tools, toolDef{
			name:        toolPrefix + "propose_review_action",
			description: "Validate and return a bounded proposal payload (finding disposition or check ignore) for a human to apply in DiffOtter. Makes NO change: no store mutation, no audit write, no publish. Human must apply in DiffOtter.",
			inputSchema: schemaObject(map[string]any{
				"action":       schemaEnum("Proposal action kind.", "set_finding_disposition", "ignore_check"),
				"targetId":     schemaString("Finding ID or run ID depending on action."),
				"value":        schemaString("New disposition (accepted/dismissed/resolved/open) or check ID for ignore_check."),
				"reason":       schemaString("Bounded reason (required, max 2000 bytes)."),
				"expectedHead": schemaString("Expected exact 40-hex head SHA guard."),
			}, []string{"action", "targetId", "value", "reason"}),
			call: callProposeReviewAction,
		})
	}
	for i := range tools {
		tools[i].readOnly = true
		tools[i].idempotent = true
	}
	tools = append(tools, newTaskTools(cfg)...)
	tools = append(tools, newSettingsTools()...)
	return tools
}

// --- JSON Schema helpers (strict: additionalProperties false) ---

func schemaObject(properties map[string]any, required []string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func schemaString(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func schemaInteger(min, max int) map[string]any {
	return map[string]any{"type": "integer", "minimum": min, "maximum": max}
}

func schemaEnum(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

// strictDecode decodes args into v, rejecting unknown fields and trailing data.
func strictDecode(args json.RawMessage, v any) error {
	if len(args) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}

// invalidParams returns a bounded invalid-params RPC error.
func invalidParams(detail string) *Error {
	return toolError(nil, CodeInvalidParams, "invalid params: "+detail, "invalid_params")
}

// notFound returns a bounded not-found RPC error.
func notFound(what string) *Error {
	return toolError(nil, CodeNotFound, what+" not found", "not_found")
}

// staleHead returns a bounded stale-head RPC error that leaks no stored SHAs.
func staleHead() *Error {
	return toolError(nil, CodeStaleHead, "stale head: stored review does not match the expected SHA", "stale_head")
}

// storeErr maps a store error to a bounded RPC error without leaking internals.
func storeErr(err error) *Error {
	if errors.Is(err, store.ErrNotFound) {
		return notFound("record")
	}
	return toolError(nil, CodeToolError, "store read failed", "store_error")
}

// truncateRunes bounds a string to n runes, adding an ellipsis when truncated.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// --- Tool implementations ---

// reviewSummary is the bounded per-review output shape for list_reviews.
type reviewSummary struct {
	Repository  string `json:"repository"`
	WorkspaceID string `json:"workspaceId"`
	PRNumber    int64  `json:"prNumber,omitempty"`
	SnapshotID  string `json:"snapshotId"`
	RunID       string `json:"runId,omitempty"`
	Head        string `json:"head"`
	Base        string `json:"base"`
	State       string `json:"state,omitempty"`
	Verdict     string `json:"verdict,omitempty"`
	RiskLevel   string `json:"riskLevel,omitempty"`
	RiskScore   int    `json:"riskScore,omitempty"`
	ChecksTotal int    `json:"checksTotal,omitempty"`
	ChecksFail  int    `json:"checksFailing,omitempty"`
	Complete    bool   `json:"complete"`
}

// legacyWorkspaceFilter resolves an optional workspace filter argument and
// rejects a filter that conflicts with an already configured server scope.
func (s *Server) legacyWorkspaceFilter(ctx context.Context, scopeID store.ID, raw string) (store.ID, *Error) {
	filterWS := strings.TrimSpace(raw)
	if filterWS == "" {
		return scopeID, nil
	}
	target := store.ID("")
	if ws, err := s.cfg.Store.GetWorkspace(ctx, store.ID(filterWS)); err == nil && ws != nil {
		target = ws.ID
	} else {
		wss, err := s.cfg.Store.ListWorkspaces(ctx)
		if err != nil {
			return "", storeErr(err)
		}
		for _, ws := range wss {
			if ws.Name == filterWS {
				target = ws.ID
				break
			}
		}
	}
	if target == "" {
		return "", notFound("workspace")
	}
	if scopeID != "" && scopeID != target {
		return "", notFound("workspace")
	}
	return target, nil
}

// callListReviews implements diffotter_list_reviews.
func callListReviews(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		Limit      int    `json:"limit"`
		Workspace  string `json:"workspace"`
		Repository string `json:"repository"`
		State      string `json:"state"`
		Verdict    string `json:"verdict"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if in.Limit <= 0 || in.Limit > MaxListReviews {
		in.Limit = MaxListReviews
	}
	if in.Workspace != "" {
		if err := validateID(in.Workspace, "workspace"); err != nil {
			return nil, invalidParams(err.Error())
		}
	}
	if in.State != "" && !validRunState(in.State) {
		return nil, invalidParams("state has an invalid value")
	}
	if in.Verdict != "" && !validVerdict(in.Verdict) {
		return nil, invalidParams("verdict has an invalid value")
	}

	// Resolve workspace scope and reject a conflicting workspace filter.
	scopeID, err := s.resolveWorkspace(ctx)
	if err != nil {
		if errors.Is(err, errWorkspaceNotFound) {
			return nil, notFound("workspace")
		}
		return nil, storeErr(err)
	}
	scopeID, rpcErr := s.legacyWorkspaceFilter(ctx, scopeID, in.Workspace)
	if rpcErr != nil {
		return nil, rpcErr
	}

	// Enumerate repositories in scope.
	var repos []*store.Repository
	if scopeID != "" {
		repos, err = s.cfg.Store.ListRepositories(ctx, scopeID)
	} else {
		var wss []*store.Workspace
		wss, err = s.cfg.Store.ListWorkspaces(ctx)
		if err != nil {
			return nil, storeErr(err)
		}
		for _, ws := range wss {
			var rs []*store.Repository
			rs, err = s.cfg.Store.ListRepositories(ctx, ws.ID)
			if err != nil {
				return nil, storeErr(err)
			}
			repos = append(repos, rs...)
		}
	}
	if err != nil {
		return nil, storeErr(err)
	}

	repoFilter := strings.TrimSpace(in.Repository)
	out := make([]reviewSummary, 0, in.Limit)
	for _, repo := range repos {
		if len(out) >= in.Limit {
			break
		}
		if repoFilter != "" && repo.FullName != repoFilter {
			continue
		}
		if !s.canReadRepo(ctx, repo) {
			continue
		}
		snapshots, err := s.cfg.Store.ListSnapshots(ctx, repo.ID)
		if err != nil {
			return nil, storeErr(err)
		}
		// Newest snapshot first for deterministic listing.
		sort.Slice(snapshots, func(i, j int) bool {
			return snapshots[i].CreatedAt.After(snapshots[j].CreatedAt)
		})
		for _, snap := range snapshots {
			if len(out) >= in.Limit {
				break
			}
			runs, err := s.cfg.Store.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil {
				return nil, storeErr(err)
			}
			// Pick the latest run for the summary.
			sort.Slice(runs, func(i, j int) bool {
				return runs[i].CreatedAt.After(runs[j].CreatedAt)
			})
			var latest *store.Run
			if len(runs) > 0 {
				latest = runs[0]
			}
			// When a state or verdict filter is set, snapshots without a
			// matching run are excluded.
			if in.State != "" || in.Verdict != "" {
				if latest == nil {
					continue
				}
				if in.State != "" && string(latest.State) != in.State {
					continue
				}
				if in.Verdict != "" && string(latest.Verdict) != in.Verdict {
					continue
				}
			}
			sum := reviewSummary{
				Repository:  repo.FullName,
				WorkspaceID: string(repo.WorkspaceID),
				PRNumber:    snap.PullRequestNumber,
				SnapshotID:  string(snap.ID),
				Head:        snap.Head,
				Base:        snap.Base,
				Complete:    snap.Complete,
			}
			if latest != nil {
				sum.RunID = string(latest.ID)
				sum.State = string(latest.State)
				sum.Verdict = string(latest.Verdict)
				if latest.MergeRisk != nil {
					sum.RiskLevel = latest.MergeRisk.LevelName
					sum.RiskScore = latest.MergeRisk.Score
				}
				sum.ChecksTotal = len(latest.PreMergeChecks)
				for _, c := range latest.PreMergeChecks {
					if c.Status == review.PreMergeCheckStatusError || c.Status == review.PreMergeCheckStatusWarning {
						sum.ChecksFail++
					}
				}
			}
			out = append(out, sum)
		}
	}
	return map[string]any{
		"reviews":  out,
		"count":    len(out),
		"limit":    in.Limit,
		"readOnly": true,
	}, nil
}

// boundedFinding is the bounded finding output shape.
type boundedFinding struct {
	ID          string            `json:"id"`
	RunID       string            `json:"runId"`
	Severity    string            `json:"severity"`
	Category    string            `json:"category"`
	Message     string            `json:"message"`
	Evidence    []review.Evidence `json:"evidence"`
	Suppressed  bool              `json:"suppressed,omitempty"`
	Disposition string            `json:"disposition,omitempty"`
}

// toBoundedFinding converts a store finding to the bounded output shape.
func toBoundedFinding(f *store.Finding) boundedFinding {
	ev := f.Evidence
	if len(ev) > MaxEvidenceAnchors {
		ev = ev[:MaxEvidenceAnchors]
	}
	return boundedFinding{
		ID:          string(f.ID),
		RunID:       string(f.RunID),
		Severity:    string(f.Severity),
		Category:    f.Category,
		Message:     truncateRunes(f.Message, MaxMessageRunes),
		Evidence:    ev,
		Suppressed:  f.Suppressed,
		Disposition: f.Disposition,
	}
}

// callListFindings implements diffotter_list_findings.
func callListFindings(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		RunID      string `json:"runId"`
		SnapshotID string `json:"snapshotId"`
		Severity   string `json:"severity"`
		Category   string `json:"category"`
		Limit      int    `json:"limit"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if in.RunID == "" && in.SnapshotID == "" {
		return nil, invalidParams("runId or snapshotId is required")
	}
	if in.RunID != "" {
		if err := validateID(in.RunID, "runId"); err != nil {
			return nil, invalidParams(err.Error())
		}
	}
	if in.SnapshotID != "" {
		if err := validateID(in.SnapshotID, "snapshotId"); err != nil {
			return nil, invalidParams(err.Error())
		}
	}
	if in.Limit <= 0 || in.Limit > MaxListFindings {
		in.Limit = MaxListFindings
	}
	if in.Severity != "" && !validSeverity(in.Severity) {
		return nil, invalidParams("severity has an invalid value")
	}

	// Resolve to a run ID.
	runID := store.ID(in.RunID)
	if runID == "" {
		// Use the latest run of the snapshot.
		runs, err := s.cfg.Store.ListRunsBySnapshot(ctx, store.ID(in.SnapshotID))
		if err != nil {
			return nil, storeErr(err)
		}
		if len(runs) == 0 {
			return nil, notFound("run for snapshot")
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
		runID = runs[0].ID
	} else {
		if _, err := s.cfg.Store.GetRun(ctx, runID); err != nil {
			return nil, storeErr(err)
		}
	}
	if _, _, _, rpcErr := s.authorizeReviewTarget(ctx, string(runID), "", "read", false); rpcErr != nil {
		return nil, rpcErr
	}

	findings, err := s.cfg.Store.ListFindings(ctx, runID)
	if err != nil {
		return nil, storeErr(err)
	}
	out := make([]boundedFinding, 0, len(findings))
	for _, f := range findings {
		if in.Severity != "" && string(f.Severity) != in.Severity {
			continue
		}
		if in.Category != "" && f.Category != in.Category {
			continue
		}
		out = append(out, toBoundedFinding(f))
		if len(out) >= in.Limit {
			break
		}
	}
	return map[string]any{
		"findings": out,
		"count":    len(out),
		"limit":    in.Limit,
		"runId":    string(runID),
		"readOnly": true,
	}, nil
}

// callGetFinding implements diffotter_get_finding.
func callGetFinding(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		FindingID string `json:"findingId"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if err := validateID(in.FindingID, "findingId"); err != nil {
		return nil, invalidParams(err.Error())
	}

	f, err := s.cfg.Store.GetFinding(ctx, store.ID(in.FindingID))
	if err != nil {
		return nil, storeErr(err)
	}
	if _, _, _, rpcErr := s.authorizeReviewTarget(ctx, string(f.RunID), "", "read", false); rpcErr != nil {
		return nil, rpcErr
	}

	// Bounded audits.
	audits, err := s.cfg.Store.ListFindingAudits(ctx, f.ID)
	if err != nil {
		return nil, storeErr(err)
	}
	boundedAudits := make([]map[string]any, 0, len(audits))
	for i, a := range audits {
		if i >= MaxAudits {
			break
		}
		boundedAudits = append(boundedAudits, map[string]any{
			"previousDisposition": a.PreviousDisposition,
			"newDisposition":      a.NewDisposition,
			"actor":               truncateRunes(a.Actor, 200),
			"note":                truncateRunes(a.Note, MaxMessageRunes),
			"createdAt":           a.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}

	// Bounded suggestion summaries: presence and count only, never raw diff.
	suggestionCount := len(f.Suggestions)

	result := map[string]any{
		"finding":           toBoundedFinding(f),
		"disposition":       f.Disposition,
		"dispositionNote":   truncateRunes(f.DispositionNote, MaxMessageRunes),
		"dispositionBy":     truncateRunes(f.DispositionBy, 200),
		"audits":            boundedAudits,
		"suggestionCount":   suggestionCount,
		"suppressed":        f.Suppressed,
		"suppressionReason": truncateRunes(f.SuppressionReason, MaxMessageRunes),
		"readOnly":          true,
		"note":              "Suggestion diffs and raw patch source are not exposed through this tool; use the DiffOtter Review Desk or handoff export.",
	}
	return result, nil
}

// callGetPolicy implements diffotter_get_policy.
func callGetPolicy(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		Workspace  string `json:"workspace"`
		Repository string `json:"repository"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}

	// Resolve workspace scope.
	scopeID, err := s.resolveWorkspace(ctx)
	if err != nil {
		if errors.Is(err, errWorkspaceNotFound) {
			return nil, notFound("workspace")
		}
		return nil, storeErr(err)
	}
	if filterWS := strings.TrimSpace(in.Workspace); filterWS != "" {
		if err := validateID(filterWS, "workspace"); err != nil {
			return nil, invalidParams(err.Error())
		}
	}
	scopeID, rpcErr := s.legacyWorkspaceFilter(ctx, scopeID, in.Workspace)
	if rpcErr != nil {
		return nil, rpcErr
	}

	// Resolve optional repository scope.
	var repoID store.ID
	repoFilter := strings.TrimSpace(in.Repository)
	if repoFilter != "" {
		parts := strings.SplitN(repoFilter, "/", 2)
		if len(parts) != 2 {
			return nil, invalidParams("repository must be owner/name")
		}
		repo, err := s.cfg.Store.FindRepository(ctx, parts[0], parts[1])
		if err != nil {
			return nil, storeErr(err)
		}
		if scopeID != "" && repo.WorkspaceID != scopeID {
			return nil, notFound("repository in workspace")
		}
		repoID = repo.ID
		if scopeID == "" {
			scopeID = repo.WorkspaceID
		}
	}

	if repoID != "" {
		if rpcErr := s.authorize(ctx, "read", scopeID, repoID); rpcErr != nil {
			return nil, rpcErr
		}
	} else if scopeID != "" {
		if rpcErr := s.authorize(ctx, "read", scopeID, ""); rpcErr != nil {
			return nil, rpcErr
		}
	}

	// Build the policy hierarchy: built-in, then stored workspace override,
	// then stored repository override. Operator file policy is not loaded by
	// the MCP server (it never reads config files with secrets); the built-in
	// policy is explicit.
	layers := []policy.PolicyLayer{
		{Scope: "built-in", Source: "built-in", Policy: &policy.Policy{SchemaVersion: policy.SchemaVersion}},
	}
	var overrideSummaries []map[string]any
	if scopeID != "" {
		// Workspace override.
		if ov, err := s.cfg.Store.GetPolicyOverride(ctx, scopeID, ""); err == nil && ov != nil {
			if pol, err := policy.Parse(ov.Policy); err == nil {
				layers = append(layers, policy.PolicyLayer{Scope: "workspace", Source: "policy_override", Policy: pol})
				overrideSummaries = append(overrideSummaries, map[string]any{
					"scope":     "workspace",
					"updatedBy": truncateRunes(ov.UpdatedBy, 200),
					"updatedAt": ov.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
				})
			}
		}
		// Repository override.
		if repoID != "" {
			if ov, err := s.cfg.Store.GetPolicyOverride(ctx, scopeID, repoID); err == nil && ov != nil {
				if pol, err := policy.Parse(ov.Policy); err == nil {
					layers = append(layers, policy.PolicyLayer{Scope: "repository", Source: "policy_override", Policy: pol})
					overrideSummaries = append(overrideSummaries, map[string]any{
						"scope":     "repository",
						"updatedBy": truncateRunes(ov.UpdatedBy, 200),
						"updatedAt": ov.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
					})
				}
			}
		}
	}

	expl := policy.ResolveHierarchy(layers...)

	// Redacted connected-tools status: flags only, never values.
	connectedTools := map[string]any{
		"parcelot": map[string]any{"configured": false},
		"outbox":   map[string]any{"configured": false},
	}

	effective := expl.EffectivePolicy
	return map[string]any{
		"effectiveRevision": expl.EffectiveRevision,
		"profile":           expl.Profile,
		"profileSource":     expl.ProfileSource,
		"failOn":            expl.FailOn,
		"failOnSource":      expl.FailOnSource,
		"minSeverity":       expl.MinSeverity,
		"minSeveritySource": expl.MinSeveritySource,
		"layers":            expl.Layers,
		"overrides":         overrideSummaries,
		"featureToggles": map[string]any{
			"docstrings":       effective.Docstrings != nil && effective.Docstrings.Enabled,
			"finishingTouches": effective.FinishingTouches != nil && effective.FinishingTouches.Enabled,
			"preMergeChecks":   effective.PreMergeChecks != nil && len(effective.PreMergeChecks.Checks) > 0,
			"suggestions":      effective.Suggestions != nil && effective.Suggestions.Enabled,
		},
		"connectedTools": connectedTools,
		"workspaceId":    string(scopeID),
		"repositoryId":   string(repoID),
		"readOnly":       true,
		"note":           "Built-in policy plus stored scoped overrides. Operator config files, secrets, tokens and DSNs are never read or returned by this tool.",
	}, nil
}

// callGetReviewSummary implements diffotter_get_review_summary.
func callGetReviewSummary(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		RunID        string `json:"runId"`
		SnapshotID   string `json:"snapshotId"`
		ExpectedHead string `json:"expectedHead"`
		ExpectedBase string `json:"expectedBase"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if in.RunID == "" && in.SnapshotID == "" {
		return nil, invalidParams("runId or snapshotId is required")
	}
	if err := validateSHA(in.ExpectedHead, "expectedHead"); err != nil {
		return nil, invalidParams(err.Error())
	}
	if err := validateSHA(in.ExpectedBase, "expectedBase"); err != nil {
		return nil, invalidParams(err.Error())
	}

	// Resolve run and snapshot.
	var run *store.Run
	var snap *store.Snapshot
	var err error
	if in.RunID != "" {
		if err := validateID(in.RunID, "runId"); err != nil {
			return nil, invalidParams(err.Error())
		}
		run, err = s.cfg.Store.GetRun(ctx, store.ID(in.RunID))
		if err != nil {
			return nil, storeErr(err)
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, run.SnapshotID)
		if err != nil {
			return nil, storeErr(err)
		}
	} else {
		if err := validateID(in.SnapshotID, "snapshotId"); err != nil {
			return nil, invalidParams(err.Error())
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, store.ID(in.SnapshotID))
		if err != nil {
			return nil, storeErr(err)
		}
		runs, err := s.cfg.Store.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			return nil, storeErr(err)
		}
		if len(runs) == 0 {
			return nil, notFound("run for snapshot")
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
		run = runs[0]
	}

	if _, _, _, rpcErr := s.authorizeReviewTarget(ctx, string(run.ID), "", "read", false); rpcErr != nil {
		return nil, rpcErr
	}

	// Exact-SHA guard: refuse stale without leaking stored values.
	if in.ExpectedHead != "" && in.ExpectedHead != snap.Head {
		return nil, staleHead()
	}
	if in.ExpectedBase != "" && in.ExpectedBase != snap.Base {
		return nil, staleHead()
	}

	// Load findings for the summary.
	findings, err := s.cfg.Store.ListFindings(ctx, run.ID)
	if err != nil {
		return nil, storeErr(err)
	}

	// Parse the stored patch for the deterministic summary builder.
	parsed := patch.Parse(snap.Patch)
	summaryFindings := make([]engine.SummaryFinding, 0, len(findings))
	for _, f := range findings {
		path := ""
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
		}
		summaryFindings = append(summaryFindings, engine.SummaryFinding{
			Severity:   f.Severity,
			Category:   f.Category,
			Path:       path,
			Suppressed: f.Suppressed,
		})
	}
	summary := engine.SummarizeSnapshot(string(snap.ID), snap.Complete, snap.IncompleteReasons, parsed, summaryFindings)

	// Bounded checks with ignores.
	ignores, err := s.cfg.Store.ListPreMergeCheckIgnores(ctx, run.ID)
	if err != nil {
		return nil, storeErr(err)
	}
	ignoreByCheck := map[string]*store.PreMergeCheckIgnore{}
	for _, ig := range ignores {
		ignoreByCheck[string(ig.CheckID)] = ig
	}
	checks := make([]map[string]any, 0, len(run.PreMergeChecks))
	for i, c := range run.PreMergeChecks {
		if i >= MaxReasonItems {
			break
		}
		entry := map[string]any{
			"id":     c.ID,
			"title":  truncateRunes(c.Title, 200),
			"kind":   c.Kind,
			"mode":   c.Mode,
			"status": c.Status,
			"detail": truncateRunes(c.Detail, MaxMessageRunes),
		}
		if ig, ok := ignoreByCheck[c.ID]; ok {
			entry["ignored"] = map[string]any{
				"reason": truncateRunes(ig.Reason, MaxMessageRunes),
				"actor":  truncateRunes(ig.Actor, 200),
			}
		}
		checks = append(checks, entry)
	}

	// Bounded merge risk.
	var mergeRisk map[string]any
	if run.MergeRisk != nil {
		reasons := run.MergeRisk.Reasons
		if len(reasons) > MaxReasonItems {
			reasons = reasons[:MaxReasonItems]
		}
		mergeRisk = map[string]any{
			"level":     run.MergeRisk.Level,
			"levelName": run.MergeRisk.LevelName,
			"score":     run.MergeRisk.Score,
			"reasons":   reasons,
		}
	}

	// Bounded coverage.
	var coverage map[string]any
	if run.Coverage != nil {
		coverage = map[string]any{
			"filesSeen":     run.Coverage.FilesSeen,
			"filesAnalyzed": run.Coverage.FilesAnalyzed,
			"skippedCount":  len(run.Coverage.Skipped),
		}
	}

	// Bounded finishing touches: names and statuses only.
	finishing := make([]map[string]any, 0, len(run.FinishingTouches))
	for i, ft := range run.FinishingTouches {
		if i >= MaxReasonItems {
			break
		}
		finishing = append(finishing, map[string]any{
			"id":     ft.ID,
			"name":   ft.Name,
			"kind":   ft.Kind,
			"status": ft.Status,
		})
	}

	// Bounded change stack: layer titles and file counts only.
	var changeStack map[string]any
	if summary.ChangeStack != nil {
		layers := make([]map[string]any, 0, len(summary.ChangeStack.Layers))
		for _, l := range summary.ChangeStack.Layers {
			layers = append(layers, map[string]any{
				"id":        l.ID,
				"title":     l.Title,
				"fileCount": l.FileCount,
			})
		}
		changeStack = map[string]any{"layers": layers}
	}

	return map[string]any{
		"runId":             string(run.ID),
		"snapshotId":        string(snap.ID),
		"head":              snap.Head,
		"base":              snap.Base,
		"state":             string(run.State),
		"verdict":           string(run.Verdict),
		"complete":          snap.Complete,
		"incompleteReasons": boundedStrings(snap.IncompleteReasons, MaxReasonItems),
		"riskLevel":         summary.RiskLevel,
		"riskScore":         summary.RiskScore,
		"riskSignals":       boundedRiskSignals(summary.RiskSignals, MaxReasonItems),
		"mergeRisk":         mergeRisk,
		"checks":            checks,
		"coverage":          coverage,
		"changeStack":       changeStack,
		"finishingTouches":  finishing,
		"walkthrough":       boundedStrings(summary.Walkthrough, MaxReasonItems),
		"findingCount":      len(findings),
		"readOnly":          true,
	}, nil
}

// callGetHandoff implements diffotter_get_handoff.
func callGetHandoff(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		RunID        string `json:"runId"`
		SnapshotID   string `json:"snapshotId"`
		ExpectedHead string `json:"expectedHead"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if in.RunID == "" && in.SnapshotID == "" {
		return nil, invalidParams("runId or snapshotId is required")
	}
	if err := validateSHA(in.ExpectedHead, "expectedHead"); err != nil {
		return nil, invalidParams(err.Error())
	}

	// Resolve run, snapshot, repository.
	var run *store.Run
	var snap *store.Snapshot
	var err error
	if in.RunID != "" {
		if err := validateID(in.RunID, "runId"); err != nil {
			return nil, invalidParams(err.Error())
		}
		run, err = s.cfg.Store.GetRun(ctx, store.ID(in.RunID))
		if err != nil {
			return nil, storeErr(err)
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, run.SnapshotID)
		if err != nil {
			return nil, storeErr(err)
		}
	} else {
		if err := validateID(in.SnapshotID, "snapshotId"); err != nil {
			return nil, invalidParams(err.Error())
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, store.ID(in.SnapshotID))
		if err != nil {
			return nil, storeErr(err)
		}
		runs, err := s.cfg.Store.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			return nil, storeErr(err)
		}
		if len(runs) == 0 {
			return nil, notFound("run for snapshot")
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
		run = runs[0]
	}

	if _, _, _, rpcErr := s.authorizeReviewTarget(ctx, string(run.ID), "", "read", false); rpcErr != nil {
		return nil, rpcErr
	}

	// Exact-SHA guard.
	if in.ExpectedHead != "" && in.ExpectedHead != snap.Head {
		return nil, staleHead()
	}

	repo, err := s.cfg.Store.GetRepository(ctx, snap.RepositoryID)
	if err != nil {
		return nil, storeErr(err)
	}
	findings, err := s.cfg.Store.ListFindings(ctx, run.ID)
	if err != nil {
		return nil, storeErr(err)
	}

	bundle, err := handoff.Build(handoff.BuildInput{
		Repository: repo,
		Snapshot:   snap,
		Run:        run,
		Findings:   findings,
		Patch:      snap.Patch,
		Version:    s.cfg.Version,
	})
	if err != nil {
		switch {
		case errors.Is(err, handoff.ErrNoAcceptedFindings):
			return nil, toolError(nil, CodeToolError, "run has no accepted findings to hand off", "no_accepted_findings")
		case errors.Is(err, handoff.ErrRunNotCurrent):
			return nil, toolError(nil, CodeToolError, "run is not completed", "run_not_completed")
		case errors.Is(err, handoff.ErrSnapshotIncomplete):
			return nil, toolError(nil, CodeToolError, "snapshot is incomplete", "snapshot_incomplete")
		case errors.Is(err, handoff.ErrMissingHead):
			return nil, toolError(nil, CodeToolError, "snapshot has no exact head SHA", "missing_head")
		default:
			return nil, toolError(nil, CodeToolError, "handoff build refused", "handoff_refused")
		}
	}
	raw, err := handoff.Encode(bundle)
	if err != nil {
		return nil, toolError(nil, CodeToolError, "handoff encode failed", "encode_failed")
	}
	// Return the bundle as parsed JSON so it sits inside structuredContent.
	var bundleJSON map[string]any
	if err := json.Unmarshal(raw, &bundleJSON); err != nil {
		return nil, toolError(nil, CodeToolError, "handoff decode failed", "decode_failed")
	}
	return map[string]any{
		"handoff":  bundleJSON,
		"readOnly": true,
		"note":     "Supervised handoff bundle: accepted findings only, exact head/base, integrity-digested. DiffOtter never runs an agent or applies a patch.",
	}, nil
}

// callProposeReviewAction implements diffotter_propose_review_action (opt-in
// only). It validates and returns a bounded proposal payload. It NEVER
// mutates the store, writes audits, touches files, or publishes.
func callProposeReviewAction(ctx context.Context, s *Server, args json.RawMessage) (any, *Error) {
	var in struct {
		Action       string `json:"action"`
		TargetID     string `json:"targetId"`
		Value        string `json:"value"`
		Reason       string `json:"reason"`
		ExpectedHead string `json:"expectedHead"`
	}
	if err := strictDecode(args, &in); err != nil {
		return nil, invalidParams("malformed arguments")
	}
	if err := validateID(in.TargetID, "targetId"); err != nil {
		return nil, invalidParams(err.Error())
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return nil, invalidParams("reason is required")
	}
	if len(reason) > MaxProposalReasonBytes {
		return nil, invalidParams("reason exceeds the 2000-byte bound")
	}
	if err := validateSHA(in.ExpectedHead, "expectedHead"); err != nil {
		return nil, invalidParams(err.Error())
	}

	var currentValue, head, runID, snapshotID string
	var snap *store.Snapshot
	switch in.Action {
	case "set_finding_disposition":
		if !store.ValidDisposition(in.Value) {
			return nil, invalidParams("value must be a valid disposition (open/accepted/dismissed/resolved)")
		}
		f, err := s.cfg.Store.GetFinding(ctx, store.ID(in.TargetID))
		if err != nil {
			return nil, storeErr(err)
		}
		run, err := s.cfg.Store.GetRun(ctx, f.RunID)
		if err != nil {
			return nil, storeErr(err)
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, run.SnapshotID)
		if err != nil {
			return nil, storeErr(err)
		}
		currentValue = f.Disposition
		if currentValue == "" {
			currentValue = store.DispositionOpen
		}
		head = snap.Head
		runID = string(run.ID)
		snapshotID = string(snap.ID)
	case "ignore_check":
		if err := validateID(in.Value, "value"); err != nil {
			return nil, invalidParams("value must be a check ID")
		}
		run, err := s.cfg.Store.GetRun(ctx, store.ID(in.TargetID))
		if err != nil {
			return nil, storeErr(err)
		}
		snap, err = s.cfg.Store.GetSnapshot(ctx, run.SnapshotID)
		if err != nil {
			return nil, storeErr(err)
		}
		// Verify the check exists on the run.
		found := false
		currentValue = "not_ignored"
		for _, c := range run.PreMergeChecks {
			if c.ID == in.Value {
				found = true
				currentValue = c.Status
				break
			}
		}
		if !found {
			return nil, notFound("check on run")
		}
		head = snap.Head
		runID = string(run.ID)
		snapshotID = string(snap.ID)
	default:
		return nil, invalidParams("action must be set_finding_disposition or ignore_check")
	}
	repo, err := s.cfg.Store.GetRepository(ctx, snap.RepositoryID)
	if err != nil {
		return nil, storeErr(err)
	}
	if rpcErr := s.authorize(ctx, "read", repo.WorkspaceID, repo.ID); rpcErr != nil {
		return nil, rpcErr
	}
	if in.ExpectedHead != "" && in.ExpectedHead != snap.Head {
		return nil, staleHead()
	}

	// Proposal only. Zero mutation: no store write, no audit, no file, no
	// publish. The human applies this in DiffOtter.
	return map[string]any{
		"proposal": map[string]any{
			"action":       in.Action,
			"targetId":     in.TargetID,
			"currentValue": currentValue,
			"newValue":     in.Value,
			"reason":       truncateRunes(reason, MaxMessageRunes),
			"head":         head,
			"runId":        runID,
			"snapshotId":   snapshotID,
		},
		"applied":  false,
		"readOnly": true,
		"notice":   "Proposal only. No change was made. A human must apply this action in DiffOtter (Review Desk or CLI). DiffOtter never auto-applies, auto-merges, or executes agents.",
	}, nil
}

// --- validation helpers ---

func validRunState(s string) bool {
	switch review.State(s) {
	case review.StatePending, review.StateCompleted, review.StateIncomplete, review.StateFailed, review.StateCanceled:
		return true
	}
	return false
}

func validVerdict(v string) bool {
	switch review.Verdict(v) {
	case review.VerdictUnknown, review.VerdictClean, review.VerdictNeedsAttention:
		return true
	}
	return false
}

func validSeverity(s string) bool {
	switch review.Severity(s) {
	case review.SeverityInfo, review.SeverityWarning, review.SeverityError:
		return true
	}
	return false
}

// boundedStrings caps a string slice to n entries.
func boundedStrings(in []string, n int) []string {
	if len(in) > n {
		return in[:n]
	}
	return in
}

// boundedRiskSignals caps risk signals and truncates their text.
func boundedRiskSignals(in []engine.RiskSignal, n int) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for i, sig := range in {
		if i >= n {
			break
		}
		out = append(out, map[string]any{
			"kind":     sig.Kind,
			"severity": sig.Severity,
			"title":    truncateRunes(sig.Title, 200),
			"detail":   truncateRunes(sig.Detail, MaxMessageRunes),
		})
	}
	return out
}
