import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  Clock,
  Copy,
  KeyRound,
  Plug,
  RefreshCw,
  ShieldCheck,
  Terminal,
  Trash2,
} from "lucide-react";
import { api, type ConnectAgent, type ConnectAgentCreateResponse } from "@/api/client";
import { EmptyState, PageHead, PanelHead } from "@/components/Page";
import { Alert, Input, Label, SelectField, Skeleton } from "@/components/ui/primitives";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

type ClientKey = "claude" | "codex" | "cursor" | "opencode" | "vscode" | "http";

const CLIENT_LABELS: Array<{ key: ClientKey; label: string; path: string }> = [
  { key: "claude", label: "Claude Code", path: ".claude.json / .mcp.json" },
  { key: "codex", label: "Codex CLI", path: "~/.codex/config.toml" },
  { key: "cursor", label: "Cursor", path: "~/.cursor/mcp.json" },
  { key: "opencode", label: "OpenCode", path: "~/.config/opencode/opencode.json" },
  { key: "vscode", label: "VS Code", path: "~/.config/Code/User/mcp.json" },
  { key: "http", label: "Streamable HTTP", path: "/v1/mcp" },
];

const CAPABILITY_LABELS: Record<string, string> = {
  read: "Read only",
  review: "Review (triage, notes, checks)",
  operate: "Operate (admin writes)",
};

function mcpURL(): string {
  const origin = typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:8080";
  return `${origin.replace(/\/$/, "")}/v1/mcp`;
}

function clientSnippet(client: ClientKey, url: string, token: string): string {
  const bearer = token ? `Bearer ${token}` : "Bearer <your-scoped-token>";
  switch (client) {
    case "claude":
      return JSON.stringify(
        {
          mcpServers: {
            diffotter: { type: "http", url, headers: { Authorization: bearer } },
          },
        },
        null,
        2,
      );
    case "codex":
      return `[mcp_servers.diffotter]\nurl = "${url}"\nhttp_headers = { Authorization = "${bearer}" }\n`;
    case "cursor":
      return JSON.stringify(
        {
          mcpServers: {
            diffotter: { url, headers: { Authorization: bearer } },
          },
        },
        null,
        2,
      );
    case "opencode":
      return JSON.stringify(
        {
          mcp: {
            diffotter: { type: "remote", url, headers: { Authorization: bearer }, enabled: true },
          },
        },
        null,
        2,
      );
    case "vscode":
      return JSON.stringify(
        {
          servers: {
            diffotter: { type: "http", url, headers: { Authorization: bearer } },
          },
        },
        null,
        2,
      );
    case "http":
    default:
      return `curl -sS -X POST "${url}" \\
  -H "Authorization: ${bearer}" \\
  -H "Content-Type: application/json" \\
  -H "Accept: application/json, text/event-stream" \\
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'`;
  }
}

function formatTimestamp(value?: string): string {
  if (!value) return "Never connected";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  return d.toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function ConnectPage({
  workspace,
  onNotify,
}: {
  workspace: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}): React.ReactElement {
  const [agents, setAgents] = useState<ConnectAgent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [targetWorkspace, setTargetWorkspace] = useState(workspace || "");
  const [capability, setCapability] = useState<"read" | "review" | "operate">("read");
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<ConnectAgentCreateResponse | null>(null);
  const [client, setClient] = useState<ClientKey>("claude");
  const [copied, setCopied] = useState("");
  const [confirmRevoke, setConfirmRevoke] = useState<string>("");
  const [busyRevoke, setBusyRevoke] = useState(false);
  const tabRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const reloadRef = useRef<HTMLButtonElement | null>(null);
  const revokeReturnFocus = useRef<string | null>(null);
  const focusReloadAfterRevoke = useRef(false);

  useEffect(() => {
    if (!targetWorkspace && workspace) setTargetWorkspace(workspace);
  }, [workspace, targetWorkspace]);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api.listConnectAgents(workspace || undefined);
      setAgents(res.agents ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load agent tokens");
    } finally {
      setLoading(false);
    }
  }, [workspace]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (loading || !focusReloadAfterRevoke.current) return;
    focusReloadAfterRevoke.current = false;
    reloadRef.current?.focus();
  }, [loading]);

  const url = useMemo(() => mcpURL(), []);
  const tokenForSnippet = created?.token ?? "";
  const snippet = useMemo(() => clientSnippet(client, url, tokenForSnippet), [client, url, tokenForSnippet]);
  const activeClient = CLIENT_LABELS.find((c) => c.key === client) ?? CLIENT_LABELS[0]!;
  const activeAgent = agents.find((a) => a.id === confirmRevoke);

  const selectClient = useCallback((next: ClientKey) => {
    setClient(next);
    setCopied("");
  }, []);

  const onTabKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    let nextIndex = -1;
    if (event.key === "ArrowRight" || event.key === "ArrowDown") nextIndex = (index + 1) % CLIENT_LABELS.length;
    else if (event.key === "ArrowLeft" || event.key === "ArrowUp")
      nextIndex = (index - 1 + CLIENT_LABELS.length) % CLIENT_LABELS.length;
    else if (event.key === "Home") nextIndex = 0;
    else if (event.key === "End") nextIndex = CLIENT_LABELS.length - 1;
    if (nextIndex < 0) return;
    event.preventDefault();
    const next = CLIENT_LABELS[nextIndex]!;
    selectClient(next.key);
    tabRefs.current[nextIndex]?.focus();
  };

  useEffect(() => {
    if (!confirmRevoke) {
      const name = revokeReturnFocus.current;
      if (!name) return;
      revokeReturnFocus.current = null;
      document.querySelector<HTMLButtonElement>(`[data-testid="connect-revoke-${name}"]`)?.focus();
      return;
    }
    if (activeAgent) {
      document.querySelector<HTMLButtonElement>(`[data-testid="connect-cancel-revoke-${activeAgent.name}"]`)?.focus();
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      setConfirmRevoke("");
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [confirmRevoke, activeAgent]);

  async function copyText(text: string, key: string, label: string) {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
      } else {
        const area = document.createElement("textarea");
        area.value = text;
        area.setAttribute("readonly", "true");
        area.style.position = "fixed";
        area.style.opacity = "0";
        document.body.appendChild(area);
        let ok = false;
        try {
          area.select();
          ok = document.execCommand("copy");
        } finally {
          document.body.removeChild(area);
        }
        if (!ok) throw new Error("copy command failed");
      }
      setCopied(key);
      onNotify(`Copied ${label}.`, "ok");
      window.setTimeout(() => setCopied((cur) => (cur === key ? "" : cur)), 2000);
    } catch {
      onNotify("Copy failed; select the text manually.", "error");
    }
  }

  async function createToken(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      onNotify("Enter a token name.", "error");
      return;
    }
    setCreating(true);
    setError("");
    try {
      const res = await api.createConnectAgent({
        name: trimmed,
        description: description.trim() || undefined,
        workspace: targetWorkspace.trim() || undefined,
        capability,
      });
      setCreated(res);
      setName("");
      setDescription("");
      setCopied("");
      onNotify(`Created token "${res.agent.name}". Copy it now; it is shown once.`, "ok");
      await load();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not create token";
      setError(msg);
      onNotify(msg, "error");
    } finally {
      setCreating(false);
    }
  }

  async function revoke(agent: ConnectAgent) {
    if (confirmRevoke !== agent.id) {
      revokeReturnFocus.current = agent.name;
      setConfirmRevoke(agent.id);
      return;
    }
    setBusyRevoke(true);
    try {
      await api.revokeConnectAgent(agent.id, true, workspace || undefined);
      revokeReturnFocus.current = null;
      focusReloadAfterRevoke.current = true;
      setConfirmRevoke("");
      onNotify(`Revoked token "${agent.name}".`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Could not revoke token", "error");
    } finally {
      setBusyRevoke(false);
    }
  }

  return (
    <div className="flex min-w-0 flex-col gap-6" data-testid="connect-page">
      <PageHead
        level={2}
        title="Connect"
        actions={
          <Button ref={reloadRef} variant="outline" size="sm" onClick={() => void load()} disabled={loading} data-testid="connect-reload">
            <RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
            Reload
          </Button>
        }
      >
        Create a scoped token for an AI agent, copy the config for your client, and see when each agent last connected. Tokens default to read-only; writes are opt-in per token. Only the token hash is stored, so the token value is shown once.
      </PageHead>

      {error ? (
        <Alert variant="danger" data-testid="connect-error">
          <p>{error}</p>
        </Alert>
      ) : null}

      <div className="grid min-w-0 grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.05fr)]">
        <section className="panel flex min-w-0 flex-col" data-testid="connect-create-panel">
          <PanelHead title="Create scoped token" hint="Read-only by default; choose review or operate only when the agent needs to write." />
          <form className="flex min-w-0 flex-col gap-3 p-4" onSubmit={(e) => void createToken(e)}>
            <div className="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor="connect-name">Name</Label>
                <Input
                  id="connect-name"
                  data-testid="connect-create-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="docs-agent"
                  maxLength={64}
                  autoComplete="off"
                />
              </div>
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor="connect-workspace">Workspace</Label>
                <Input
                  id="connect-workspace"
                  data-testid="connect-create-workspace"
                  value={targetWorkspace}
                  onChange={(e) => setTargetWorkspace(e.target.value)}
                  placeholder={workspace || "shadow"}
                  maxLength={128}
                  autoComplete="off"
                />
              </div>
            </div>
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor="connect-description">Description (optional)</Label>
              <Input
                id="connect-description"
                data-testid="connect-create-description"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="Triages findings on payments-api"
                maxLength={200}
                autoComplete="off"
              />
            </div>
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor="connect-capability">Capability</Label>
              <SelectField
                id="connect-capability"
                wrapperClassName="w-full"
                data-testid="connect-create-capability"
                value={capability}
                onChange={(e) => setCapability(e.target.value as "read" | "review" | "operate")}
              >
                <option value="read">Read only (default)</option>
                <option value="review">Review (triage, notes, checks)</option>
                <option value="operate">Operate (admin writes)</option>
              </SelectField>
              <p className="text-[13px] text-ink-muted">
                {CAPABILITY_LABELS[capability]} on the selected workspace. A read token cannot triage findings, write notes, create reviews or publish.
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="sm" disabled={creating} data-testid="connect-create-submit">
                <KeyRound className="size-3.5" />
                {creating ? "Creating..." : "Create token"}
              </Button>
              <span className="text-[12.5px] text-ink-subtle">
                Tokens are never accepted as CLI arguments; pipe them on stdin or set DIFFOTTER_API_TOKEN.
              </span>
            </div>
          </form>

          {created ? (
            <div className="border-t border-line p-4" data-testid="connect-token-once">
              <Alert variant="neutral">
                <div className="flex flex-col gap-2">
                  <p className="font-medium text-ink">
                    Token for <strong>{created.agent.name}</strong> is shown once. Copy it now.
                  </p>
                  <div className="flex flex-wrap items-center gap-2">
                    <code
                      className="max-w-full break-all rounded-md bg-surface-inset px-2 py-1 font-mono text-[12.5px] text-ink"
                      data-testid="connect-token-value"
                    >
                      {created.token}
                    </code>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void copyText(created.token, "token", "token")}
                      data-testid="connect-token-copy"
                    >
                      {copied === "token" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                      {copied === "token" ? "Copied" : "Copy token"}
                    </Button>
                  </div>
                  <p className="text-[12.5px] text-ink-muted">
                    {created.notice}
                  </p>
                </div>
              </Alert>
            </div>
          ) : null}
        </section>

        <section className="panel flex min-w-0 flex-col" data-testid="connect-config-panel">
          <PanelHead title="Client config" hint="Paste into your MCP client. The token field uses the token above until you reload the page." />
          <div className="flex min-w-0 flex-col gap-3 p-4">
            <div role="tablist" aria-label="MCP client config" className="flex flex-wrap gap-1.5">
              {CLIENT_LABELS.map((c, index) => (
                <button
                  key={c.key}
                  ref={(el) => {
                    tabRefs.current[index] = el;
                  }}
                  id={`connect-client-tab-${c.key}`}
                  type="button"
                  role="tab"
                  aria-selected={client === c.key}
                  aria-controls="connect-client-panel"
                  tabIndex={client === c.key ? 0 : -1}
                  data-testid={`connect-client-tab-${c.key}`}
                  onClick={() => selectClient(c.key)}
                  onKeyDown={(event) => onTabKeyDown(event, index)}
                  className={cn(
                    "rounded-lg px-2.5 py-1 text-[12.5px] font-medium cursor-pointer transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ink-subtle",
                    client === c.key
                      ? "bg-ink text-surface"
                      : "bg-surface-inset text-ink-subtle hover:text-ink",
                  )}
                >
                  {c.label}
                </button>
              ))}
            </div>
            <div
              role="tabpanel"
              id="connect-client-panel"
              aria-labelledby={`connect-client-tab-${client}`}
              className="flex min-w-0 flex-col gap-3"
            >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-[13px] text-ink-muted">
                <Terminal className="mr-1 inline size-3.5" />
                <code className="font-mono text-[12.5px]">{activeClient.path}</code> · Streamable HTTP endpoint <code className="font-mono text-[12.5px]">/v1/mcp</code>
              </p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void copyText(snippet, "snippet", `${activeClient.label} config`)}
                data-testid="connect-copy-snippet"
              >
                {copied === "snippet" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                {copied === "snippet" ? "Copied" : "Copy config"}
              </Button>
            </div>
            <pre
              tabIndex={0}
              aria-label={`${activeClient.label} MCP configuration`}
              data-testid="connect-snippet"
              className="min-w-0 max-w-full overflow-x-auto rounded-xl border border-line bg-surface-inset p-3 font-mono text-[12.5px] leading-relaxed text-ink"
            >
              <code>{snippet}</code>
            </pre>
            <p className="text-[12.5px] text-ink-muted" data-testid="connect-install-hint">
              Terminal install: <code className="font-mono">diffotter mcp install {client === "http" ? "claude" : client}</code> previews and writes the stdio config. Local stdio server: <code className="font-mono">diffotter mcp serve --local</code>.
            </p>
            </div>
          </div>
        </section>
      </div>

      <section className="panel flex min-w-0 flex-col" data-testid="connect-agents-panel">
        <PanelHead
          title="Agent tokens"
          hint="Scoped tokens with workspace and capability; last connected time updates whenever the token reaches /v1/mcp."
        />
        {loading ? (
          <div className="flex flex-col gap-2 p-4">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : error ? (
          <div className="p-4 text-[13px] text-ink-muted" data-testid="connect-agents-unavailable">
            Agent tokens are unavailable until the error above is resolved. Use Reload to try again.
          </div>
        ) : agents.length === 0 ? (
          <EmptyState title="No agent tokens yet" testId="connect-empty">
            Create a scoped token above, then paste the client config into your MCP client.
          </EmptyState>
        ) : (
          <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Agent tokens table">
            <table className="w-full min-w-[640px] border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-line text-[12px] uppercase tracking-wide text-ink-subtle">
                  <th className="px-4 py-2 font-medium">Agent</th>
                  <th className="px-4 py-2 font-medium">Workspace</th>
                  <th className="px-4 py-2 font-medium">Capability</th>
                  <th className="px-4 py-2 font-medium">Last connected</th>
                  <th className="px-4 py-2 font-medium">Status</th>
                  <th className="px-4 py-2 text-right font-medium">Action</th>
                </tr>
              </thead>
              <tbody>
                {agents.map((agent) => (
                  <tr
                    key={agent.id}
                    className={cn("border-b border-line last:border-b-0", agent.revoked && "opacity-60")}
                    data-testid={`connect-agent-row-${agent.name}`}
                  >
                    <td className="px-4 py-2.5 align-top">
                      <div className="flex flex-col gap-0.5">
                        <span className="font-medium text-ink">{agent.name}</span>
                        {agent.description ? <span className="text-[12.5px] text-ink-muted">{agent.description}</span> : null}
                        <span className="font-mono text-[11.5px] text-ink-subtle">{agent.id}</span>
                      </div>
                    </td>
                    <td className="px-4 py-2.5 align-top">
                      <div className="flex flex-wrap gap-1">
                        {(agent.workspaces ?? []).map((ws) => (
                          <span key={ws} className="rounded-md bg-surface-inset px-1.5 py-0.5 font-mono text-[11.5px] text-ink-muted">
                            {ws}
                          </span>
                        ))}
                        {(agent.workspaces ?? []).length === 0 ? <span className="text-ink-subtle">-</span> : null}
                      </div>
                    </td>
                    <td className="px-4 py-2.5 align-top">
                      <div className="flex flex-wrap gap-1">
                        {(agent.capabilities ?? []).map((cap) => (
                          <span
                            key={cap}
                            className={cn(
                              "rounded-md px-1.5 py-0.5 text-[11.5px] font-medium",
                              cap === "read"
                                ? "bg-seg-done/15 text-ink"
                                : "bg-amber-brand/20 text-ink",
                            )}
                          >
                            {cap}
                          </span>
                        ))}
                      </div>
                    </td>
                    <td className="px-4 py-2.5 align-top" data-testid={`connect-agent-last-connected-${agent.name}`}>
                      <span className="inline-flex items-start gap-1.5 text-ink-muted">
                        <Clock className="mt-0.5 size-3.5 shrink-0" />
                        <span className="flex flex-col">
                          <span>{formatTimestamp(agent.lastConnectedAt)}</span>
                          {agent.lastClient ? (
                            <span className="font-mono text-[11.5px] text-ink-subtle">{agent.lastClient}</span>
                          ) : null}
                        </span>
                      </span>
                    </td>
                    <td className="px-4 py-2.5 align-top">
                      {agent.revoked ? (
                        <span className="rounded-md bg-surface-inset px-1.5 py-0.5 text-[11.5px] font-medium text-ink-muted">
                          Revoked
                        </span>
                      ) : (
                        <span className="inline-flex items-center gap-1 rounded-md bg-[var(--ok)]/15 px-1.5 py-0.5 text-[11.5px] font-medium text-ink">
                          <ShieldCheck className="size-3" />
                          Active
                        </span>
                      )}
                    </td>
                    <td className="px-4 py-2.5 text-right align-top">
                      {agent.revoked ? (
                        <span className="text-[12px] text-ink-subtle">-</span>
                      ) : confirmRevoke === agent.id ? (
                        <div
                          role="group"
                          aria-label={`Confirm revoking ${agent.name}`}
                          className="flex flex-wrap justify-end gap-1.5"
                          data-testid={`connect-confirm-revoke-${agent.name}`}
                        >
                          <Button
                            type="button"
                            variant="destructive"
                            size="sm"
                            disabled={busyRevoke}
                            onClick={() => void revoke(agent)}
                            data-testid={`connect-confirm-revoke-btn-${agent.name}`}
                          >
                            {busyRevoke ? "Revoking..." : "Confirm revoke"}
                          </Button>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => setConfirmRevoke("")}
                            disabled={busyRevoke}
                            data-testid={`connect-cancel-revoke-${agent.name}`}
                            aria-label={`Cancel revoking ${agent.name}`}
                          >
                            Cancel
                          </Button>
                        </div>
                      ) : (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() => void revoke(agent)}
                          data-testid={`connect-revoke-${agent.name}`}
                          aria-label={`Revoke token ${agent.name}`}
                        >
                          <Trash2 className="size-3.5" />
                          Revoke
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="panel flex min-w-0 flex-col" data-testid="connect-cli-panel">
        <PanelHead title="Terminal setup" hint="The CLI exposes the same server operations with --json and scoped profiles." />
        <div className="grid min-w-0 grid-cols-1 gap-3 p-4 md:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <p className="text-[13px] font-medium text-ink">Store a server profile</p>
            <pre className="overflow-x-auto rounded-xl border border-line bg-surface-inset p-3 font-mono text-[12.5px] text-ink" tabIndex={0} role="region" aria-label="Login command">
              <code>{`export DIFFOTTER_API_TOKEN=...\ndiffotter login --server ${typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:8080"} --workspace ${workspace || "shadow"}\ndiffotter whoami --json`}</code>
            </pre>
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <p className="text-[13px] font-medium text-ink">Install a client config</p>
            <pre className="overflow-x-auto rounded-xl border border-line bg-surface-inset p-3 font-mono text-[12.5px] text-ink" tabIndex={0} role="region" aria-label="MCP install command">
              <code>{`diffotter mcp install codex --url ${url} --dry-run\nprintf '%s' "$DIFFOTTER_API_TOKEN" | diffotter mcp install codex --url ${url}`}</code>
            </pre>
            <p className="text-[12.5px] text-ink-muted">
              Export DIFFOTTER_API_TOKEN in your shell or pipe the token on stdin. Tokens are never accepted as arguments or placed in this command.
            </p>
          </div>
        </div>
        <p className="text-[12.5px] text-ink-subtle" data-testid="connect-workspace-scope-hint">
          Single-workspace workspace-wide tokens default to that workspace. Multi-workspace and repository-only tokens require an explicit workspace selection (`?workspace=` on the endpoint or a tool workspace/repository argument).
        </p>
      </section>

      <div className="flex items-center gap-2 text-[12.5px] text-ink-subtle">
        <Plug className="size-3.5" />
        Every agent write is recorded in the audit log with the token identity; read-only tokens cannot write. Publishing never merges or approves.
      </div>
    </div>
  );
}
