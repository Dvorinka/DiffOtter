# DiffOtter MCP server

DiffOtter ships an opt-in local stdio MCP (Model Context Protocol) server that exposes bounded, read-only review tools to MCP-compatible clients (T3 Code, Claude Desktop/Code, Codex CLI, and others). It is implemented in [internal/mcpserver](../internal/mcpserver/mcpserver.go) and wired as `diffotter mcp serve`.

## Guarantees

- **Read-only by construction.** The server only calls read methods on the store. It writes no files, makes no network calls, executes no commands, and never mutates review data. The optional write-proposal tool (default off) returns a bounded proposal payload for a human to apply in DiffOtter; it never applies anything itself.
- **No network by default.** The server reads from the store it was explicitly given (Postgres DSN, in-memory demo data, or a read-only local checkout capture) and writes JSON-RPC to stdout. It opens no HTTP listener and makes no outbound connections.
- **No secrets.** Errors and outputs never echo DSNs, tokens, passwords, raw source, stack traces, or OS paths. Diagnostics go to stderr only, redacted.
- **Bounded.** Request lines are capped at 64 KiB, responses at 256 KiB, list limits are capped (50 reviews / 100 findings), IDs match `^[a-zA-Z0-9_-]{1,128}$`, expected SHAs must be exact 40-character lowercase hex, and unknown JSON fields are rejected (`additionalProperties: false`).
- **Exact-SHA guard.** Tools that take `expectedHead`/`expectedBase` refuse with a `stale_head` error when the stored review does not match, without leaking the stored values.
- **Publishing stays off.** Nothing in the MCP server touches publishing gates, auto-merge, or agent execution.

## Quick start

```sh
# Synthetic demo data (no database required)
diffotter mcp serve --demo

# Postgres-backed
diffotter mcp serve --dsn "host=127.0.0.1 port=5432 user=diffotter dbname=diffotter sslmode=disable"

# Scoped to one workspace
diffotter mcp serve --dsn "..." --workspace shadow

# Local checkout capture (read-only; optional state file load, staged/base scope, policy)
diffotter mcp serve --local
diffotter mcp serve --local --state-file ~/.local/state/diffotter/state.json --staged
diffotter mcp serve --local --base main --policy .diffotter.json

# Opt-in write-proposal tool (default off)
diffotter mcp serve --demo --allow-write-proposals
```

`--local` captures the current Git checkout in memory with the same local capture/state loader as `diffotter ui --local` and never writes the state file. Pass `--state-file <path>` (or `DIFFOTTER_LOCAL_STATE_FILE`), `--state-file-quarantine` (rename a corrupt state file to `<path>.bak` and start fresh), `--staged`, `--base <ref>`, or `--policy <path>` only with `--local`. Diagnostics for local capture/state failures are redacted and never echo paths, file contents, or secrets.

stdout carries JSON-RPC responses only. Diagnostics go to stderr. SIGINT or stdin EOF exits 0.

## Client configuration

### T3 Code

Add to your T3 Code MCP configuration:

```json
{
  "mcpServers": {
    "diffotter": {
      "command": "diffotter",
      "args": ["mcp", "serve", "--dsn", "host=127.0.0.1 port=5432 user=diffotter dbname=diffotter sslmode=disable"]
    }
  }
}
```

For a local checkout without a database or server, use `--local` (optionally with `--state-file`):

```json
{
  "mcpServers": {
    "diffotter": {
      "command": "diffotter",
      "args": ["mcp", "serve", "--local", "--state-file", "/home/me/.local/state/diffotter/state.json"]
    }
  }
}
```

For a quick try without a database:

```json
{
  "mcpServers": {
    "diffotter": {
      "command": "diffotter",
      "args": ["mcp", "serve", "--demo"]
    }
  }
}
```

### Claude Desktop

Add to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "diffotter": {
      "command": "/usr/local/bin/diffotter",
      "args": ["mcp", "serve", "--demo"]
    }
  }
}
```

### Claude Code

```sh
claude mcp add diffotter -- diffotter mcp serve --demo
```

### Codex CLI

Add to `~/.codex/config.toml`:

```toml
[mcp_servers.diffotter]
command = "diffotter"
args = ["mcp", "serve", "--demo"]
```

## Tools

All tool names use the `diffotter_` prefix. Every tool is read-only unless explicitly noted.

### diffotter_list_reviews

List bounded review summaries.

| Input | Type | Description |
| --- | --- | --- |
| `limit` | integer 1..50 | Max results (default 50) |
| `workspace` | string | Workspace ID or name filter |
| `repository` | string | Repository full name (owner/name) filter |
| `state` | enum | `pending`, `completed`, `incomplete`, `failed`, `canceled` |
| `verdict` | enum | `unknown`, `clean`, `needs_attention` |

Returns: `reviews[]` (repository, workspaceId, prNumber, snapshotId, runId, head, base, state, verdict, riskLevel, riskScore, checksTotal, checksFailing, complete), `count`, `limit`, `readOnly: true`.

### diffotter_list_findings

List bounded findings for one run or snapshot.

| Input | Type | Description |
| --- | --- | --- |
| `runId` | string | Run ID (required unless `snapshotId`) |
| `snapshotId` | string | Snapshot ID (required unless `runId`; uses latest run) |
| `severity` | enum | `info`, `warning`, `error` |
| `category` | string | Exact category match |
| `limit` | integer 1..100 | Max results (default 100) |

Returns: `findings[]` (id, runId, severity, category, message truncated to 500 runes, evidence anchors capped at 8, suppressed, disposition), `count`, `limit`, `runId`, `readOnly: true`.

### diffotter_get_finding

Get one finding with evidence anchors, disposition, bounded audits and suggestion count. Raw patch/diff source and suggestion diffs are never exposed.

| Input | Type | Description |
| --- | --- | --- |
| `findingId` | string | Finding ID (required) |

Returns: `finding`, `disposition`, `dispositionNote`, `dispositionBy`, `audits[]` (capped at 20), `suggestionCount`, `suppressed`, `suppressionReason`, `readOnly: true`.

### diffotter_get_policy

Get the effective review policy: built-in defaults plus stored workspace/repository policy overrides resolved through the existing policy hierarchy, with layer/source summaries and feature toggles. Never returns secrets, tokens, DSNs, or operator config file contents.

| Input | Type | Description |
| --- | --- | --- |
| `workspace` | string | Workspace ID or name (optional) |
| `repository` | string | Repository full name (owner/name), optional |

Returns: `effectiveRevision`, `profile`, `profileSource`, `failOn`, `failOnSource`, `minSeverity`, `minSeveritySource`, `layers[]`, `overrides[]`, `featureToggles` (docstrings, finishingTouches, preMergeChecks, suggestions), `connectedTools` (redacted flags only), `workspaceId`, `repositoryId`, `readOnly: true`.

### diffotter_get_review_summary

Get a deterministic review summary for an exact reviewed SHA. Reuses the same pure summary builders as the API and CLI.

| Input | Type | Description |
| --- | --- | --- |
| `runId` | string | Run ID (required unless `snapshotId`) |
| `snapshotId` | string | Snapshot ID (required unless `runId`; uses latest run) |
| `expectedHead` | string | Exact 40-hex head SHA; mismatch refuses with `stale_head` |
| `expectedBase` | string | Exact 40-hex base SHA; mismatch refuses with `stale_head` |

Returns: `runId`, `snapshotId`, `head`, `base`, `state`, `verdict`, `complete`, `incompleteReasons[]`, `riskLevel`, `riskScore`, `riskSignals[]`, `mergeRisk`, `checks[]` (with ignore attribution), `coverage`, `changeStack` (layer titles and file counts), `finishingTouches[]` (id/name/kind/status only), `walkthrough[]`, `findingCount`, `readOnly: true`.

### diffotter_get_handoff

Get the existing supervised handoff bundle JSON (accepted findings only, exact head/base, integrity-digested) with an exact head guard. Explicitly refuses when the run has no accepted findings, is not completed, the snapshot is incomplete, or the head is stale.

| Input | Type | Description |
| --- | --- | --- |
| `runId` | string | Run ID (required unless `snapshotId`) |
| `snapshotId` | string | Snapshot ID (required unless `runId`; uses latest run) |
| `expectedHead` | string | Exact 40-hex head SHA; mismatch refuses with `stale_head` |

Returns: `handoff` (the bundle JSON), `readOnly: true`.

### diffotter_propose_review_action (opt-in only)

Only present when the server is started with `--allow-write-proposals`. Validates and returns a bounded proposal payload for a human to apply in DiffOtter. **Makes no change**: no store mutation, no audit write, no file write, no publish. Tests prove zero mutation.

| Input | Type | Description |
| --- | --- | --- |
| `action` | enum | `set_finding_disposition` or `ignore_check` |
| `targetId` | string | Finding ID (for disposition) or run ID (for check ignore) |
| `value` | string | New disposition (`open`/`accepted`/`dismissed`/`resolved`) or check ID |
| `reason` | string | Required, max 2000 bytes |
| `expectedHead` | string | Optional exact 40-hex head SHA guard |

Returns: `proposal` (action, targetId, currentValue, newValue, reason, head, runId, snapshotId), `applied: false`, `readOnly: true`, `notice` ("No change was made. A human must apply this action in DiffOtter.").

## Protocol details

- **Transport:** JSON-RPC 2.0 over newline-delimited stdio (MCP stdio convention).
- **Lifecycle:** `initialize` (protocol version negotiation over `2025-03-26` and `2024-11-05`), `notifications/initialized` (no response), `ping`, `tools/list`, `tools/call`.
- **Errors:** standard JSON-RPC codes (`-32700` parse error, `-32600` invalid request, `-32601` method not found, `-32602` invalid params) plus server-defined codes in the `-32001..-32004` range (`tool_error`, `stale_head`, `not_found`, `response_too_large`). Every error carries a stable `data.reason` string.
- **Bounds:** 64 KiB max request line, 256 KiB max response, strict ID regex `^[a-zA-Z0-9_-]{1,128}$`, exact 40-hex SHA validation, unknown fields rejected.
