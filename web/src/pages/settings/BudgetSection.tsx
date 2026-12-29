import React, { useCallback, useEffect, useState } from "react";
import { Save } from "lucide-react";
import { api, type BudgetConfig, type Repository } from "@/api/client";
import { PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Input, Label, SelectField } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";

interface BudgetSectionProps {
  workspace: string;
  repositories: Repository[];
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

export function BudgetSection({
  workspace,
  repositories,
  onNotify,
  canOperate,
}: BudgetSectionProps): React.ReactElement {
  const [budgets, setBudgets] = useState<BudgetConfig[]>([]);
  const [repoScope, setRepoScope] = useState("");
  const [monthly, setMonthly] = useState("");
  const [perPr, setPerPr] = useState("");
  const [warnPercent, setWarnPercent] = useState("80");
  const [action, setAction] = useState<"free_or_local" | "deterministic_only" | "alert_only">("free_or_local");
  const [enabled, setEnabled] = useState(true);
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.listBudgets(workspace);
      setBudgets(res.budgets);
      const match = res.budgets.find((b) => (b.repositoryId || "") === repoScope);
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
    } catch {
      // ignore
    }
  }, [workspace, repoScope]);

  useEffect(() => {
    void load();
  }, [load]);

  async function save() {
    setSaving(true);
    try {
      await api.saveBudget(
        {
          repositoryId: repoScope || undefined,
          monthlyLimitUsd: monthly.trim() ? Number(monthly) : null,
          perPrLimitUsd: perPr.trim() ? Number(perPr) : null,
          warnPercent: Number(warnPercent) || 80,
          exceededAction: action,
          enabled,
        },
        workspace,
      );
      onNotify("Saved budget rule.", "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save budget", "error");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="settings-budget">
      <section className="panel p-4">
        <PanelHead
          title="Spend budget"
          hint="Workers atomically reserve estimated cost before every AI call so parallel reviews cannot overspend."
        />
        <div className="mt-3 grid gap-3 sm:grid-cols-2">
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
              className="mt-1 font-mono text-xs"
              disabled={!canOperate}
            />
          </div>
          <div className="pt-4">
            <SwitchRow label="Budget enforcement enabled" checked={enabled} onChange={setEnabled} disabled={!canOperate} />
          </div>
        </div>
        <div className="mt-4">
          <Button size="sm" onClick={() => void save()} disabled={saving || !canOperate}>
            <Save className="size-3.5" /> Save budget
          </Button>
        </div>
      </section>

      {budgets.length > 0 ? (
        <section className="panel p-4">
          <PanelHead title="Configured budgets" />
          <ul className="mt-2 divide-y divide-line text-[13px]">
            {budgets.map((b) => (
              <li key={b.id} className="flex flex-wrap items-center justify-between gap-2 py-2.5">
                <span className="font-medium text-ink">{b.repositoryId || "Entire workspace"}</span>
                <span className="font-mono text-xs text-ink-muted">
                  {b.monthlyLimitUsd != null ? `$${b.monthlyLimitUsd.toFixed(2)}/mo` : "no cap"} | warn {b.warnPercent}% | {b.exceededAction} | {b.enabled ? "on" : "off"}
                </span>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  );
}
