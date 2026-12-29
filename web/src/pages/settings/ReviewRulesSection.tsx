import React, { useCallback, useEffect, useState } from "react";
import { BookOpen, Pause, Play, Plus, Trash2, Upload } from "lucide-react";
import {
  api,
  type CustomRule,
  type ImportedRuleCandidate,
  type LibraryRule,
  type RuleStat,
} from "@/api/client";
import { EmptyState, PanelHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField, Textarea } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";

interface ReviewRulesSectionProps {
  workspace: string;
  workMode?: "overview" | "triage";
  onWorkModeChange?: (mode: "overview" | "triage") => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

export function ReviewRulesSection({
  workspace,
  workMode: workModeProp,
  onWorkModeChange,
  onNotify,
  canOperate,
}: ReviewRulesSectionProps): React.ReactElement {
  const [localWorkMode, setLocalWorkMode] = useState<"overview" | "triage">(workModeProp ?? "overview");
  const workMode = workModeProp ?? localWorkMode;
  const [autoPause, setAutoPause] = useState(false);
  const [rules, setRules] = useState<CustomRule[]>([]);
  const [library, setLibrary] = useState<LibraryRule[]>([]);
  const [stats, setStats] = useState<RuleStat[]>([]);
  const [candidates, setCandidates] = useState<ImportedRuleCandidate[]>([]);
  const [importText, setImportText] = useState("");
  const [importPath, setImportPath] = useState("AGENTS.md");
  const [title, setTitle] = useState("");
  const [instruction, setInstruction] = useState("");
  const [category, setCategory] = useState("correctness");
  const [severity, setSeverity] = useState<"info" | "warning" | "error">("warning");
  const [subTab, setSubTab] = useState<"active" | "library" | "import">("active");

  const load = useCallback(async () => {
    try {
      const [r, rt] = await Promise.all([
        api.listRules(workspace),
        canOperate ? api.getRuntimeSettings().catch(() => null) : Promise.resolve(null),
      ]);
      setRules(r.rules);
      setLibrary(r.library);
      setStats(r.stats);
      if (rt) {
        const wm = rt.fields.find((f) => f.key === "workMode")?.value;
        if ((wm === "overview" || wm === "triage") && !workModeProp) setLocalWorkMode(wm);
        setAutoPause(rt.fields.find((f) => f.key === "autoPauseNoisyRules")?.value === "true");
      }
    } catch {
      // Keep current state.
    }
  }, [workspace, canOperate, workModeProp]);

  useEffect(() => {
    void load();
  }, [load]);

  async function saveWorkMode(next: "overview" | "triage") {
    setLocalWorkMode(next);
    if (onWorkModeChange) {
      onWorkModeChange(next);
      return;
    }
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ workMode: next });
      onNotify(`Work mode set to ${next}.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save work mode", "error");
    }
  }

  async function toggleAutoPause(next: boolean) {
    setAutoPause(next);
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ autoPauseNoisyRules: String(next) });
      onNotify(`Auto-pause noisy rules ${next ? "enabled" : "disabled"}.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save setting", "error");
    }
  }

  async function createRule() {
    if (!title.trim() || !instruction.trim()) {
      onNotify("Enter a rule title and instruction.", "error");
      return;
    }
    try {
      await api.createRule(
        {
          title: title.trim(),
          instruction: instruction.trim(),
          category,
          severity,
          mode: "active",
          source: "custom",
          enabled: true,
        },
        workspace,
      );
      setTitle("");
      setInstruction("");
      onNotify("Created custom rule.", "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to create rule", "error");
    }
  }

  async function enableFromLibrary(lr: LibraryRule) {
    try {
      await api.createRule(
        {
          ruleKey: lr.key,
          title: lr.title,
          category: lr.category,
          severity: lr.severity,
          pathPattern: lr.pathPattern,
          instruction: lr.instruction,
          mode: "active",
          source: "library",
          enabled: true,
        },
        workspace,
      );
      onNotify(`Enabled ${lr.title}.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to enable rule", "error");
    }
  }

  async function setRuleMode(rule: CustomRule, mode: "active" | "shadow_only" | "paused") {
    try {
      await api.updateRule(rule.id, { mode }, workspace);
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update rule", "error");
    }
  }

  async function deleteRule(rule: CustomRule) {
    try {
      await api.deleteRule(rule.id);
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to delete rule", "error");
    }
  }

  async function parseImport() {
    if (!importText.trim()) return;
    try {
      const res = await api.importGuidelineRules([{ path: importPath, content: importText }]);
      setCandidates(res.candidates);
      onNotify(`Extracted ${res.count} candidate rule${res.count === 1 ? "" : "s"} for review.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to parse guidelines", "error");
    }
  }

  async function approveCandidate(cand: ImportedRuleCandidate) {
    try {
      await api.createRule(
        {
          title: cand.title,
          instruction: cand.instruction,
          category: cand.category,
          severity: cand.severity,
          mode: "shadow_only",
          source: cand.source,
          enabled: true,
        },
        workspace,
      );
      setCandidates((prev) => prev.filter((c) => c !== cand));
      onNotify(`Added "${cand.title}" in shadow-only mode.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to add candidate", "error");
    }
  }

  const enabledKeys = new Set(rules.map((r) => r.ruleKey).filter(Boolean));
  const statsByKey = new Map(stats.map((s) => [s.ruleKey, s]));

  return (
    <div className="flex flex-col gap-5" data-testid="settings-review">
      <section className="panel p-4">
        <PanelHead title="Default review lens" hint="Watch keeps reading calm and read-only. Act brings back triage queues, checkboxes, and accept/dismiss controls." />
        <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
          <Segmented
            label="Work mode"
            value={workMode}
            onChange={(v) => void saveWorkMode(v as "overview" | "triage")}
            options={[
              { value: "overview", label: "Watch (default)", testId: "workmode-overview" },
              { value: "triage", label: "Act (triage)", testId: "workmode-triage" },
            ]}
          />
        </div>
        <div className="mt-3 border-t border-line pt-2">
          <SwitchRow
            label="Auto-pause noisy rules"
            hint="Pause rules automatically once they reach 30 findings with fewer than 10% resulting in a fix."
            checked={autoPause}
            onChange={(v) => void toggleAutoPause(v)}
            disabled={!canOperate}
          />
        </div>
      </section>

      <section className="panel p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-[15px] font-semibold text-ink">Review rules</h2>
          <Segmented
            label="Rules tab"
            value={subTab}
            onChange={(v) => setSubTab(v as "active" | "library" | "import")}
            options={[
              { value: "active", label: `Active (${rules.length})` },
              { value: "library", label: `Library (${library.length})` },
              { value: "import", label: "Import guidelines" },
            ]}
          />
        </div>

        {subTab === "active" ? (
          <div className="flex flex-col gap-4">
            {canOperate ? (
              <div className="grid gap-3 rounded-[10px] border border-line bg-surface-inset/60 p-3 sm:grid-cols-2">
                <div>
                  <Label htmlFor="rule-title">Rule title</Label>
                  <Input id="rule-title" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Require context timeout on HTTP calls" className="mt-1" />
                </div>
                <div className="grid grid-cols-2 gap-2">
                  <div>
                    <Label htmlFor="rule-cat">Category</Label>
                    <Input id="rule-cat" value={category} onChange={(e) => setCategory(e.target.value)} className="mt-1" />
                  </div>
                  <div>
                    <Label htmlFor="rule-sev">Severity</Label>
                    <div className="mt-1">
                      <SelectField id="rule-sev" value={severity} onChange={(e) => setSeverity(e.target.value as "info" | "warning" | "error")}>
                        <option value="info">Info</option>
                        <option value="warning">Warning</option>
                        <option value="error">Error</option>
                      </SelectField>
                    </div>
                  </div>
                </div>
                <div className="sm:col-span-2">
                  <Label htmlFor="rule-inst">Instruction</Label>
                  <Textarea id="rule-inst" value={instruction} onChange={(e) => setInstruction(e.target.value)} placeholder="Explain what the reviewer should flag..." className="mt-1 min-h-16" />
                </div>
                <div className="sm:col-span-2">
                  <Button size="sm" onClick={() => void createRule()}>
                    <Plus className="size-3.5" /> Add rule
                  </Button>
                </div>
              </div>
            ) : null}

            {rules.length === 0 ? (
              <EmptyState title="No custom rules yet">Enable rules from the Apache-2.0 library or add your own.</EmptyState>
            ) : (
              <ul className="divide-y divide-line">
                {rules.map((r) => {
                  const stat = r.ruleKey ? statsByKey.get(r.ruleKey) : undefined;
                  return (
                    <li key={r.id} className="flex flex-wrap items-start justify-between gap-3 py-3">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium text-ink">{r.title}</span>
                          <span className="rounded border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[11px] text-ink-subtle">
                            {r.severity}
                          </span>
                          <span className="rounded border border-line px-1.5 py-0.5 text-[11px] text-ink-subtle">
                            {r.mode}
                          </span>
                          {stat?.suggestedPause ? (
                            <span className="rounded border border-warn-border bg-warn-soft px-1.5 py-0.5 text-[11px] font-medium text-warn">
                              Low fix rate ({stat.fixedCount}/{stat.totalFindings})
                            </span>
                          ) : null}
                        </div>
                        <p className="mt-0.5 text-[13px] text-ink-muted">{r.instruction}</p>
                      </div>
                      {canOperate ? (
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Button variant="ghost" size="sm" onClick={() => void setRuleMode(r, r.mode === "shadow_only" ? "active" : "shadow_only")}>
                            {r.mode === "shadow_only" ? "Activate" : "Shadow"}
                          </Button>
                          <Button variant="outline" size="sm" onClick={() => void setRuleMode(r, r.mode === "paused" ? "active" : "paused")}>
                            {r.mode === "paused" ? <><Play className="size-3.5" /> Resume</> : <><Pause className="size-3.5" /> Pause</>}
                          </Button>
                          <Button variant="ghost" size="icon" className="size-8 text-danger" aria-label={`Delete ${r.title}`} onClick={() => void deleteRule(r)}>
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        ) : null}

        {subTab === "library" ? (
          <ul className="grid gap-2.5 sm:grid-cols-2">
            {library.map((lr) => {
              const enabled = enabledKeys.has(lr.key);
              return (
                <li key={lr.key} className="flex flex-col justify-between gap-2 rounded-[10px] border border-line bg-surface p-3">
                  <div>
                    <div className="flex items-center gap-2">
                      <BookOpen className="size-3.5 text-ink-subtle" />
                      <span className="text-[13.5px] font-semibold text-ink">{lr.title}</span>
                    </div>
                    <p className="mt-1 text-[12.5px] text-ink-muted">{lr.instruction}</p>
                    <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                      {lr.category} | {lr.severity}
                      {lr.pathPattern ? ` | ${lr.pathPattern}` : ""}
                    </p>
                  </div>
                  <div>
                    <Button
                      variant={enabled ? "secondary" : "outline"}
                      size="sm"
                      disabled={enabled || !canOperate}
                      onClick={() => void enableFromLibrary(lr)}
                    >
                      {enabled ? "Enabled" : "Enable rule"}
                    </Button>
                  </div>
                </li>
              );
            })}
          </ul>
        ) : null}

        {subTab === "import" ? (
          <div className="flex flex-col gap-3">
            <Alert variant="neutral">
              Imported markdown is parsed strictly as untrusted data. Candidates never run until you review and add them.
            </Alert>
            <div className="grid gap-3 sm:grid-cols-[200px_1fr]">
              <div>
                <Label htmlFor="import-path">Source file name</Label>
                <Input id="import-path" value={importPath} onChange={(e) => setImportPath(e.target.value)} className="mt-1 font-mono text-xs" />
              </div>
              <div>
                <Label htmlFor="import-text">Paste AGENTS.md, CLAUDE.md, or Cursor rule Markdown</Label>
                <Textarea id="import-text" value={importText} onChange={(e) => setImportText(e.target.value)} placeholder="- Always use parameterized SQL queries for user input." className="mt-1 min-h-24 font-mono text-xs" />
              </div>
            </div>
            <div>
              <Button size="sm" onClick={() => void parseImport()} disabled={!canOperate || !importText.trim()}>
                <Upload className="size-3.5" /> Extract candidates
              </Button>
            </div>
            {candidates.length > 0 ? (
              <ul className="divide-y divide-line rounded-[10px] border border-line bg-surface">
                {candidates.map((c, idx) => (
                  <li key={`${c.file}-${idx}`} className="flex flex-wrap items-center justify-between gap-3 p-3 text-[13px]">
                    <div className="min-w-0 flex-1">
                      <p className="font-medium text-ink">{c.title}</p>
                      <p className="text-ink-muted">{c.instruction}</p>
                      <p className="font-mono text-[11px] text-ink-subtle">
                        {c.source} | {c.category}
                      </p>
                    </div>
                    <Button variant="outline" size="sm" onClick={() => void approveCandidate(c)}>
                      Add in shadow mode
                    </Button>
                  </li>
                ))}
              </ul>
            ) : null}
          </div>
        ) : null}
      </section>
    </div>
  );
}
