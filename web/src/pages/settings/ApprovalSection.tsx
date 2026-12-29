import React, { useCallback, useEffect, useState } from "react";
import { ShieldCheck, Tag, X } from "lucide-react";
import { api } from "@/api/client";
import { PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";

interface ApprovalSectionProps {
  publishGloballyEnabled: boolean;
  scopedRepo?: string;
  canOperate: boolean;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}

const PROTECTED_PRESETS = [
  "auth/**",
  "migrations/**",
  ".github/workflows/**",
  "**/security/**",
  "go.mod",
  "package-lock.json",
];

export function ApprovalSection({
  publishGloballyEnabled,
  scopedRepo,
  canOperate,
  onNotify,
}: ApprovalSectionProps): React.ReactElement {
  const [autoApprove, setAutoApprove] = useState(false);
  const [policy, setPolicy] = useState<"all_clean" | "low_risk_clean">("all_clean");
  const [files, setFiles] = useState<string[]>([]);
  const [fileInput, setFileInput] = useState("");
  const [labelEnabled, setLabelEnabled] = useState(false);
  const [labelName, setLabelName] = useState("ready-for-human-review");
  const [autoDebt, setAutoDebt] = useState(false);

  const load = useCallback(async () => {
    if (!canOperate) return;
    try {
      const rt = await api.getRuntimeSettings();
      setAutoApprove(rt.fields.find((f) => f.key === "autoApproveEnabled")?.value === "true");
      const p = rt.fields.find((f) => f.key === "autoApprovePolicy")?.value;
      if (p === "all_clean" || p === "low_risk_clean") setPolicy(p);
      const rawFiles = rt.fields.find((f) => f.key === "humanApprovalFiles")?.value ?? "";
      setFiles(
        rawFiles
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      );
      setLabelEnabled(rt.fields.find((f) => f.key === "readyForHumanLabelEnabled")?.value === "true");
      setLabelName(rt.fields.find((f) => f.key === "readyForHumanLabel")?.value || "ready-for-human-review");
      setAutoDebt(rt.fields.find((f) => f.key === "autoCreateDebtIssues")?.value === "true");
    } catch {
      // Keep safe defaults until backend settings are present.
    }
  }, [canOperate]);

  useEffect(() => {
    void load();
  }, [load]);

  async function savePatch(values: Record<string, string>, msg: string) {
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings(values);
      onNotify(msg, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save approval setting", "error");
    }
  }

  function addFilePattern(raw: string) {
    const clean = raw.trim();
    if (!clean || files.includes(clean)) {
      setFileInput("");
      return;
    }
    const next = [...files, clean];
    setFiles(next);
    setFileInput("");
    void savePatch({ humanApprovalFiles: next.join(",") }, `Added protected pattern ${clean}.`);
  }

  function removeFilePattern(pat: string) {
    const next = files.filter((f) => f !== pat);
    setFiles(next);
    void savePatch({ humanApprovalFiles: next.join(",") }, `Removed ${pat}.`);
  }

  return (
    <div className="flex flex-col gap-4" data-testid="settings-approval">
      <div>
        <h2 className="font-serif text-[30px] font-normal leading-none tracking-[-0.005em] text-ink">Approval &amp; policies</h2>
        <p className="mt-0.5 text-[13px] text-ink-muted">
          Explicit guardrails for optional PR approvals, protected files, human-review labels, and debt tracking
          {scopedRepo ? ` (scope: ${scopedRepo}).` : "."}
        </p>
      </div>

      {!publishGloballyEnabled ? (
        <Alert variant="neutral">
          Global publishing is currently off (shadow mode). Policies below are saved and enforced as soon as publishing is enabled.
        </Alert>
      ) : null}

      {/* Automatic PR approval */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Automatic PR approval"
          hint={autoApprove ? "Clean pull requests matching your policy may be approved automatically." : "No PRs will be approved automatically."}
        />
        <div className="px-4 py-2">
          <SwitchRow
            label="Allow automatic PR approval"
            hint="Requires both global publishing and this setting enabled. Never overrides human approval files."
            checked={autoApprove}
            onChange={(v) => {
              setAutoApprove(v);
              void savePatch({ autoApproveEnabled: String(v) }, `Automatic PR approval ${v ? "enabled" : "disabled"}.`);
            }}
            disabled={!canOperate}
          />
        </div>
      </section>

      {/* Approval policies */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Approval policies"
          hint="Policies are saved. Turn on automatic approval to use them."
        />
        <div className="max-w-sm p-4">
          <Label htmlFor="approval-policy">Existing approval policy</Label>
          <div className="mt-1">
            <SelectField
              id="approval-policy"
              value={policy}
              onChange={(e) => {
                const next = e.target.value as "all_clean" | "low_risk_clean";
                setPolicy(next);
                void savePatch({ autoApprovePolicy: next }, `Approval policy set to ${next}.`);
              }}
              disabled={!canOperate}
            >
              <option value="all_clean">All clean PRs</option>
              <option value="low_risk_clean">Low-risk clean PRs only (Level 1-2)</option>
            </SelectField>
          </div>
        </div>
      </section>

      {/* Human approval protected files */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Human approval"
          hint="PRs changing these files are never approved automatically."
        />
        <div className="flex flex-col gap-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              aria-label="Protected file glob pattern"
              value={fileInput}
              onChange={(e) => setFileInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  addFilePattern(fileInput);
                }
              }}
              placeholder="auth/** or migrations/**"
              className="max-w-xs font-mono text-xs"
              disabled={!canOperate}
            />
            <Button variant="outline" size="sm" onClick={() => addFilePattern(fileInput)} disabled={!canOperate || !fileInput.trim()}>
              Add path
            </Button>
          </div>

          <div className="flex flex-wrap gap-1.5">
            {PROTECTED_PRESETS.filter((p) => !files.includes(p)).map((p) => (
              <button
                key={p}
                type="button"
                disabled={!canOperate}
                onClick={() => addFilePattern(p)}
                className="cursor-pointer rounded-full border border-line bg-surface-inset px-2.5 py-0.5 font-mono text-[11.5px] text-ink-muted hover:border-line-strong hover:text-ink disabled:opacity-50"
              >
                + {p}
              </button>
            ))}
          </div>

          <div className="bento-well px-3.5 py-3 text-[13px]">
            <p className="mb-2 text-[12px] font-medium text-ink-subtle">Files</p>
            {files.length === 0 ? (
              <p className="text-ink-subtle">No files selected</p>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {files.map((pat) => (
                  <span
                    key={pat}
                    className="inline-flex items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2 py-0.5 font-mono text-[12px] text-ink"
                  >
                    <ShieldCheck className="size-3 text-ok" />
                    {pat}
                    {canOperate ? (
                      <button
                        type="button"
                        aria-label={`Remove ${pat}`}
                        onClick={() => removeFilePattern(pat)}
                        className="cursor-pointer text-ink-subtle hover:text-ink"
                      >
                        <X className="size-3" />
                      </button>
                    ) : null}
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>
      </section>

      {/* Ready for human review label */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Ready for human review"
          hint="When DiffOtter finishes a clean review that needs human approval, it can add a label to the GitHub pull request."
        />
        <div className="flex flex-col gap-3 p-4">
          <SwitchRow
            label="Add a GitHub label"
            checked={labelEnabled}
            onChange={(v) => {
              setLabelEnabled(v);
              void savePatch({ readyForHumanLabelEnabled: String(v) }, `Ready-for-human label ${v ? "enabled" : "disabled"}.`);
            }}
            disabled={!canOperate}
          />
          <div className="flex flex-wrap items-end gap-2">
            <div className="w-72 max-sm:w-full">
              <Label htmlFor="human-review-label">Label name</Label>
              <Input
                id="human-review-label"
                value={labelName}
                onChange={(e) => setLabelName(e.target.value)}
                placeholder="ready-for-human-review"
                className="mt-1 font-mono text-xs"
                disabled={!canOperate}
              />
            </div>
            <Button
              variant="outline"
              size="sm"
              className="h-9"
              disabled={!canOperate || !labelName.trim()}
              onClick={() => void savePatch({ readyForHumanLabel: labelName.trim() }, `Saved label "${labelName.trim()}".`)}
            >
              <Tag className="size-3.5" /> Save label
            </Button>
          </div>
        </div>
      </section>

      {/* Tech debt auto-issues */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Track technical debt"
          hint="Unimplemented suggestions from merged pull requests stay visible in Dashboard -> Tech debt."
        />
        <div className="px-4 py-2">
          <SwitchRow
            label="Auto-create issues for unimplemented suggestions"
            hint="Opt-in. Opens tracker issues only when publishing is enabled and a repository opts in."
            checked={autoDebt}
            onChange={(v) => {
              setAutoDebt(v);
              void savePatch({ autoCreateDebtIssues: String(v) }, `Auto-create debt issues ${v ? "enabled" : "disabled"}.`);
            }}
            disabled={!canOperate}
          />
        </div>
      </section>
    </div>
  );
}
