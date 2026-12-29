import React, { useCallback, useEffect, useState } from "react";
import {
  BookOpen,
  Check,
  Gauge,
  Pause,
  Play,
  Plus,
  ShieldAlert,
  Sparkles,
  Trash2,
  Upload,
  Wrench,
  X,
} from "lucide-react";
import {
  api,
  type CustomRule,
  type ImportedRuleCandidate,
  type LibraryRule,
  type RuleStat,
} from "@/api/client";
import { EmptyState, PanelHead, Segmented, UnderlineTabs } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField, Textarea } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";
import { cn } from "@/lib/utils";

interface ReviewRulesSectionProps {
  workspace: string;
  scopedRepo?: string;
  workMode?: "overview" | "triage";
  onWorkModeChange?: (mode: "overview" | "triage") => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

const CATEGORY_CARDS: Array<{
  key: string;
  label: string;
  hint: string;
  icon: React.ComponentType<{ className?: string }>;
}> = [
  { key: "bugs", label: "Bugs", hint: "Correctness defects, nil/null dereferences, races", icon: ShieldAlert },
  { key: "security", label: "Security", hint: "Injection, auth bypass, secret exposure, SSRF", icon: ShieldAlert },
  { key: "performance", label: "Performance", hint: "N+1 queries, hot-path allocations, blocking IO", icon: Gauge },
  { key: "maintainability", label: "Maintainability", hint: "Dead code, complexity, missing error context", icon: Wrench },
];

export function ReviewRulesSection({
  workspace,
  scopedRepo,
  workMode: workModeProp,
  onWorkModeChange,
  onNotify,
  canOperate,
}: ReviewRulesSectionProps): React.ReactElement {
  const [localWorkMode, setLocalWorkMode] = useState<"overview" | "triage">(workModeProp ?? "overview");
  const workMode = workModeProp ?? localWorkMode;
  const [cadence, setCadence] = useState<"every_push" | "first_push" | "manual">("every_push");
  const [reviewDrafts, setReviewDrafts] = useState(false);
  const [categories, setCategories] = useState<string[]>(["bugs", "security", "performance"]);
  const [useAgentInst, setUseAgentInst] = useState(false);
  const [learnEnabled, setLearnEnabled] = useState(false);
  const [learnWindow, setLearnWindow] = useState("90");
  const [excludedAuthors, setExcludedAuthors] = useState<string[]>([]);
  const [excludeInput, setExcludeInput] = useState("");
  const [learningBusy, setLearningBusy] = useState(false);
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
        const cad = rt.fields.find((f) => f.key === "reviewCadence")?.value;
        if (cad === "every_push" || cad === "first_push" || cad === "manual") setCadence(cad);
        setReviewDrafts(rt.fields.find((f) => f.key === "reviewDrafts")?.value === "true");
        setAutoPause(rt.fields.find((f) => f.key === "autoPauseNoisyRules")?.value === "true");
        const rawCats = rt.fields.find((f) => f.key === "reviewCategories")?.value;
        if (rawCats !== undefined) {
          setCategories(
            rawCats
              .split(",")
              .map((s) => s.trim())
              .filter(Boolean),
          );
        }
        setUseAgentInst(rt.fields.find((f) => f.key === "useAgentInstructions")?.value === "true");
        setLearnEnabled(rt.fields.find((f) => f.key === "learnFromPastReviews")?.value === "true");
        const win = rt.fields.find((f) => f.key === "learnWindowDays")?.value;
        if (win) setLearnWindow(win);
        const ex = rt.fields.find((f) => f.key === "learnExcludedAuthors")?.value ?? "";
        setExcludedAuthors(
          ex
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean),
        );
      }
    } catch {
      // Keep current state cleanly.
    }
  }, [workspace, canOperate, workModeProp]);

  useEffect(() => {
    void load();
  }, [load]);

  async function patchRuntime(values: Record<string, string>, msg: string) {
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings(values);
      onNotify(msg, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save setting", "error");
    }
  }

  async function saveWorkMode(next: "overview" | "triage") {
    setLocalWorkMode(next);
    if (onWorkModeChange) {
      onWorkModeChange(next);
      return;
    }
    void patchRuntime({ workMode: next }, `Work mode set to ${next}.`);
  }

  function toggleCategory(key: string) {
    const next = categories.includes(key) ? categories.filter((c) => c !== key) : [...categories, key];
    if (next.length === 0) {
      onNotify("Keep at least one review category enabled.", "error");
      return;
    }
    setCategories(next);
    void patchRuntime({ reviewCategories: next.join(",") }, `Updated review categories (${next.join(", ")}).`);
  }

  function addExcludedAuthor(raw: string) {
    const clean = raw.trim().replace(/^@/, "");
    if (!clean || excludedAuthors.includes(clean)) {
      setExcludeInput("");
      return;
    }
    const next = [...excludedAuthors, clean];
    setExcludedAuthors(next);
    setExcludeInput("");
    void patchRuntime({ learnExcludedAuthors: next.join(",") }, `Excluded @${clean} from learning.`);
  }

  async function runLearnNow() {
    setLearningBusy(true);
    try {
      const res = await api.learnFromPastReviews(workspace, scopedRepo || undefined);
      const count = res.drafted?.length ?? res.summary?.draftedCount ?? res.candidates?.length ?? 0;
      onNotify(
        count > 0
          ? `Drafted ${count} shadow-only rule candidate${count === 1 ? "" : "s"} from past reviews.`
          : "No new rule candidates found in the selected window.",
        "ok",
      );
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Learning run unavailable until backend endpoint is active.", "error");
    } finally {
      setLearningBusy(false);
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
      <div>
        <h2 className="font-serif text-[30px] font-normal leading-none tracking-[-0.005em] text-ink">Review &amp; rules</h2>
        <p className="mt-0.5 text-[13px] text-ink-muted">
          Set your review lens, teach DiffOtter your team standards, enable learning from past PRs, and manage rules
          {scopedRepo ? ` (scope: ${scopedRepo}).` : "."}
        </p>
      </div>

      {/* Card 1: Lens & Cadence */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Review lens & cadence"
          hint="Watch keeps reading calm and read-only. Act restores triage queues, checkboxes, and accept/dismiss controls."
        />
        <div className="p-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Segmented
              label="Work mode"
              value={workMode}
              onChange={(v) => void saveWorkMode(v as "overview" | "triage")}
              options={[
                { value: "overview", label: "Watch (default)", testId: "workmode-overview" },
                { value: "triage", label: "Act (triage)", testId: "workmode-triage" },
              ]}
            />
            <Segmented
              label="Review cadence"
              value={cadence}
              onChange={(v) => {
                const next = v as "every_push" | "first_push" | "manual";
                setCadence(next);
                void patchRuntime({ reviewCadence: next }, `Review cadence set to ${next.replace("_", " ")}.`);
              }}
              options={[
                { value: "every_push", label: "Every push" },
                { value: "first_push", label: "First push" },
                { value: "manual", label: "Manual" },
              ]}
            />
          </div>
          <div className="mt-3 border-t border-line pt-2">
            <SwitchRow
              label="Review draft pull requests"
              hint="Run reviews while pull requests are still marked draft."
              checked={reviewDrafts}
              onChange={(v) => {
                setReviewDrafts(v);
                void patchRuntime({ reviewDrafts: String(v) }, `Draft PR reviews ${v ? "enabled" : "disabled"}.`);
              }}
              disabled={!canOperate}
            />
          </div>
        </div>
      </section>

      {/* Card 2: Teach DiffOtter how your team builds software */}
      <section className="panel overflow-hidden">
        <PanelHead
          title="Teach DiffOtter how your team builds software"
          hint="By default, DiffOtter checks bugs, security, and performance. Your team rules and coding-agent instructions add your standards to every review."
        />
        <div className="p-4">
          <div className="grid gap-2.5 sm:grid-cols-2">
            {CATEGORY_CARDS.map((cat) => {
              const Icon = cat.icon;
              const active = categories.includes(cat.key);
              return (
                <button
                  key={cat.key}
                  type="button"
                  aria-pressed={active}
                  disabled={!canOperate}
                  onClick={() => toggleCategory(cat.key)}
                  className={cn(
                    "flex cursor-pointer items-start justify-between gap-3 rounded-[10px] border p-3 text-left transition-colors",
                    active
                      ? "border-line-strong bg-surface-inset text-ink"
                      : "border-line bg-surface text-ink-muted hover:bg-surface-hover",
                  )}
                >
                  <div className="flex items-start gap-2.5">
                    <Icon className={cn("mt-0.5 size-4 shrink-0", active ? "text-amber-ink" : "text-ink-subtle")} />
                    <div>
                      <p className="text-[13.5px] font-semibold text-ink">{cat.label}</p>
                      <p className="text-[12px] text-ink-subtle">{cat.hint}</p>
                    </div>
                  </div>
                  <span
                    className={cn(
                      "inline-flex size-5 shrink-0 items-center justify-center rounded-full border",
                      active ? "border-ok bg-ok text-surface" : "border-line-strong bg-surface",
                    )}
                    aria-hidden="true"
                  >
                    {active ? <Check className="size-3" /> : null}
                  </span>
                </button>
              );
            })}
          </div>

          <div className="mt-4 border-t border-line pt-3">
            <SwitchRow
              label="Use your coding-agent instructions in reviews"
              hint="Reads CLAUDE.md, AGENTS.md, .cursor/rules, .cursorrules, and .github/copilot-instructions.md covering changed files and flags changes that break them. Off unless you turn it on."
              checked={useAgentInst}
              onChange={(v) => {
                setUseAgentInst(v);
                void patchRuntime({ useAgentInstructions: String(v) }, `Coding-agent instructions ${v ? "enabled" : "disabled"}.`);
              }}
              disabled={!canOperate}
            />
          </div>
        </div>
      </section>

      {/* Card 3: Learn from past reviews */}
      <section className="panel overflow-hidden" data-testid="settings-learning">
        <PanelHead
          title="Learn from your past reviews"
          hint="On its next weekly run, DiffOtter drafts shadow-only rules from stored team PR reviews over the selected window. You can exclude any reviewer whose comments should not be learned from."
        >
          <span className="rounded-full border border-line bg-surface-inset px-2.5 py-0.5 font-mono text-[11px] text-ink-muted">
            {scopedRepo ? scopedRepo : "Every repository"}
          </span>
        </PanelHead>
        <div className="flex flex-col gap-4 p-4">
          <SwitchRow
            label="Learn coding standards from past PR reviews"
            hint="Drafts rules locally in shadow-only mode for human approval. Zero external model calls required."
            checked={learnEnabled}
            onChange={(v) => {
              setLearnEnabled(v);
              void patchRuntime({ learnFromPastReviews: String(v) }, `Weekly learning ${v ? "enabled" : "disabled"}.`);
            }}
            disabled={!canOperate}
          />

          <div className="grid gap-3 border-t border-line pt-3 sm:grid-cols-[180px_1fr]">
            <div>
              <Label htmlFor="learn-window">Lookback window</Label>
              <div className="mt-1">
                <SelectField
                  id="learn-window"
                  value={learnWindow}
                  onChange={(e) => {
                    const next = e.target.value;
                    setLearnWindow(next);
                    void patchRuntime({ learnWindowDays: next }, `Learning window set to ${next} days.`);
                  }}
                  disabled={!canOperate}
                >
                  <option value="30">Last 30 days</option>
                  <option value="90">Last 3 months (90 days)</option>
                  <option value="180">Last 6 months (180 days)</option>
                </SelectField>
              </div>
            </div>
            <div>
              <Label htmlFor="learn-exclude">Leave out authors</Label>
              <div className="mt-1 flex flex-wrap gap-2">
                <Input
                  id="learn-exclude"
                  value={excludeInput}
                  onChange={(e) => setExcludeInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      addExcludedAuthor(excludeInput);
                    }
                  }}
                  placeholder="username or bot name"
                  className="max-w-xs font-mono text-xs"
                  disabled={!canOperate}
                />
                <Button variant="outline" size="sm" onClick={() => addExcludedAuthor(excludeInput)} disabled={!canOperate || !excludeInput.trim()}>
                  Exclude
                </Button>
              </div>
              {excludedAuthors.length > 0 ? (
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {excludedAuthors.map((a) => (
                    <span
                      key={a}
                      className="inline-flex items-center gap-1 rounded-full border border-line-strong bg-surface-inset px-2 py-0.5 font-mono text-[11.5px] text-ink"
                    >
                      @{a}
                      {canOperate ? (
                        <button
                          type="button"
                          aria-label={`Remove ${a}`}
                          onClick={() => {
                            const next = excludedAuthors.filter((x) => x !== a);
                            setExcludedAuthors(next);
                            void patchRuntime({ learnExcludedAuthors: next.join(",") }, `Removed @${a}.`);
                          }}
                          className="cursor-pointer text-ink-subtle hover:text-ink"
                        >
                          <X className="size-3" />
                        </button>
                      ) : null}
                    </span>
                  ))}
                </div>
              ) : null}
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
            <span className="text-[12px] text-ink-subtle">Change anytime in Settings, globally or per repository.</span>
            <Button variant="outline" size="sm" onClick={() => void runLearnNow()} disabled={!canOperate || learningBusy}>
              <Sparkles className="size-3.5" /> {learningBusy ? "Drafting..." : "Draft rules now"}
            </Button>
          </div>
        </div>
      </section>

      {/* Card 4: Custom rules & library */}
      <section className="panel p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h3 className="font-serif text-[23px] font-normal leading-none text-ink">Custom rules &amp; library</h3>
          <SwitchRow
            label="Auto-pause noisy rules"
            checked={autoPause}
            onChange={(v) => {
              setAutoPause(v);
              void patchRuntime({ autoPauseNoisyRules: String(v) }, `Auto-pause noisy rules ${v ? "enabled" : "disabled"}.`);
            }}
            disabled={!canOperate}
          />
        </div>

        <UnderlineTabs
          label="Rules tab"
          value={subTab}
          onChange={setSubTab}
          options={[
            { value: "active", label: "Active", count: rules.length },
            { value: "library", label: "Apache-2.0 library", count: library.length },
            { value: "import", label: "Import guidelines" },
          ]}
        />

        <div className="mt-4">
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
        </div>
      </section>
    </div>
  );
}
