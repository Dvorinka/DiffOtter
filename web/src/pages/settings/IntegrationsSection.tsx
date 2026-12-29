import React, { useCallback, useEffect, useState } from "react";
import { GitBranch, Globe, Link2, Save, ShieldAlert, Webhook } from "lucide-react";
import { api } from "@/api/client";
import { UnderlineTabs } from "@/components/Page";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Alert, Input, Label } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";
import { ConnectPage } from "@/pages/ConnectPage";

interface IntegrationsSectionProps {
  workspace: string;
  initialTab?: "issues" | "mcp";
  onTabChange?: (tab: "issues" | "mcp") => void;
  onOpenSystem: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

type IntegrationDialogKey = "linear" | "sentry" | "jira" | "parcelot" | null;

export function IntegrationsSection({
  workspace,
  initialTab = "issues",
  onTabChange,
  onOpenSystem,
  onNotify,
  canOperate,
}: IntegrationsSectionProps): React.ReactElement {
  const [tab, setTab] = useState<"issues" | "mcp">(initialTab);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [keySet, setKeySet] = useState<Record<string, boolean>>({});
  const [editing, setEditing] = useState<IntegrationDialogKey>(null);

  // Dialog draft inputs (secrets stay write-only)
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);

  const load = useCallback(async () => {
    if (!canOperate) return;
    try {
      const rt = await api.getRuntimeSettings();
      const map: Record<string, string> = {};
      const secrets: Record<string, boolean> = {};
      for (const f of rt.fields) {
        if (f.secret) secrets[f.key] = Boolean(f.keySet);
        else if (f.value !== undefined) map[f.key] = f.value;
      }
      setFields(map);
      setKeySet(secrets);
    } catch {
      // Runtime settings may be unavailable before backend merge.
    }
  }, [canOperate]);

  useEffect(() => {
    void load();
  }, [load]);

  function handleTab(next: "issues" | "mcp") {
    setTab(next);
    onTabChange?.(next);
  }

  async function toggleBool(key: string, next: boolean, label: string) {
    setFields((prev) => ({ ...prev, [key]: String(next) }));
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ [key]: String(next) });
      onNotify(`${label} ${next ? "enabled" : "disabled"}.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : `Failed to update ${label}`, "error");
    }
  }

  function openEditor(which: IntegrationDialogKey) {
    setDraft({
      linearTeamKey: fields.linearTeamKey ?? "",
      linearApiKey: "",
      sentryUrl: fields.sentryUrl || "https://sentry.io",
      sentryOrg: fields.sentryOrg ?? "",
      sentryProject: fields.sentryProject ?? "",
      sentryAuthToken: "",
      jiraUrl: fields.jiraUrl ?? "",
      jiraProjectKey: fields.jiraProjectKey ?? "",
      jiraApiToken: "",
      parcelotUrl: fields.parcelotUrl ?? "",
      parcelotProject: fields.parcelotProject ?? "",
      parcelotToken: "",
    });
    setEditing(which);
  }

  async function saveDraft(values: Record<string, string>, enableKey?: string) {
    const clean: Record<string, string> = {};
    for (const [k, v] of Object.entries(values)) {
      if (v !== "") clean[k] = v.trim();
    }
    if (enableKey) clean[enableKey] = "true";
    setSaving(true);
    try {
      await api.patchRuntimeSettings(clean);
      setEditing(null);
      onNotify("Saved integration settings.", "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save integration", "error");
    } finally {
      setSaving(false);
    }
  }

  const gitIssuesOn = fields.gitIssuesEnabled === "true";
  const linearOn = fields.linearEnabled === "true";
  const sentryOn = fields.sentryEnabled === "true";
  const jiraOn = fields.jiraEnabled === "true";
  const parcelotSet = Boolean(fields.parcelotUrl);

  return (
    <div className="flex flex-col gap-5" data-testid="settings-integrations">
      <div>
        <h2 className="font-serif text-[30px] font-normal leading-none tracking-[-0.005em] text-ink">Integrations</h2>
        <p className="mt-0.5 text-[13px] text-ink-muted">
          Connect issue trackers, error context, and MCP coding agents. Every connector stays off with zero outbound calls until enabled.
        </p>
      </div>

      <UnderlineTabs
        label="Integrations view"
        value={tab}
        onChange={handleTab}
        options={[
          { value: "issues", label: "Issues & context", testId: "integrations-tab-issues" },
          { value: "mcp", label: "MCP agents & tokens", testId: "integrations-tab-mcp" },
        ]}
      />

      {tab === "issues" ? (
        <div className="flex flex-col gap-4">
          <Alert variant="neutral">
            All issue and error connectors are read-only, SSRF-guarded, and off by default. Secrets are write-only and never returned by the API.
          </Alert>

          <div className="grid gap-3 md:grid-cols-2">
            {/* Git Issues */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start gap-3">
                <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-inset text-ink">
                  <GitBranch className="size-4" />
                </span>
                <div className="min-w-0">
                  <h3 className="text-[14px] font-semibold text-ink">Git Issues</h3>
                  <p className="mt-0.5 text-[12.5px] text-ink-muted">
                    Read issues from GitHub, GitLab, Bitbucket, or Forgejo using your existing forge integration so reviews verify what each PR implements.
                  </p>
                </div>
              </div>
              <div className="border-t border-line pt-2">
                <SwitchRow
                  label={gitIssuesOn ? "Enabled" : "Off"}
                  checked={gitIssuesOn}
                  onChange={(v) => void toggleBool("gitIssuesEnabled", v, "Git Issues")}
                  disabled={!canOperate}
                />
              </div>
            </article>

            {/* Linear */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-3">
                  <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-inset text-ink">
                    <Link2 className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <h3 className="text-[14px] font-semibold text-ink">Linear</h3>
                    <p className="mt-0.5 text-[12.5px] text-ink-muted">
                      Check PRs against linked Linear issue requirements and acceptance criteria.
                    </p>
                    {fields.linearTeamKey ? (
                      <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                        Team: {fields.linearTeamKey}{keySet.linearApiKey ? " - key set" : ""}
                      </p>
                    ) : null}
                  </div>
                </div>
                <Button variant="outline" size="sm" className="h-7 shrink-0 text-xs" onClick={() => openEditor("linear")} disabled={!canOperate}>
                  Configure
                </Button>
              </div>
              <div className="border-t border-line pt-2">
                <SwitchRow
                  label={linearOn ? "Enabled" : "Off"}
                  checked={linearOn}
                  onChange={(v) => void toggleBool("linearEnabled", v, "Linear")}
                  disabled={!canOperate}
                />
              </div>
            </article>

            {/* Sentry */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-3">
                  <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-inset text-ink">
                    <ShieldAlert className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <h3 className="text-[14px] font-semibold text-ink">Sentry</h3>
                    <p className="mt-0.5 text-[12.5px] text-ink-muted">
                      Pull recent error context for changed files and surface regressions during review.
                    </p>
                    {fields.sentryOrg || fields.sentryProject ? (
                      <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                        {fields.sentryOrg || "-"}/{fields.sentryProject || "-"}{keySet.sentryAuthToken ? " - token set" : ""}
                      </p>
                    ) : null}
                  </div>
                </div>
                <Button variant="outline" size="sm" className="h-7 shrink-0 text-xs" onClick={() => openEditor("sentry")} disabled={!canOperate}>
                  Configure
                </Button>
              </div>
              <div className="border-t border-line pt-2">
                <SwitchRow
                  label={sentryOn ? "Enabled" : "Off"}
                  checked={sentryOn}
                  onChange={(v) => void toggleBool("sentryEnabled", v, "Sentry")}
                  disabled={!canOperate}
                />
              </div>
            </article>

            {/* Jira */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-3">
                  <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-inset text-ink">
                    <Globe className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <h3 className="text-[14px] font-semibold text-ink">Jira</h3>
                    <p className="mt-0.5 text-[12.5px] text-ink-muted">
                      Validate PR scope and acceptance checks against Jira Cloud or self-hosted tickets.
                    </p>
                    {fields.jiraProjectKey ? (
                      <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                        Project: {fields.jiraProjectKey}{keySet.jiraApiToken ? " - token set" : ""}
                      </p>
                    ) : null}
                  </div>
                </div>
                <Button variant="outline" size="sm" className="h-7 shrink-0 text-xs" onClick={() => openEditor("jira")} disabled={!canOperate}>
                  Configure
                </Button>
              </div>
              <div className="border-t border-line pt-2">
                <SwitchRow
                  label={jiraOn ? "Enabled" : "Off"}
                  checked={jiraOn}
                  onChange={(v) => void toggleBool("jiraEnabled", v, "Jira")}
                  disabled={!canOperate}
                />
              </div>
            </article>

            {/* Parcelot */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <h3 className="text-[14px] font-semibold text-ink">Parcelot SARIF bridge</h3>
                  <p className="mt-0.5 text-[12.5px] text-ink-muted">
                    Import dependency health and SARIF 2.1.0 security scans from a pinned self-hosted Parcelot endpoint.
                  </p>
                  {parcelotSet ? (
                    <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                      {fields.parcelotUrl}{fields.parcelotProject ? ` (${fields.parcelotProject})` : ""}
                    </p>
                  ) : null}
                </div>
                <Button variant="outline" size="sm" className="h-7 shrink-0 text-xs" onClick={() => openEditor("parcelot")} disabled={!canOperate}>
                  Configure
                </Button>
              </div>
            </article>

            {/* Outbound webhooks */}
            <article className="panel flex flex-col justify-between gap-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-3">
                  <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-inset text-ink">
                    <Webhook className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <h3 className="text-[14px] font-semibold text-ink">Outbound webhooks &amp; Slack/Discord</h3>
                    <p className="mt-0.5 text-[12.5px] text-ink-muted">
                      HMAC-signed webhook outbox with backoff and dead-letter tracking. Configured through System runtime settings.
                    </p>
                  </div>
                </div>
                <Button variant="outline" size="sm" className="h-7 shrink-0 text-xs" onClick={onOpenSystem}>
                  System
                </Button>
              </div>
            </article>
          </div>
        </div>
      ) : (
        <div data-testid="settings-agents">
          <ConnectPage workspace={workspace} onNotify={onNotify} />
        </div>
      )}

      {/* Integration Config Dialog */}
      <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>
              {editing === "linear"
                ? "Configure Linear"
                : editing === "sentry"
                  ? "Configure Sentry"
                  : editing === "jira"
                    ? "Configure Jira"
                    : "Configure Parcelot"}
            </DialogTitle>
            <DialogDescription>
              Secrets are write-only and stored sealed. Leave a secret field empty to keep the existing value.
            </DialogDescription>
          </DialogHeader>

          {editing === "linear" ? (
            <div className="flex flex-col gap-3">
              <div>
                <Label htmlFor="int-linear-team">Team key</Label>
                <Input
                  id="int-linear-team"
                  value={draft.linearTeamKey ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, linearTeamKey: e.target.value }))}
                  placeholder="ENG"
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div>
                <Label htmlFor="int-linear-key">API key (write-only)</Label>
                <Input
                  id="int-linear-key"
                  type="password"
                  value={draft.linearApiKey ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, linearApiKey: e.target.value }))}
                  placeholder={keySet.linearApiKey ? "Saved (leave blank to keep)" : "lin_api_..."}
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div className="mt-2 flex justify-end gap-2">
                <Button variant="ghost" size="sm" onClick={() => setEditing(null)}>Cancel</Button>
                <Button size="sm" disabled={saving} onClick={() => void saveDraft({ linearTeamKey: draft.linearTeamKey ?? "", linearApiKey: draft.linearApiKey ?? "" }, "linearEnabled")}>
                  <Save className="size-3.5" /> Save &amp; enable
                </Button>
              </div>
            </div>
          ) : null}

          {editing === "sentry" ? (
            <div className="flex flex-col gap-3">
              <div>
                <Label htmlFor="int-sentry-url">Sentry URL</Label>
                <Input
                  id="int-sentry-url"
                  value={draft.sentryUrl ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, sentryUrl: e.target.value }))}
                  placeholder="https://sentry.io"
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <Label htmlFor="int-sentry-org">Org slug</Label>
                  <Input id="int-sentry-org" value={draft.sentryOrg ?? ""} onChange={(e) => setDraft((d) => ({ ...d, sentryOrg: e.target.value }))} className="mt-1 font-mono text-xs" />
                </div>
                <div>
                  <Label htmlFor="int-sentry-proj">Project slug</Label>
                  <Input id="int-sentry-proj" value={draft.sentryProject ?? ""} onChange={(e) => setDraft((d) => ({ ...d, sentryProject: e.target.value }))} className="mt-1 font-mono text-xs" />
                </div>
              </div>
              <div>
                <Label htmlFor="int-sentry-tok">Auth token (write-only)</Label>
                <Input
                  id="int-sentry-tok"
                  type="password"
                  value={draft.sentryAuthToken ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, sentryAuthToken: e.target.value }))}
                  placeholder={keySet.sentryAuthToken ? "Saved (leave blank to keep)" : "sntrys_..."}
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div className="mt-2 flex justify-end gap-2">
                <Button variant="ghost" size="sm" onClick={() => setEditing(null)}>Cancel</Button>
                <Button size="sm" disabled={saving} onClick={() => void saveDraft({ sentryUrl: draft.sentryUrl ?? "", sentryOrg: draft.sentryOrg ?? "", sentryProject: draft.sentryProject ?? "", sentryAuthToken: draft.sentryAuthToken ?? "" }, "sentryEnabled")}>
                  <Save className="size-3.5" /> Save &amp; enable
                </Button>
              </div>
            </div>
          ) : null}

          {editing === "jira" ? (
            <div className="flex flex-col gap-3">
              <div>
                <Label htmlFor="int-jira-url">Jira URL</Label>
                <Input
                  id="int-jira-url"
                  value={draft.jiraUrl ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, jiraUrl: e.target.value }))}
                  placeholder="https://org.atlassian.net"
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div>
                <Label htmlFor="int-jira-key">Project key</Label>
                <Input
                  id="int-jira-key"
                  value={draft.jiraProjectKey ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, jiraProjectKey: e.target.value }))}
                  placeholder="PAY"
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div>
                <Label htmlFor="int-jira-tok">API token (write-only)</Label>
                <Input
                  id="int-jira-tok"
                  type="password"
                  value={draft.jiraApiToken ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, jiraApiToken: e.target.value }))}
                  placeholder={keySet.jiraApiToken ? "Saved (leave blank to keep)" : "API token"}
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div className="mt-2 flex justify-end gap-2">
                <Button variant="ghost" size="sm" onClick={() => setEditing(null)}>Cancel</Button>
                <Button size="sm" disabled={saving} onClick={() => void saveDraft({ jiraUrl: draft.jiraUrl ?? "", jiraProjectKey: draft.jiraProjectKey ?? "", jiraApiToken: draft.jiraApiToken ?? "" }, "jiraEnabled")}>
                  <Save className="size-3.5" /> Save &amp; enable
                </Button>
              </div>
            </div>
          ) : null}

          {editing === "parcelot" ? (
            <div className="flex flex-col gap-3">
              <div>
                <Label htmlFor="int-parc-url">Parcelot HTTPS URL</Label>
                <Input
                  id="int-parc-url"
                  value={draft.parcelotUrl ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, parcelotUrl: e.target.value }))}
                  placeholder="https://parcelot.internal"
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div>
                <Label htmlFor="int-parc-proj">Project</Label>
                <Input id="int-parc-proj" value={draft.parcelotProject ?? ""} onChange={(e) => setDraft((d) => ({ ...d, parcelotProject: e.target.value }))} className="mt-1 font-mono text-xs" />
              </div>
              <div>
                <Label htmlFor="int-parc-tok">Bearer token (write-only)</Label>
                <Input
                  id="int-parc-tok"
                  type="password"
                  value={draft.parcelotToken ?? ""}
                  onChange={(e) => setDraft((d) => ({ ...d, parcelotToken: e.target.value }))}
                  placeholder={keySet.parcelotToken ? "Saved (leave blank to keep)" : "Bearer token"}
                  className="mt-1 font-mono text-xs"
                />
              </div>
              <div className="mt-2 flex justify-end gap-2">
                <Button variant="ghost" size="sm" onClick={() => setEditing(null)}>Cancel</Button>
                <Button size="sm" disabled={saving} onClick={() => void saveDraft({ parcelotUrl: draft.parcelotUrl ?? "", parcelotProject: draft.parcelotProject ?? "", parcelotToken: draft.parcelotToken ?? "" })}>
                  <Save className="size-3.5" /> Save
                </Button>
              </div>
            </div>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}
