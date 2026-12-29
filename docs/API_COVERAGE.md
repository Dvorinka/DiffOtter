# API coverage map

Generated from `internal/coverage/coverage.go` by `go run ./cmd/coverage`; tested in CI. Every HTTP route-table operation maps to a CLI command, an MCP tool, or an explicit design exclusion. `just coverage` regenerates this file; `go test ./...` fails when a route, OpenAPI operation or decision drifts.

| Operation | CLI command | MCP tool | Exclusion / note |
| --- | --- | --- | --- |
| `DELETE /scim/v2/Groups/{groupId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `DELETE /scim/v2/Users/{userId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `DELETE /v1/connect/agents/{agentId}` | `diffotter connect revoke --yes` | `diffotter_revoke_agent_token` | - |
| `DELETE /v1/providers/{providerId}` | - | - | CLI providers remove arrives in Wave 5 (R50-02) |
| `DELETE /v1/repos/{owner}/{repo}/data` | `diffotter repos delete-data --confirm owner/repo --yes` | - | - |
| `DELETE /v1/rules/{ruleId}` | `diffotter policy learnings update` | - | - |
| `DELETE /v1/settings/looks/{lookId}` | - | - | chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set |
| `DELETE /v1/settings/runtime/{key}` | - | - | CLI settings unset arrives in Wave 5 (R51-04) |
| `DELETE /v1/settings/studio` | `diffotter settings studio delete --yes` | - | - |
| `DELETE /v1/workspace/queue/views/{viewId}` | `diffotter workspace queue-views delete --yes` | - | - |
| `GET /scim/v2/Groups` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/Groups/{groupId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/ResourceTypes` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/Schemas` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/ServiceProviderConfig` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/Users` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /scim/v2/Users/{userId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `GET /v1/audit-events` | `diffotter audit list` | - | - |
| `GET /v1/audit-events/export` | `diffotter audit export` | - | - |
| `GET /v1/auth/oidc/callback` | - | - | OIDC browser login and session plumbing |
| `GET /v1/auth/oidc/login` | - | - | OIDC browser login and session plumbing |
| `GET /v1/boot` | - | - | UI startup bundle; CLI uses diffotter stats (added in Wave 5) |
| `GET /v1/budgets` | - | - | CLI budget show arrives in Wave 5 (R50-07) |
| `GET /v1/connect/agents` | `diffotter connect list` | `diffotter_list_agents` | - |
| `GET /v1/deliveries` | `diffotter deliveries list` | - | - |
| `GET /v1/events/stream` | `diffotter events watch` | - | streaming SSE; CLI streams events, browser UI uses it live |
| `GET /v1/findings/{findingId}` | `diffotter findings show` | `diffotter_get_finding` | - |
| `GET /v1/findings/{findingId}/audits` | `diffotter findings audits` | `diffotter_get_finding` | - |
| `GET /v1/health` | `diffotter server health` | - | - |
| `GET /v1/installations` | `diffotter installations list` | - | - |
| `GET /v1/installations/{installationId}` | `diffotter installations show` | - | - |
| `GET /v1/installations/{installationId}/repositories` | `diffotter installations repositories` | - | - |
| `GET /v1/me` | `diffotter whoami` | - | - |
| `GET /v1/meta` | `diffotter server meta` | - | - |
| `GET /v1/metrics` | `diffotter server metrics` | - | - |
| `GET /v1/overview` | - | - | UI overview aggregate; CLI uses diffotter stats (added in Wave 5) |
| `GET /v1/policy/analyzers` | `diffotter policy analyzers` | `diffotter_list_analyzers` | - |
| `GET /v1/policy/learnings` | `diffotter policy learnings list` | `diffotter_list_learned_rules` | - |
| `GET /v1/policy/suggestions` | `diffotter policy suggestions` | - | - |
| `GET /v1/providers` | - | - | CLI providers list arrives in Wave 5 (R50-02) |
| `GET /v1/providers/local-detect` | - | - | local browser setup helper for loopback Ollama and LM Studio |
| `GET /v1/providers/routing` | - | - | CLI providers list arrives in Wave 5 (R50-03) |
| `GET /v1/providers/{providerId}/models` | - | - | CLI providers models arrives in Wave 5 (R50-02) |
| `GET /v1/readyz` | `diffotter server readyz` | - | - |
| `GET /v1/repos` | `diffotter repos list` | - | - |
| `GET /v1/repos/{owner}/{repo}` | `diffotter repos show` | - | - |
| `GET /v1/repos/{owner}/{repo}/export` | `diffotter repos export` | - | - |
| `GET /v1/repos/{owner}/{repo}/pulls` | `diffotter repos pulls` | - | - |
| `GET /v1/repos/{owner}/{repo}/pulls/{pullNumber}` | `diffotter repos pull` | - | - |
| `GET /v1/repos/{owner}/{repo}/security-posture` | `diffotter repos posture` | - | - |
| `GET /v1/rules` | `diffotter policy learnings list` | - | - |
| `GET /v1/runs/{runId}` | `diffotter runs show` | `diffotter_get_review` | - |
| `GET /v1/runs/{runId}/export` | `diffotter runs export` | `diffotter_export_review` | - |
| `GET /v1/runs/{runId}/findings` | `diffotter runs findings` | `diffotter_search_findings` | - |
| `GET /v1/runs/{runId}/publish-intents` | `diffotter runs publish-intents` | - | - |
| `GET /v1/settings/looks` | - | - | chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set |
| `GET /v1/settings/runtime` | - | - | CLI settings list arrives in Wave 5 (R51-04) |
| `GET /v1/settings/runtime/diff` | - | - | CLI settings diff arrives in Wave 5 (R51-04) |
| `GET /v1/settings/schema` | - | - | CLI settings schema arrives in Wave 5 (R51-04) |
| `GET /v1/settings/studio` | `diffotter settings studio show` | - | - |
| `GET /v1/setup` | `diffotter setup remote get` | `diffotter_get_setup` | - |
| `GET /v1/snapshots/{snapshotId}` | `diffotter snapshots show` | - | - |
| `GET /v1/snapshots/{snapshotId}/diff` | `diffotter snapshots diff` | - | - |
| `GET /v1/snapshots/{snapshotId}/file-reviews` | `diffotter snapshots file-reviews` | - | - |
| `GET /v1/snapshots/{snapshotId}/notes` | `diffotter snapshots notes` | - | - |
| `GET /v1/snapshots/{snapshotId}/runs` | `diffotter runs list` | - | - |
| `GET /v1/snapshots/{snapshotId}/since-last-look` | `diffotter snapshots since` | - | - |
| `GET /v1/snapshots/{snapshotId}/summary` | `diffotter snapshots summary` | `diffotter_get_review` | - |
| `GET /v1/system/sovereignty` | `diffotter server sovereignty` | - | - |
| `GET /v1/usage/summary` | - | - | CLI stats arrives in Wave 5 (R50-06) |
| `GET /v1/workspace/completion-health` | - | - | CLI stats arrives in Wave 5 (R50-01) |
| `GET /v1/workspace/digest` | `diffotter workspace digest` | `diffotter_get_workspace_digest` | - |
| `GET /v1/workspace/queue` | `diffotter workspace queue` | `diffotter_get_workspace_queue` | - |
| `GET /v1/workspace/queue/views` | `diffotter workspace queue-views list` | - | - |
| `GET /v1/workspace/retention` | `diffotter workspace retention show` | - | - |
| `GET /v1/workspace/security-posture` | `diffotter workspace posture` | - | - |
| `GET /v1/workspace/usage` | `diffotter workspace usage` | - | - |
| `PATCH /scim/v2/Groups/{groupId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `PATCH /scim/v2/Users/{userId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `PATCH /v1/findings/{findingId}` | `diffotter findings triage` | `diffotter_triage_finding` | - |
| `PATCH /v1/notes/{noteId}` | `diffotter notes update` | - | - |
| `PATCH /v1/policy/learnings/{ruleId}` | `diffotter policy learnings update --yes` | - | - |
| `PATCH /v1/repos/{owner}/{repo}` | `diffotter repos set --yes` | - | - |
| `PATCH /v1/rules/{ruleId}` | `diffotter policy learnings update` | - | - |
| `PATCH /v1/settings/runtime` | - | - | CLI settings set arrives in Wave 5 (R51-04) |
| `POST /scim/v2/Groups` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `POST /scim/v2/Users` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `POST /v1/admin/retention/prune` | `diffotter workspace retention prune --yes` | - | instance-wide operate route; --dry-run previews apply=false, --yes sends apply=true, never silently prunes |
| `POST /v1/auth/oidc/logout` | - | - | OIDC browser login and session plumbing |
| `POST /v1/connect/agents` | `diffotter connect create` | - | token issuance stays a human operator action; MCP never mints credentials |
| `POST /v1/local/refresh` | `diffotter local refresh` | - | - |
| `POST /v1/mcp` | - | `diffotter_* task tools (transport endpoint)` | Streamable HTTP MCP endpoint; same task-shaped tools as stdio `diffotter mcp serve` |
| `POST /v1/pilot/compare` | `diffotter pilot server-compare` | - | - |
| `POST /v1/policy/explain` | `diffotter policy explain` | `diffotter_explain_policy` | - |
| `POST /v1/policy/learnings` | `diffotter policy learnings create` | - | - |
| `POST /v1/policy/suggestions/apply` | `diffotter policy apply-suggestions --yes` | - | - |
| `POST /v1/policy/validate` | `diffotter policy validate` | `diffotter_validate_policy` | - |
| `POST /v1/providers` | - | - | CLI providers add arrives in Wave 5 (R50-02) |
| `POST /v1/providers/detect` | - | - | offline key-prefix UI helper; CLI providers add accepts explicit protocol flags |
| `POST /v1/providers/test` | - | - | CLI providers test arrives in Wave 5 (R50-02) |
| `POST /v1/repos/{owner}/{repo}/dismiss-notice` | - | - | UI notice dismissal for disconnected repositories |
| `POST /v1/review/patch` | `diffotter review server` | - | - |
| `POST /v1/reviews` | `diffotter review store` | `diffotter_review_patch` | - |
| `POST /v1/rules` | `diffotter policy learnings create` | - | - |
| `POST /v1/rules/import-guidelines` | `diffotter policy learnings create` | - | - |
| `POST /v1/runs/{runId}/ask` | `diffotter runs ask` | `diffotter_ask_review` | - |
| `POST /v1/runs/{runId}/checks/rerun` | `diffotter runs rerun-checks` | `diffotter_rerun_checks` | - |
| `POST /v1/runs/{runId}/checks/{checkId}/ignore` | `diffotter runs ignore-check` | `diffotter_ignore_check` | - |
| `POST /v1/runs/{runId}/publish` | `diffotter runs publish --yes` | `diffotter_publish_review` | - |
| `POST /v1/runs/{runId}/publish-preview` | `diffotter runs publish-preview` | `diffotter_preview_publish` | - |
| `POST /v1/settings/looks` | - | - | chosen by eye on the Review look page; from the CLI set output.appearance.look with diffotter settings studio set |
| `POST /v1/settings/runtime/sync` | - | - | CLI settings sync arrives in Wave 5 (R51-04) |
| `POST /v1/settings/studio/preview` | `diffotter settings studio preview` | - | - |
| `POST /v1/setup` | `diffotter setup remote set --yes` | - | - |
| `POST /v1/setup/verify` | `diffotter setup remote verify` | - | - |
| `POST /v1/snapshots/{snapshotId}/notes` | `diffotter snapshots note` | `diffotter_add_review_note` | - |
| `POST /v1/snapshots/{snapshotId}/runs` | `diffotter runs recreate` | - | - |
| `POST /v1/workspace/queue/views` | `diffotter workspace queue-views create` | - | - |
| `PUT /scim/v2/Groups/{groupId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `PUT /scim/v2/Users/{userId}` | - | - | SCIM 2.0 identity-provider provisioning protocol (IdP plumbing) |
| `PUT /v1/budgets` | - | - | CLI budget set arrives in Wave 5 (R50-07) |
| `PUT /v1/providers/order` | - | - | CLI providers order arrives in Wave 5 (R50-02) |
| `PUT /v1/providers/routing` | - | - | CLI providers order arrives in Wave 5 (R50-03) |
| `PUT /v1/providers/{providerId}/models/{modelId}/price` | - | - | CLI providers models arrives in Wave 5 (R50-02) |
| `PUT /v1/settings/studio` | `diffotter settings studio set --yes` | - | - |
| `PUT /v1/snapshots/{snapshotId}/file-reviews` | `diffotter snapshots mark` | `diffotter_mark_file_reviewed` | - |
| `PUT /v1/workspace/retention` | `diffotter workspace retention set --yes` | - | - |

Totals: 127 operations, 82 covered by CLI or MCP, 45 design exclusions, 25 with an MCP tool.
