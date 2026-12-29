import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Pencil, RotateCcw, Save } from "lucide-react";
import { api, type BudgetConfig, type Repository, type UsageSummary } from "@/api/client";
import { PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";
import { formatProviderPercent, formatProviderUsd } from "@/lib/providerDisplay";
import { cn } from "@/lib/utils";

interface BudgetSectionProps {
  workspace: string;
  repositories: Repository[];
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
  onChanged?: () => void;
}

const ACTION_LABELS: Record<string, string> = {
  free_or_local: "Use free or local providers",
  deterministic_only: "Deterministic checks only",
  alert_only: "Alert only (keep going)",
};

function scopeLabel(scope: string, repositories: Repository[]): string {
  if (!scope) return "Entire workspace";
  return repositories.find((r) => r.id === scope)?.fullName ?? scope;
}

export function BudgetSection({
  workspace,
  repositories,
  onNotify,
  canOperate,
  onChanged,
}: BudgetSectionProps): React.ReactElement {
  const [budgets, setBudgets] = useState<BudgetConfig[]>([]);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [repoScope, setRepoScope] = useState("");
  const [monthly, setMonthly] = useState("");
  const [perPr, setPerPr] = useState("");
  const [warnPercent, setWarnPercent] = useState("80");
  const [action, setAction] = useState<"free_or_local" | "deterministic_only" | "alert_only">("free_or_local");
  const [enabled, setEnabled] = useState(true);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const now = new Date();
      const monthStart = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1)).toISOString().slice(0, 10);
      const today = now.toISOString().slice(0, 10);
      const [budgetRes, usageRes] = await Promise.all([
        api.listBudgets(workspace),
        api.getUsageSummary({ workspace, from: monthStart, to: today }).catch(() => null),
      ]);
      setBudgets(budgetRes.budgets);
      setUsage(usageRes);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to load budgets", "error");
    } finally {
      setLoading(false);
    }
  }, [workspace, onNotify]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    const match = budgets.find((b) => (b.repositoryId || "") === repoScope);
    if (match) {
      setMonthly(match.monthlyLimitUsd != null ? String(match.monthlyLimitUsd) : "");
      setPerPr(match.perPrLimitUsd != null ? String(match.perPrLimitUsd) : "");
      setWarnPercent(String(match.warnPercent || 80));
      setAction(match.exceededAction || "free_or_local");
      setEnabled(match.enabled);
    } else {
      setMonthly("");
      setPerPr("");
      setWarnPercent("80");
      setAction("free_or_local");
      setEnabled(true);
    }
    setFormError("");
  }, [budgets, repoScope]);

  const workspaceBudget = useMemo(
    () => budgets.find((b) => b.enabled && !b.repositoryId && b.monthlyLimitUsd != null),
    [budgets],
  );
  const effectiveLimit = usage?.budgetLimitUsd ?? workspaceBudget?.monthlyLimitUsd ?? null;
  const monthSpend = usage?.totalCostUsd ?? 0;
  const budgetPct = Math.min(100, Math.round(usage?.budgetPercentUsed ?? (effectiveLimit && effectiveLimit > 0 ? (monthSpend / effectiveLimit) * 100 : 0)));
  const remaining = usage?.budgetRemainingUsd ?? (effectiveLimit != null ? Math.max(0, effectiveLimit - monthSpend) : null);
  const editingBudget = budgets.find((b) => (b.repositoryId || "") === repoScope);

  function resetForm() {
    setFormError("");
    if (editingBudget) {
      setMonthly(editingBudget.monthlyLimitUsd != null ? String(editingBudget.monthlyLimitUsd) : "");
      setPerPr(editingBudget.perPrLimitUsd != null ? String(editingBudget.perPrLimitUsd) : "");
      setWarnPercent(String(editingBudget.warnPercent || 80));
      setAction(editingBudget.exceededAction || "free_or_local");
      setEnabled(editingBudget.enabled);
    } else {
      setMonthly("");
      setPerPr("");
      setWarnPercent("80");
      setAction("free_or_local");
      setEnabled(true);
    }
  }

  function parseOptionalUsd(raw: string, label: string): number | null | undefined {
    const trimmed = raw.trim();
    if (!trimmed) return null;
    const value = Number(trimmed);
    if (!Number.isFinite(value) || value < 0) {
      setFormError(`${label} must be zero or a positive number.`);
      return undefined;
    }
    return value;
  }

  async function save() {
    setFormError("");
    const monthlyVal = parseOptionalUsd(monthly, "Monthly limit");
    if (monthlyVal === undefined) return;
    const perPrVal = parseOptionalUsd(perPr, "Per-PR ceiling");
    if (perPrVal === undefined) return;
    const warnVal = Number(warnPercent);
    if (!Number.isFinite(warnVal) || warnVal < 1 || warnVal > 100) {
      setFormError("Warning threshold must be between 1 and 100.");
      return;
    }
    setSaving(true);
    try {
      await api.saveBudget(
        {
          id: editingBudget?.id,
          repositoryId: repoScope || undefined,
          monthlyLimitUsd: monthlyVal,
          perPrLimitUsd: perPrVal,
          warnPercent: Math.round(warnVal),
          exceededAction: action,
          enabled,
        },
        workspace,
      );
      onNotify("Saved budget rule.", "ok");
      await load();
      onChanged?.();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save budget", "error");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="flex flex-col gap-4" data-testid="settings-budget">
      <section className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-4" aria-label="Spend summary">
        <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5">
          <p className="eyebrow">Spend this month</p>
          <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink" data-testid="budget-month-spend">
            {formatProviderUsd(monthSpend)}
          </p>
          <p className="text-[11.5px] text-ink-subtle">
            {usage ? `${usage.totalCalls} calls, ${usage.failedCalls} failed` : "No usage recorded yet"}
          </p>
        </div>
        <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5">
          <p className="eyebrow">Monthly cap</p>
          <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
            {effectiveLimit != null ? formatProviderUsd(effectiveLimit) : "No cap"}
          </p>
          <p className="text-[11.5px] text-ink-subtle">
            {workspaceBudget ? `Workspace rule, warn at ${workspaceBudget.warnPercent}%` : "Set a workspace or repository rule below"}
          </p>
        </div>
        <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5">
          <p className="eyebrow">Remaining</p>
          <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
            {remaining != null ? formatProviderUsd(remaining) : "Unlimited"}
          </p>
          <p className="text-[11.5px] text-ink-subtle">
            {usage?.projectedMonthUsd != null ? `${formatProviderUsd(usage.projectedMonthUsd)} projected at this pace` : formatProviderPercent(usage?.cacheHitRate ?? 0) + " cache hit rate"}
          </p>
        </div>
        <div className={cn("plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5", budgetPct >= 100 && "plate-danger", budgetPct >= 80 && budgetPct < 100 && "plate-attn")}>
          <p className="eyebrow">Budget used</p>
          <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
            {effectiveLimit != null ? `${budgetPct}%` : "—"}
          </p>
          <div className="flex flex-col gap-1">
            <span className="h-1.5 w-full overflow-hidden rounded-full bg-surface-inset">
              <span
                className={cn("block h-full rounded-full", budgetPct >= 100 ? "bg-danger" : budgetPct >= 80 ? "bg-amber-brand" : "bg-[var(--seg-done)]")}
                style={{ width: `${effectiveLimit != null ? budgetPct : 0}%` }}
              />
            </span>
            <span className="text-[11.5px] text-ink-subtle">
              {usage && usage.totalCalls > 0 ? `${formatProviderPercent(usage.cacheHitRate)} cached` : "No usage yet"}
            </span>
          </div>
        </div>
      </section>

      <section className="panel overflow-hidden">
        <PanelHead
          title="Spend guardrails"
          hint="Workers atomically reserve estimated cost before every AI call so parallel reviews cannot overspend."
        >
          <span className="stamp stamp-neutral">{repoScope ? "Repository override" : "Workspace default"}</span>
        </PanelHead>
        <div className="grid gap-3 p-4 sm:grid-cols-2 sm:p-5">
          <div>
            <Label htmlFor="bud-scope">Scope</Label>
            <div className="mt-1">
              <SelectField id="bud-scope" value={repoScope} onChange={(e) => setRepoScope(e.target.value)} disabled={!canOperate}>
                <option value="">Entire workspace</option>
                {repositories.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.fullName}
                  </option>
                ))}
              </SelectField>
            </div>
          </div>
          <div>
            <Label htmlFor="bud-action">When budget reaches 100%</Label>
            <div className="mt-1">
              <SelectField
                id="bud-action"
                value={action}
                onChange={(e) => setAction(e.target.value as "free_or_local" | "deterministic_only" | "alert_only")}
                disabled={!canOperate}
              >
                <option value="free_or_local">Use free or local providers only</option>
                <option value="deterministic_only">Deterministic checks only (no AI)</option>
                <option value="alert_only">Keep going (alert only)</option>
              </SelectField>
            </div>
          </div>
          <div>
            <Label htmlFor="bud-monthly">Monthly limit (USD)</Label>
            <Input
              id="bud-monthly"
              value={monthly}
              onChange={(e) => setMonthly(e.target.value)}
              placeholder="25.00"
              inputMode="decimal"
              className="mt-1 font-mono text-xs"
              disabled={!canOperate}
            />
          </div>
          <div>
            <Label htmlFor="bud-pr">Per-PR ceiling (USD, optional)</Label>
            <Input
              id="bud-pr"
              value={perPr}
              onChange={(e) => setPerPr(e.target.value)}
              placeholder="1.00"
              inputMode="decimal"
              className="mt-1 font-mono text-xs"
              disabled={!canOperate}
            />
          </div>
          <div>
            <Label htmlFor="bud-warn">Warning threshold (%)</Label>
            <Input
              id="bud-warn"
              value={warnPercent}
              onChange={(e) => setWarnPercent(e.target.value)}
              placeholder="80"
              inputMode="numeric"
              className="mt-1 font-mono text-xs"
              disabled={!canOperate}
            />
          </div>
          <div className="flex items-end pb-1">
            <SwitchRow label="Budget enforcement enabled" checked={enabled} onChange={setEnabled} disabled={!canOperate} />
          </div>
          {formError ? (
            <div className="sm:col-span-2">
              <Alert variant="danger">{formError}</Alert>
            </div>
          ) : null}
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3 sm:col-span-2">
            <p className="max-w-[58ch] text-[12px] leading-relaxed text-ink-subtle">
              Exceeded actions never publish or merge automatically. Per-PR ceilings apply before each run starts.
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="ghost" size="sm" onClick={resetForm} disabled={saving}>
                <RotateCcw className="size-3.5" /> Reset
              </Button>
              <Button size="sm" onClick={() => void save()} disabled={saving || !canOperate} data-testid="budget-save-btn">
                <Save className="size-3.5" /> {saving ? "Saving…" : "Save budget"}
              </Button>
            </div>
          </div>
        </div>
      </section>

      {budgets.length > 0 ? (
        <section className="panel overflow-hidden">
          <PanelHead
            title={`Configured budget rules (${budgets.length})`}
            hint="Workspace rules apply everywhere unless a repository override exists."
          />
          <ul className="divide-y divide-line">
            {[...budgets]
              .sort((a, b) => (a.repositoryId || "").localeCompare(b.repositoryId || ""))
              .map((b) => {
                const active = (b.repositoryId || "") === repoScope;
                return (
                  <li
                    key={b.id}
                    className={cn("flex flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-5", active && "bg-surface-hover")}
                    data-testid={`budget-row-${b.repositoryId || "workspace"}`}
                  >
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-[13.5px] font-semibold text-ink">{scopeLabel(b.repositoryId || "", repositories)}</span>
                        <span className={cn("stamp", b.enabled ? "stamp-ok" : "stamp-muted")}>{b.enabled ? "Enforced" : "Disabled"}</span>
                        {active ? <span className="stamp stamp-neutral">Editing</span> : null}
                      </div>
                      <p className="mt-0.5 text-[12px] text-ink-subtle">
                        {b.monthlyLimitUsd != null ? `${formatProviderUsd(b.monthlyLimitUsd)}/mo` : "No monthly cap"}
                        {b.perPrLimitUsd != null ? `, ${formatProviderUsd(b.perPrLimitUsd)}/PR` : ""}
                        {`, warn ${b.warnPercent}%, ${ACTION_LABELS[b.exceededAction] ?? b.exceededAction}`}
                      </p>
                    </div>
                    {canOperate ? (
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => setRepoScope(b.repositoryId || "")}
                        aria-label={`Edit budget for ${scopeLabel(b.repositoryId || "", repositories)}`}
                      >
                        <Pencil className="size-3.5" /> Edit
                      </Button>
                    ) : null}
                  </li>
                );
              })}
          </ul>
        </section>
      ) : (
        <section className="panel px-4 py-4 text-[13px] text-ink-muted">
          {loading ? "Loading budget rules…" : "No budget rules yet. Set a workspace ceiling above to start tracking spend against a limit."}
        </section>
      )}
    </div>
  );
}
