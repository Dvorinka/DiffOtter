// Package coverage owns the checked-in decision for every HTTP API operation:
// which CLI command or MCP tool covers it, or why it is deliberately excluded.
// The table is enforced by tests (route table and OpenAPI drift) and generated
// into docs/API_COVERAGE.md so CI fails when a new route has no decision.
package coverage

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Entry is one API coverage decision.
type Entry struct {
	Operation string `json:"operation"`
	CLI       string `json:"cli,omitempty"`
	MCP       string `json:"mcp,omitempty"`
	Exclusion string `json:"exclusion,omitempty"`
	Note      string `json:"note,omitempty"`
}

// Registry is the single source of truth. Keep it sorted by operation.
func Registry() []Entry {
	return []Entry{
		{Operation: "GET /v1/health", CLI: "diffotter server health"},
		{Operation: "GET /v1/readyz", CLI: "diffotter server readyz"},
		{Operation: "GET /v1/meta", CLI: "diffotter server meta"},
		{Operation: "GET /v1/auth/oidc/login", Exclusion: "OIDC browser login and session plumbing"},
		{Operation: "GET /v1/auth/oidc/callback", Exclusion: "OIDC browser login and session plumbing"},
		{Operation: "POST /v1/auth/oidc/logout", Exclusion: "OIDC browser login and session plumbing"},
		{Operation: "GET /scim/v2/ServiceProviderConfig", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/Schemas", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/ResourceTypes", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/Users", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "POST /scim/v2/Users", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/Users/{userId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "PUT /scim/v2/Users/{userId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "PATCH /scim/v2/Users/{userId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "DELETE /scim/v2/Users/{userId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/Groups", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "POST /scim/v2/Groups", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /scim/v2/Groups/{groupId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "PUT /scim/v2/Groups/{groupId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "PATCH /scim/v2/Groups/{groupId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "DELETE /scim/v2/Groups/{groupId}", Exclusion: "SCIM 2.0 identity-provider provisioning protocol (IdP plumbing)"},
		{Operation: "GET /v1/me", CLI: "diffotter whoami"},
		{Operation: "GET /v1/boot", Exclusion: "UI startup bundle; CLI uses diffotter stats (added in Wave 5)"},
		{Operation: "GET /v1/overview", Exclusion: "UI overview aggregate; CLI uses diffotter stats (added in Wave 5)"},
		{Operation: "GET /v1/system/sovereignty", CLI: "diffotter server sovereignty"},
		{Operation: "GET /v1/settings/schema", Exclusion: "CLI settings schema arrives in Wave 5 (R51-04)"},
		{Operation: "GET /v1/settings/runtime", Exclusion: "CLI settings list arrives in Wave 5 (R51-04)"},
		{Operation: "PATCH /v1/settings/runtime", Exclusion: "CLI settings set arrives in Wave 5 (R51-04)"},
		{Operation: "DELETE /v1/settings/runtime/{key}", Exclusion: "CLI settings unset arrives in Wave 5 (R51-04)"},
		{Operation: "POST /v1/settings/runtime/sync", Exclusion: "CLI settings sync arrives in Wave 5 (R51-04)"},
		{Operation: "GET /v1/settings/runtime/diff", Exclusion: "CLI settings diff arrives in Wave 5 (R51-04)"},
		{Operation: "GET /v1/providers", Exclusion: "CLI providers list arrives in Wave 5 (R50-02)"},
		{Operation: "POST /v1/providers", Exclusion: "CLI providers add arrives in Wave 5 (R50-02)"},
		{Operation: "DELETE /v1/providers/{providerId}", Exclusion: "CLI providers remove arrives in Wave 5 (R50-02)"},
		{Operation: "PUT /v1/providers/order", Exclusion: "CLI providers order arrives in Wave 5 (R50-02)"},
		{Operation: "POST /v1/providers/detect", Exclusion: "offline key-prefix UI helper; CLI providers add accepts explicit protocol flags"},
		{Operation: "POST /v1/providers/test", Exclusion: "CLI providers test arrives in Wave 5 (R50-02)"},
		{Operation: "GET /v1/providers/local-detect", Exclusion: "local browser setup helper for loopback Ollama and LM Studio"},
		{Operation: "GET /v1/providers/{providerId}/models", Exclusion: "CLI providers models arrives in Wave 5 (R50-02)"},
		{Operation: "PUT /v1/providers/{providerId}/models/{modelId}/price", Exclusion: "CLI providers models arrives in Wave 5 (R50-02)"},
		{Operation: "GET /v1/providers/routing", Exclusion: "CLI providers list arrives in Wave 5 (R50-03)"},
		{Operation: "PUT /v1/providers/routing", Exclusion: "CLI providers order arrives in Wave 5 (R50-03)"},
		{Operation: "GET /v1/usage/summary", Exclusion: "CLI stats arrives in Wave 5 (R50-06)"},
		{Operation: "GET /v1/budgets", Exclusion: "CLI budget show arrives in Wave 5 (R50-07)"},
		{Operation: "PUT /v1/budgets", Exclusion: "CLI budget set arrives in Wave 5 (R50-07)"},
		{Operation: "GET /v1/rules", CLI: "diffotter policy learnings list"},
		{Operation: "POST /v1/rules", CLI: "diffotter policy learnings create"},
		{Operation: "PATCH /v1/rules/{ruleId}", CLI: "diffotter policy learnings update"},
		{Operation: "DELETE /v1/rules/{ruleId}", CLI: "diffotter policy learnings update"},
		{Operation: "POST /v1/rules/import-guidelines", CLI: "diffotter policy learnings create"},
		{Operation: "POST /v1/repos/{owner}/{repo}/dismiss-notice", Exclusion: "UI notice dismissal for disconnected repositories"},
		{Operation: "GET /v1/events/stream", CLI: "diffotter events watch", Note: "streaming SSE; CLI streams events, browser UI uses it live"},
		{Operation: "GET /v1/metrics", CLI: "diffotter server metrics"},
		{Operation: "GET /v1/installations", CLI: "diffotter installations list"},
		{Operation: "GET /v1/installations/{installationId}", CLI: "diffotter installations show"},
		{Operation: "GET /v1/installations/{installationId}/repositories", CLI: "diffotter installations repositories"},
		{Operation: "GET /v1/deliveries", CLI: "diffotter deliveries list"},
		{Operation: "POST /v1/admin/retention/prune", CLI: "diffotter workspace retention prune --yes", Note: "instance-wide operate route; --dry-run previews apply=false, --yes sends apply=true, never silently prunes"},
		{Operation: "GET /v1/connect/agents", CLI: "diffotter connect list", MCP: "diffotter_list_agents"},
		{Operation: "POST /v1/connect/agents", CLI: "diffotter connect create", Note: "token issuance stays a human operator action; MCP never mints credentials"},
		{Operation: "DELETE /v1/connect/agents/{agentId}", CLI: "diffotter connect revoke --yes", MCP: "diffotter_revoke_agent_token"},
		{Operation: "GET /v1/audit-events", CLI: "diffotter audit list"},
		{Operation: "GET /v1/audit-events/export", CLI: "diffotter audit export"},
		{Operation: "GET /v1/setup", CLI: "diffotter setup remote get", MCP: "diffotter_get_setup"},
		{Operation: "POST /v1/setup", CLI: "diffotter setup remote set --yes"},
		{Operation: "POST /v1/setup/verify", CLI: "diffotter setup remote verify"},
		{Operation: "GET /v1/repos", CLI: "diffotter repos list"},
		{Operation: "GET /v1/repos/{owner}/{repo}", CLI: "diffotter repos show"},
		{Operation: "GET /v1/repos/{owner}/{repo}/security-posture", CLI: "diffotter repos posture"},
		{Operation: "GET /v1/repos/{owner}/{repo}/pulls", CLI: "diffotter repos pulls"},
		{Operation: "GET /v1/repos/{owner}/{repo}/pulls/{pullNumber}", CLI: "diffotter repos pull"},
		{Operation: "GET /v1/snapshots/{snapshotId}", CLI: "diffotter snapshots show"},
		{Operation: "GET /v1/snapshots/{snapshotId}/diff", CLI: "diffotter snapshots diff"},
		{Operation: "GET /v1/snapshots/{snapshotId}/summary", CLI: "diffotter snapshots summary", MCP: "diffotter_get_review"},
		{Operation: "GET /v1/snapshots/{snapshotId}/since-last-look", CLI: "diffotter snapshots since"},
		{Operation: "GET /v1/snapshots/{snapshotId}/runs", CLI: "diffotter runs list"},
		{Operation: "GET /v1/snapshots/{snapshotId}/file-reviews", CLI: "diffotter snapshots file-reviews"},
		{Operation: "GET /v1/snapshots/{snapshotId}/notes", CLI: "diffotter snapshots notes"},
		{Operation: "GET /v1/runs/{runId}", CLI: "diffotter runs show", MCP: "diffotter_get_review"},
		{Operation: "POST /v1/runs/{runId}/ask", CLI: "diffotter runs ask", MCP: "diffotter_ask_review"},
		{Operation: "GET /v1/runs/{runId}/findings", CLI: "diffotter runs findings", MCP: "diffotter_search_findings"},
		{Operation: "GET /v1/runs/{runId}/export", CLI: "diffotter runs export", MCP: "diffotter_export_review"},
		{Operation: "GET /v1/runs/{runId}/publish-intents", CLI: "diffotter runs publish-intents"},
		{Operation: "GET /v1/findings/{findingId}", CLI: "diffotter findings show", MCP: "diffotter_get_finding"},
		{Operation: "GET /v1/findings/{findingId}/audits", CLI: "diffotter findings audits", MCP: "diffotter_get_finding"},
		{Operation: "GET /v1/policy/analyzers", CLI: "diffotter policy analyzers", MCP: "diffotter_list_analyzers"},
		{Operation: "POST /v1/policy/validate", CLI: "diffotter policy validate", MCP: "diffotter_validate_policy"},
		{Operation: "POST /v1/policy/explain", CLI: "diffotter policy explain", MCP: "diffotter_explain_policy"},
		{Operation: "GET /v1/policy/suggestions", CLI: "diffotter policy suggestions"},
		{Operation: "POST /v1/policy/suggestions/apply", CLI: "diffotter policy apply-suggestions --yes"},
		{Operation: "GET /v1/policy/learnings", CLI: "diffotter policy learnings list", MCP: "diffotter_list_learned_rules"},
		{Operation: "GET /v1/workspace/digest", CLI: "diffotter workspace digest", MCP: "diffotter_get_workspace_digest"},
		{Operation: "GET /v1/workspace/completion-health", Exclusion: "CLI stats arrives in Wave 5 (R50-01)"},
		{Operation: "GET /v1/workspace/security-posture", CLI: "diffotter workspace posture"},
		{Operation: "GET /v1/workspace/queue", CLI: "diffotter workspace queue", MCP: "diffotter_get_workspace_queue"},
		{Operation: "GET /v1/workspace/queue/views", CLI: "diffotter workspace queue-views list"},
		{Operation: "POST /v1/workspace/queue/views", CLI: "diffotter workspace queue-views create"},
		{Operation: "DELETE /v1/workspace/queue/views/{viewId}", CLI: "diffotter workspace queue-views delete --yes"},
		{Operation: "GET /v1/workspace/usage", CLI: "diffotter workspace usage"},
		{Operation: "GET /v1/workspace/retention", CLI: "diffotter workspace retention show"},
		{Operation: "PUT /v1/workspace/retention", CLI: "diffotter workspace retention set --yes"},
		{Operation: "GET /v1/settings/studio", CLI: "diffotter settings studio show"},
		{Operation: "PUT /v1/settings/studio", CLI: "diffotter settings studio set --yes"},
		{Operation: "DELETE /v1/settings/studio", CLI: "diffotter settings studio delete --yes"},
		{Operation: "POST /v1/settings/studio/preview", CLI: "diffotter settings studio preview"},
		{Operation: "GET /v1/settings/looks", Exclusion: "chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set"},
		{Operation: "POST /v1/settings/looks", Exclusion: "chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set"},
		{Operation: "DELETE /v1/settings/looks/{lookId}", Exclusion: "chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set"},
		{Operation: "POST /v1/pilot/compare", CLI: "diffotter pilot server-compare"},
		{Operation: "POST /v1/snapshots/{snapshotId}/runs", CLI: "diffotter runs recreate"},
		{Operation: "PUT /v1/snapshots/{snapshotId}/file-reviews", CLI: "diffotter snapshots mark", MCP: "diffotter_mark_file_reviewed"},
		{Operation: "POST /v1/snapshots/{snapshotId}/notes", CLI: "diffotter snapshots note", MCP: "diffotter_add_review_note"},
		{Operation: "PATCH /v1/notes/{noteId}", CLI: "diffotter notes update"},
		{Operation: "PATCH /v1/findings/{findingId}", CLI: "diffotter findings triage", MCP: "diffotter_triage_finding"},
		{Operation: "POST /v1/policy/learnings", CLI: "diffotter policy learnings create"},
		{Operation: "POST /v1/runs/{runId}/publish-preview", CLI: "diffotter runs publish-preview", MCP: "diffotter_preview_publish"},
		{Operation: "POST /v1/review/patch", CLI: "diffotter review server"},
		{Operation: "POST /v1/reviews", CLI: "diffotter review store", MCP: "diffotter_review_patch"},
		{Operation: "POST /v1/mcp", MCP: "diffotter_* task tools (transport endpoint)", Note: "Streamable HTTP MCP endpoint; same task-shaped tools as stdio `diffotter mcp serve`"},
		{Operation: "PATCH /v1/repos/{owner}/{repo}", CLI: "diffotter repos set --yes"},
		{Operation: "GET /v1/repos/{owner}/{repo}/export", CLI: "diffotter repos export"},
		{Operation: "DELETE /v1/repos/{owner}/{repo}/data", CLI: "diffotter repos delete-data --confirm owner/repo --yes"},
		{Operation: "PATCH /v1/policy/learnings/{ruleId}", CLI: "diffotter policy learnings update --yes"},
		{Operation: "POST /v1/runs/{runId}/publish", CLI: "diffotter runs publish --yes", MCP: "diffotter_publish_review"},
		{Operation: "POST /v1/runs/{runId}/checks/rerun", CLI: "diffotter runs rerun-checks", MCP: "diffotter_rerun_checks"},
		{Operation: "POST /v1/runs/{runId}/checks/{checkId}/ignore", CLI: "diffotter runs ignore-check", MCP: "diffotter_ignore_check"},
		{Operation: "POST /v1/local/refresh", CLI: "diffotter local refresh"},
	}
}

// Validate checks that every operation has exactly one valid decision and that
// there are no decisions for operations that do not exist.
func Validate(ops []string) error {
	reg := map[string]Entry{}
	for _, e := range Registry() {
		if e.Operation == "" {
			return fmt.Errorf("coverage entry has empty operation")
		}
		if _, dup := reg[e.Operation]; dup {
			return fmt.Errorf("duplicate coverage entry for %s", e.Operation)
		}
		hasCLI := strings.TrimSpace(e.CLI) != ""
		hasMCP := strings.TrimSpace(e.MCP) != ""
		hasExcl := strings.TrimSpace(e.Exclusion) != ""
		if hasExcl && (hasCLI || hasMCP) {
			return fmt.Errorf("%s: exclusion must not also name a CLI command or MCP tool", e.Operation)
		}
		if !hasExcl && !hasCLI && !hasMCP {
			return fmt.Errorf("%s: no CLI command, MCP tool, or exclusion reason", e.Operation)
		}
		if hasCLI && !strings.HasPrefix(e.CLI, "diffotter ") {
			return fmt.Errorf("%s: CLI command %q must start with `diffotter `", e.Operation, e.CLI)
		}
		if hasMCP && !strings.HasPrefix(e.MCP, "diffotter_") {
			return fmt.Errorf("%s: MCP tool %q must start with `diffotter_`", e.Operation, e.MCP)
		}
		reg[e.Operation] = e
	}
	seen := map[string]bool{}
	for _, op := range ops {
		seen[op] = true
		if _, ok := reg[op]; !ok {
			return fmt.Errorf("API operation %s has no coverage decision (add it to internal/coverage/coverage.go and regenerate docs/API_COVERAGE.md)", op)
		}
	}
	for op := range reg {
		if !seen[op] {
			return fmt.Errorf("coverage decision %s does not match any API operation", op)
		}
	}
	return nil
}

var openAPIOpPattern = regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)

// ParseOpenAPIOperations extracts METHOD /path pairs from api/openapi.yaml.
func ParseOpenAPIOperations(raw string) []string {
	var ops []string
	cur := ""
	inPaths := false
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "paths:") {
			inPaths = true
			continue
		}
		if inPaths && strings.HasPrefix(line, "components:") {
			break
		}
		if !inPaths {
			continue
		}
		if m := regexp.MustCompile(`^  (/\S*):\s*$`).FindStringSubmatch(line); m != nil {
			cur = m[1]
			continue
		}
		if m := openAPIOpPattern.FindStringSubmatch(line); m != nil && cur != "" {
			ops = append(ops, strings.ToUpper(m[1])+" "+cur)
		}
	}
	return ops
}

// Markdown renders docs/API_COVERAGE.md.
func Markdown() string {
	entries := Registry()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Operation < entries[j].Operation })
	var b strings.Builder
	b.WriteString("# API coverage map\n\n")
	b.WriteString("Generated from `internal/coverage/coverage.go` by `go run ./cmd/coverage`; tested in CI. Every HTTP route-table operation maps to a CLI command, an MCP tool, or an explicit design exclusion. `just coverage` regenerates this file; `go test ./...` fails when a route, OpenAPI operation or decision drifts.\n\n")
	b.WriteString("| Operation | CLI command | MCP tool | Exclusion / note |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	covered, excluded, total, mcp := 0, 0, len(entries), 0
	for _, e := range entries {
		cliCell := "`" + e.CLI + "`"
		if e.CLI == "" {
			cliCell = "-"
		}
		mcpCell := "`" + e.MCP + "`"
		if e.MCP == "" {
			mcpCell = "-"
		} else {
			mcp++
		}
		noteCell := e.Exclusion
		if e.Exclusion == "" {
			covered++
			noteCell = e.Note
		} else {
			excluded++
		}
		if noteCell == "" {
			noteCell = "-"
		}
		noteCell = strings.ReplaceAll(noteCell, "|", "\\|")
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", e.Operation, cliCell, mcpCell, noteCell)
	}
	fmt.Fprintf(&b, "\nTotals: %d operations, %d covered by CLI or MCP, %d design exclusions, %d with an MCP tool.\n", total, covered, excluded, mcp)
	return b.String()
}
