import React, { useCallback, useEffect, useState } from "react";
import {
  api,
  ApiProblemError,
  type PolicyValidateResponse,
  type PullRequestRevision,
  type Repository,
  type Run,
  type StudioPreviewResponse,
  type StudioSettings,
} from "@/api/client";
import { PageHead, PanelHead } from "@/components/Page";
import { SovereigntyPanel } from "@/components/SovereigntyPanel";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField, Textarea } from "@/components/ui/primitives";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

interface StudioPageProps {
  workspace: string;
  repositories: Repository[];
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate?: boolean;
}

const SAMPLE_POLICY = JSON.stringify(
  {
    schemaVersion: 1,
    profile: "chill",
    output: {
      tone: "constructive",
      language: "en",
      sections: { summary: true, findings: true },
    },
  },
  null,
  2,
);

function prettyPolicy(raw: unknown): string {
  try {
    return JSON.stringify(raw, null, 2);
  } catch {
    return SAMPLE_POLICY;
  }
}

function errorMessage(err: unknown): string {
  if (err instanceof ApiProblemError) return err.detail;
  if (err instanceof Error) return err.message;
  return "request failed";
}

export function StudioPage({ workspace, repositories, onNotify, canOperate = true }: StudioPageProps): React.ReactElement {
  const [settings, setSettings] = useState<StudioSettings | null>(null);
  const [loadError, setLoadError] = useState<string>("");
  const [scopeRepo, setScopeRepo] = useState<string>("");
  const [policyText, setPolicyText] = useState<string>(SAMPLE_POLICY);
  const [status, setStatus] = useState<string>("");
  const [validation, setValidation] = useState<PolicyValidateResponse | null>(null);
  const [validating, setValidating] = useState(false);
  const [confirmSave, setConfirmSave] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [busy, setBusy] = useState(false);

  const [retentionDays, setRetentionDays] = useState<string>("");
  const [retentionStatus, setRetentionStatus] = useState<string>("");

  const [previewRepo, setPreviewRepo] = useState<string>("");
  const [revisions, setRevisions] = useState<PullRequestRevision[]>([]);
  const [previewSnapshot, setPreviewSnapshot] = useState<string>("");
  const [runs, setRuns] = useState<Run[]>([]);
  const [previewRun, setPreviewRun] = useState<string>("");
  const [preview, setPreview] = useState<StudioPreviewResponse | null>(null);
  const [previewBusy, setPreviewBusy] = useState(false);

  const load = useCallback(async () => {
    setLoadError("");
    try {
      const res = await api.getStudioSettings(workspace, scopeRepo || undefined);
      setSettings(res);
      const current = scopeRepo ? res.repositoryOverride : res.workspaceOverride;
      if (current?.policy) {
        setPolicyText(prettyPolicy(current.policy));
      }
      if (res.retention.retentionDays != null) {
        setRetentionDays(String(res.retention.retentionDays));
      } else {
        setRetentionDays("");
      }
    } catch (err) {
      setSettings(null);
      setLoadError(errorMessage(err));
    }
  }, [workspace, scopeRepo]);

  useEffect(() => {
    void load();
  }, [load]);

  async function runValidation() {
    setValidating(true);
    setValidation(null);
    try {
      const res = await api.validatePolicy({ policyJson: policyText });
      setValidation(res);
      setStatus(res.valid ? "Policy JSON is valid." : "Policy JSON is invalid; fix the errors before saving.");
    } catch (err) {
      setStatus(errorMessage(err));
    } finally {
      setValidating(false);
    }
  }

  async function saveOverride() {
    if (!confirmSave) {
      setStatus("Confirm the save explicitly before storing the override.");
      return;
    }
    setBusy(true);
    setStatus("");
    try {
      await api.putStudioOverride({
        workspace,
        repository: scopeRepo || undefined,
        policyJson: policyText,
      });
      onNotify("Review policy override saved.");
      setConfirmSave(false);
      await load();
      setStatus("Override saved. Future reviews in this scope use it.");
    } catch (err) {
      setStatus(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function deleteOverride() {
    if (!confirmDelete) {
      setStatus("Confirm the delete explicitly before removing the override.");
      return;
    }
    setBusy(true);
    setStatus("");
    try {
      await api.deleteStudioOverride(workspace, scopeRepo || undefined);
      onNotify("Review policy override deleted.");
      setConfirmDelete(false);
      setPolicyText(SAMPLE_POLICY);
      await load();
      setStatus("Override deleted. The scope inherits lower-precedence layers again.");
    } catch (err) {
      setStatus(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function saveRetention() {
    setRetentionStatus("");
    const trimmed = retentionDays.trim();
    const days = trimmed === "" ? null : Number.parseInt(trimmed, 10);
    if (days !== null && (!Number.isFinite(days) || days < 1 || days > 3650)) {
      setRetentionStatus("Retention days must be between 1 and 3650, or empty to inherit the 30-day default.");
      return;
    }
    try {
      await api.setWorkspaceRetention(workspace, days);
      onNotify("Workspace retention updated.");
      await load();
      setRetentionStatus("Retention updated.");
    } catch (err) {
      setRetentionStatus(errorMessage(err));
    }
  }

  async function loadRevisions(fullName: string) {
    setPreviewRepo(fullName);
    setRevisions([]);
    setRuns([]);
    setPreviewSnapshot("");
    setPreviewRun("");
    setPreview(null);
    if (!fullName) return;
    const repo = repositories.find((r) => r.fullName === fullName);
    if (!repo) return;
    try {
      const res = await api.listPullRevisions(repo.owner, repo.name, { workspace, limit: 20 });
      setRevisions(res.revisions);
    } catch {
      setRevisions([]);
    }
  }

  async function loadRuns(snapshotId: string) {
    setPreviewSnapshot(snapshotId);
    setRuns([]);
    setPreviewRun("");
    setPreview(null);
    if (!snapshotId) return;
    try {
      const res = await api.listRuns(snapshotId, workspace);
      setRuns(res.runs);
    } catch {
      setRuns([]);
    }
  }

  async function runPreview() {
    setPreviewBusy(true);
    setPreview(null);
    try {
      const res = await api.previewStudio({
        workspace,
        repository: scopeRepo || undefined,
        policyJson: policyText,
        runId: previewRun || undefined,
      });
      setPreview(res);
    } catch (err) {
      setPreview(null);
      setStatus(errorMessage(err));
    } finally {
      setPreviewBusy(false);
    }
  }

  const effective = settings?.effective;
  const currentOverride = scopeRepo ? settings?.repositoryOverride : settings?.workspaceOverride;

  return (
    <div className="flex flex-col gap-6" data-testid="studio-page">
      <PageHead title="Settings studio">
        Manage review behavior, scoped policy overrides, retention and connected tools with effective-value sources and an exact preview. To choose how a review looks, open{" "}
        <a href="#/look" className="font-medium text-ink underline underline-offset-2" data-testid="studio-look-link">Review look</a>.
      </PageHead>

      <div className="flex flex-col gap-2">
        <Label htmlFor="studio-scope">Scope</Label>
        <SelectField
          id="studio-scope"
          data-testid="studio-scope-select"
          value={scopeRepo}
          onChange={(e) => {
            setScopeRepo(e.target.value);
            setStatus("");
            setValidation(null);
            setPreview(null);
          }}
        >
          <option value="">Workspace: {workspace}</option>
          {repositories.map((r) => (
            <option key={r.id} value={r.fullName}>
              Repository: {r.fullName}
            </option>
          ))}
        </SelectField>
        <p className="text-[13px] text-ink-muted" data-testid="studio-scope-summary">
          {scopeRepo
            ? `Editing the repository override for ${scopeRepo}; the workspace override still applies below it.`
            : `Editing the workspace override for ${workspace}; repository overrides win above it.`}
        </p>
      </div>

      {loadError ? (
        <Alert variant="danger" data-testid="studio-load-error" aria-live="polite">
          {loadError}
        </Alert>
      ) : null}

      <Tabs defaultValue="behavior">
        <TabsList data-testid="studio-tabs">
          <TabsTrigger value="behavior" data-testid="studio-tab-behavior">Review behavior</TabsTrigger>
          <TabsTrigger value="overrides" data-testid="studio-tab-overrides">Overrides</TabsTrigger>
          <TabsTrigger value="retention" data-testid="studio-tab-retention">Retention</TabsTrigger>
          <TabsTrigger value="tools" data-testid="studio-tab-tools">Connected tools</TabsTrigger>
          <TabsTrigger value="preview" data-testid="studio-tab-preview">Exact preview</TabsTrigger>
        </TabsList>

        <TabsContent value="behavior" className="flex flex-col gap-4">
          <section className="flex flex-col gap-3" data-testid="studio-effective-panel">
            <PanelHead title="Effective values and sources" hint="Resolved through built-in, workspace override, then repository override precedence." />
            {effective ? (
              <div
                className="overflow-x-auto focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink"
                tabIndex={0}
                role="region"
                aria-label="Effective settings table"
              >
                <table className="w-full text-sm" data-testid="studio-effective-table">
                  <thead>
                    <tr className="text-left text-ink-muted">
                      <th className="py-1 pr-4 font-medium">Setting</th>
                      <th className="py-1 pr-4 font-medium">Value</th>
                      <th className="py-1 font-medium">Source</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    <tr data-testid="studio-effective-profile">
                      <td className="py-1 pr-4">Profile</td>
                      <td className="py-1 pr-4 font-mono">{effective.profile || "(none)"}</td>
                      <td className="py-1 font-mono text-[13px]" data-testid="studio-effective-profile-source">{effective.profileSource}</td>
                    </tr>
                    <tr data-testid="studio-effective-failon">
                      <td className="py-1 pr-4">failOn</td>
                      <td className="py-1 pr-4 font-mono">{effective.failOn}</td>
                      <td className="py-1 font-mono text-[13px]">{effective.failOnSource}</td>
                    </tr>
                    <tr data-testid="studio-effective-minseverity">
                      <td className="py-1 pr-4">minSeverity</td>
                      <td className="py-1 pr-4 font-mono">{effective.minSeverity}</td>
                      <td className="py-1 font-mono text-[13px]">{effective.minSeveritySource}</td>
                    </tr>
                    <tr data-testid="studio-effective-output">
                      <td className="py-1 pr-4">Output</td>
                      <td className="py-1 pr-4 font-mono text-[13px]">
                        {effective.output
                          ? [effective.output.tone, effective.output.language].filter(Boolean).join(" / ") || "customized"
                          : "default"}
                      </td>
                      <td className="py-1 font-mono text-[13px]">{effective.output ? "winning layer block" : "built-in"}</td>
                    </tr>
                    <tr data-testid="studio-effective-premerge">
                      <td className="py-1 pr-4">Pre-merge checks</td>
                      <td className="py-1 pr-4 font-mono text-[13px]">
                        {effective.preMergeChecks?.checks?.length ?? 0} configured
                      </td>
                      <td className="py-1 font-mono text-[13px]">{effective.preMergeChecks ? "winning layer block" : "built-in"}</td>
                    </tr>
                    <tr data-testid="studio-effective-finishing">
                      <td className="py-1 pr-4">Finishing touches</td>
                      <td className="py-1 pr-4 font-mono text-[13px]">
                        {effective.finishingTouches?.enabled ? "enabled" : "disabled"}
                      </td>
                      <td className="py-1 font-mono text-[13px]">{effective.finishingTouches ? "winning layer block" : "built-in"}</td>
                    </tr>
                    <tr data-testid="studio-effective-docstrings">
                      <td className="py-1 pr-4">Docstrings</td>
                      <td className="py-1 pr-4 font-mono text-[13px]">{effective.docstrings?.enabled ? "enabled" : "disabled"}</td>
                      <td className="py-1 font-mono text-[13px]">{effective.docstrings ? "winning layer block" : "built-in"}</td>
                    </tr>
                    <tr data-testid="studio-effective-suggestions">
                      <td className="py-1 pr-4">Suggestions</td>
                      <td className="py-1 pr-4 font-mono text-[13px]">{effective.suggestions?.enabled ? "enabled" : "disabled"}</td>
                      <td className="py-1 font-mono text-[13px]">{effective.suggestions ? "winning layer block" : "built-in"}</td>
                    </tr>
                    <tr data-testid="studio-effective-revision">
                      <td className="py-1 pr-4">Effective revision</td>
                      <td className="py-1 pr-4 font-mono text-[13px]" colSpan={2}>{effective.revision}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            ) : (
              <p className="text-sm text-ink-muted" data-testid="studio-effective-empty">Loading effective settings...</p>
            )}
          </section>

          <section className="flex flex-col gap-3" data-testid="studio-layers-panel">
            <PanelHead title="Layers" hint="Each layer's contribution to the effective policy." />
            <ul className="divide-y divide-line text-sm" data-testid="studio-layers-list">
              {(settings?.layers ?? []).map((l, i) => (
                <li key={`${l.scope}-${l.source}-${i}`} className="py-2" data-testid={`studio-layer-${i}`}>
                  <span className="font-mono text-[13px]">{l.scope}:{l.source}</span>
                  <span className="text-ink-muted"> — profile {l.profile || "(none)"}, failOn {l.failOn || "(none)"}, minSeverity {l.minSeverity || "(none)"}, {l.suppressionCount} suppressions</span>
                </li>
              ))}
              {(settings?.layers ?? []).length === 0 ? (
                <li className="py-2 text-ink-muted" data-testid="studio-layers-empty">No stored overrides; built-in defaults apply.</li>
              ) : null}
            </ul>
          </section>

          <section className="flex flex-col gap-3" data-testid="studio-suppressions-panel">
            <PanelHead title="Active suppressions" hint="Suppressions carry the provenance of the layer that supplied them." />
            <ul className="divide-y divide-line text-sm" data-testid="studio-suppressions-list">
              {(settings?.suppressions ?? []).map((s, i) => (
                <li key={`${s.category}-${s.path}-${i}`} className="py-2" data-testid={`studio-suppression-${i}`}>
                  <span className="font-mono text-[13px]">{s.category}{s.path ? ` ${s.path}` : ""}</span>
                  <span className="text-ink-muted"> — {s.reason} (from {s.scope}:{s.source})</span>
                </li>
              ))}
              {(settings?.suppressions ?? []).length === 0 ? (
                <li className="py-2 text-ink-muted">No active suppressions.</li>
              ) : null}
            </ul>
          </section>
        </TabsContent>

        <TabsContent value="overrides" className="flex flex-col gap-4">
          <section className="flex flex-col gap-3" data-testid="studio-override-panel">
            <PanelHead
              title={scopeRepo ? `Repository override: ${scopeRepo}` : `Workspace override: ${workspace}`}
              hint="Strict policy JSON (review keys only). Unknown keys, malformed or oversized documents are rejected with zero writes."
            />
            {currentOverride ? (
              <p className="text-[13px] text-ink-muted" data-testid="studio-override-current">
                Stored revision <span className="font-mono">{currentOverride.revision}</span> updated by {currentOverride.updatedBy} at {currentOverride.updatedAt}.
              </p>
            ) : (
              <p className="text-[13px] text-ink-muted" data-testid="studio-override-none">No override stored for this scope yet.</p>
            )}
            <div className="flex flex-col gap-2">
              <Label htmlFor="studio-policy-editor">Policy JSON</Label>
              <Textarea
                id="studio-policy-editor"
                data-testid="studio-policy-editor"
                className="min-h-48 font-mono text-[13px]"
                value={policyText}
                onChange={(e) => {
                  setPolicyText(e.target.value);
                  setValidation(null);
                }}
                disabled={!canOperate}
                aria-describedby="studio-editor-help"
              />
              <p id="studio-editor-help" className="text-[13px] text-ink-muted">
                {canOperate
                  ? "Saving is an explicit action and applies to future reviews in this scope."
                  : "Read-only: your capability cannot mutate overrides."}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-3">
              <Button variant="secondary" data-testid="studio-validate-btn" disabled={validating} onClick={() => void runValidation()}>
                {validating ? "Validating..." : "Validate"}
              </Button>
              {canOperate ? (
                <>
                  <label className="flex items-center gap-2 text-sm" data-testid="studio-confirm-save-wrap">
                    <input
                      type="checkbox"
                      data-testid="studio-confirm-save"
                      checked={confirmSave}
                      onChange={(e) => setConfirmSave(e.target.checked)}
                    />
                    I confirm saving this override
                  </label>
                  <Button data-testid="studio-save-override" disabled={busy || !confirmSave} onClick={() => void saveOverride()}>
                    Save override
                  </Button>
                  <label className="flex items-center gap-2 text-sm" data-testid="studio-confirm-delete-wrap">
                    <input
                      type="checkbox"
                      data-testid="studio-confirm-delete"
                      checked={confirmDelete}
                      onChange={(e) => setConfirmDelete(e.target.checked)}
                    />
                    I confirm deleting this override
                  </label>
                  <Button variant="destructive" data-testid="studio-delete-override" disabled={busy || !confirmDelete || !currentOverride} onClick={() => void deleteOverride()}>
                    Delete override
                  </Button>
                </>
              ) : null}
            </div>
            <div aria-live="polite" data-testid="studio-status" className="text-sm">
              {status ? <p data-testid="studio-status-text">{status}</p> : null}
            </div>
            {validation ? (
              <div aria-live="polite" data-testid="studio-validation-result">
                {validation.valid ? (
                  <Alert data-testid="studio-validation-ok">Policy JSON is valid. Revision {validation.policyRevision}.</Alert>
                ) : (
                  <Alert variant="danger" data-testid="studio-validation-errors">
                    <ul className="list-disc pl-5">
                      {validation.errors.map((e, i) => (
                        <li key={i} data-testid={`studio-validation-error-${i}`}>{e}</li>
                      ))}
                    </ul>
                  </Alert>
                )}
              </div>
            ) : null}
          </section>

          <section className="flex flex-col gap-3" data-testid="studio-repo-overrides-panel">
            <PanelHead title="Repository overrides in this workspace" hint="Visible summaries of stored repository-scoped overrides." />
            <ul className="divide-y divide-line text-sm" data-testid="studio-repo-overrides-list">
              {(settings?.repositoryOverrides ?? []).map((o) => (
                <li key={o.repository} className="py-2" data-testid={`studio-repo-override-${o.repository.replace(/\//g, "-")}`}>
                  <span className="font-mono text-[13px]">{o.repository}</span>
                  <span className="text-ink-muted"> — revision {o.revision}, updated by {o.updatedBy} at {o.updatedAt}</span>
                </li>
              ))}
              {(settings?.repositoryOverrides ?? []).length === 0 ? (
                <li className="py-2 text-ink-muted" data-testid="studio-repo-overrides-empty">No repository overrides stored.</li>
              ) : null}
            </ul>
          </section>
        </TabsContent>

        <TabsContent value="retention" className="flex flex-col gap-4">
          <section className="flex flex-col gap-3" data-testid="studio-retention-panel">
            <PanelHead title="Workspace retention" hint="Existing workspace retention behavior: the workspace setting wins, otherwise the 30-day global default applies." />
            {settings ? (
              <p className="text-sm" data-testid="studio-retention-display">
                Retention: <span className="font-mono" data-testid="studio-retention-value">{settings.retention.retentionDays == null ? "inherited" : `${settings.retention.retentionDays} days`}</span>
                {" "}(effective {settings.retention.effectiveDays} days, source {settings.retention.source}, default {settings.retention.defaultDays} days)
              </p>
            ) : null}
            {canOperate ? (
              <div className="flex flex-wrap items-end gap-3">
                <div className="flex flex-col gap-1">
                  <Label htmlFor="studio-retention-input">Retention days (1-3650, empty inherits default)</Label>
                  <Input
                    id="studio-retention-input"
                    data-testid="studio-retention-input"
                    inputMode="numeric"
                    value={retentionDays}
                    onChange={(e) => setRetentionDays(e.target.value)}
                    className="w-40"
                  />
                </div>
                <Button data-testid="studio-retention-save" onClick={() => void saveRetention()}>Update retention</Button>
              </div>
            ) : (
              <p className="text-[13px] text-ink-muted" data-testid="studio-retention-readonly">Read-only: updating retention requires the operate capability.</p>
            )}
            <div aria-live="polite" data-testid="studio-retention-status" className="text-sm">
              {retentionStatus ? <p>{retentionStatus}</p> : null}
            </div>
          </section>
        </TabsContent>

        <TabsContent value="tools" className="flex flex-col gap-4">
          <section className="flex flex-col gap-3" data-testid="studio-tools-panel">
            <PanelHead title="Connected tools" hint="Redacted status only. Tools are managed through environment variables and the operator config file; secret values are never rendered." />
            {settings ? (
              <>
                <div data-testid="studio-tools-parcelot" className="text-sm">
                  <span className="font-medium">Parcelot bridge: </span>
                  <span data-testid="studio-tools-parcelot-status">
                    {settings.connectedTools.parcelot.configured ? "configured" : "not configured"}
                    {settings.connectedTools.parcelot.project ? `, project ${settings.connectedTools.parcelot.project}` : ""}
                    {settings.connectedTools.parcelot.file ? `, file ${settings.connectedTools.parcelot.file}` : ""}
                    {settings.connectedTools.parcelot.tokenSet ? ", token set" : ", no token"}
                  </span>
                </div>
                <div data-testid="studio-tools-outbox" className="text-sm">
                  <span className="font-medium">Signed outbox: </span>
                  <span data-testid="studio-tools-outbox-status">
                    {settings.connectedTools.outbox.configured
                      ? `${settings.connectedTools.outbox.count} destination(s): ${settings.connectedTools.outbox.destinations.map((d) => `${d.id} [${d.events.join(", ")}]`).join("; ")}${settings.connectedTools.outbox.secretSet ? "; signing secret set" : ""}`
                      : "not configured"}
                  </span>
                </div>
                <p className="text-[13px] text-ink-muted" data-testid="studio-tools-note">{settings.connectedTools.note}</p>
              </>
            ) : null}
          </section>
          <SovereigntyPanel />
        </TabsContent>

        <TabsContent value="preview" className="flex flex-col gap-4">
          <section className="flex flex-col gap-3" data-testid="studio-preview-panel">
            <PanelHead
              title="Exact preview"
              hint="Renders the exact PR review body through the shared deterministic publish renderer with the draft policy applied at the selected scope. Read-only; nothing is stored."
            />
            <div className="flex flex-col gap-2">
              <Label htmlFor="studio-preview-repo">Repository</Label>
              <SelectField
                id="studio-preview-repo"
                data-testid="studio-preview-repo-select"
                value={previewRepo}
                onChange={(e) => void loadRevisions(e.target.value)}
              >
                <option value="">Select a repository...</option>
                {repositories.map((r) => (
                  <option key={r.id} value={r.fullName}>{r.fullName}</option>
                ))}
              </SelectField>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="studio-preview-revision">Reviewed change</Label>
              <SelectField
                id="studio-preview-revision"
                data-testid="studio-preview-revision-select"
                value={previewSnapshot}
                onChange={(e) => void loadRuns(e.target.value)}
                disabled={revisions.length === 0}
              >
                <option value="">Select a pull request...</option>
                {revisions.map((rev) => (
                  <option key={rev.snapshotId} value={rev.snapshotId}>
                    #{rev.pullRequestNumber} {rev.prTitle ?? ""}
                  </option>
                ))}
              </SelectField>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="studio-preview-run">Run</Label>
              <SelectField
                id="studio-preview-run"
                data-testid="studio-preview-run-select"
                value={previewRun}
                onChange={(e) => {
                  setPreviewRun(e.target.value);
                  setPreview(null);
                }}
                disabled={runs.length === 0}
              >
                <option value="">No review selected (effective settings only)</option>
                {runs.map((run) => (
                  <option key={run.id} value={run.id}>{run.id} ({run.state})</option>
                ))}
              </SelectField>
            </div>
            <div>
              <Button data-testid="studio-preview-button" disabled={previewBusy} onClick={() => void runPreview()}>
                {previewBusy ? "Rendering..." : "Preview with draft policy"}
              </Button>
            </div>
            <div aria-live="polite" data-testid="studio-preview-result">
              {preview ? (
                preview.previewAvailable ? (
                  <div className="flex flex-col gap-2">
                    <p className="text-sm" data-testid="studio-preview-status">
                      Preview rendered for run <span className="font-mono">{preview.runId}</span> with policy revision <span className="font-mono">{preview.policyRevision}</span>.
                    </p>
                    <pre tabIndex={0} role="region" aria-label="Previewed review body" className="max-h-96 overflow-auto rounded-lg border border-line bg-surface-raised p-3 text-[13px] whitespace-pre-wrap" data-testid="studio-preview-body">{preview.body}</pre>
                  </div>
                ) : (
                  <Alert data-testid="studio-preview-no-run">
                    <span data-testid="studio-preview-reason">
                      {preview.reason === "no_review_selected"
                        ? "No review selected: choose a run to render the exact body. Effective settings for the draft are shown in Review behavior."
                        : `Preview unavailable: ${preview.reason}.`}
                    </span>
                  </Alert>
                )
              ) : null}
            </div>
          </section>
        </TabsContent>
      </Tabs>
    </div>
  );
}
