import React, { useCallback, useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Pause, Play } from "lucide-react";
import {
  api,
  type CompletionHealth,
  type CustomRule,
  type RuleStat,
} from "@/api/client";
import { EmptyState, PageHead, PanelHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Skeleton } from "@/components/ui/primitives";
import { DigestPage } from "@/pages/DigestPage";
import { SecurityPosturePage } from "@/pages/SecurityPosturePage";

interface QualityPageProps {
  workspace: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenOverview: () => void;
  canOperate?: boolean;
}

type QualityTab = "trends" | "posture" | "completion" | "rules";

export function QualityPage({
  workspace,
  onNotify,
  onOpenOverview,
  canOperate = true,
}: QualityPageProps): React.ReactElement {
  const [tab, setTab] = useState<QualityTab>("trends");
  const [health, setHealth] = useState<CompletionHealth | null>(null);
  const [stats, setStats] = useState<RuleStat[]>([]);
  const [customRules, setCustomRules] = useState<CustomRule[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const loadExtra = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [h, r] = await Promise.all([
        api.getCompletionHealth({ workspace }),
        api.listRules(workspace),
      ]);
      setHealth(h);
      setStats(r.stats);
      setCustomRules(r.rules);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load quality metrics");
    } finally {
      setLoading(false);
    }
  }, [workspace]);

  useEffect(() => {
    if (tab === "completion" || tab === "rules") {
      void loadExtra();
    }
  }, [tab, loadExtra]);

  async function toggleRuleMode(stat: RuleStat, mode: "active" | "shadow_only" | "paused") {
    const match = customRules.find((r) => r.ruleKey === stat.ruleKey);
    if (!match) {
      onNotify(`No editable custom rule found for ${stat.ruleKey}.`, "error");
      return;
    }
    try {
      await api.updateRule(
        match.id,
        { mode, pausedReason: mode === "paused" ? "Paused from Quality -> Rule health" : "" },
        workspace,
      );
      onNotify(`Set ${stat.ruleKey} to ${mode}.`, "ok");
      await loadExtra();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update rule", "error");
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="quality-page">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <PageHead title="Quality">
          Trends, security posture, review completion reliability, and rule noise.
        </PageHead>
        <Segmented
          label="Quality view"
          value={tab}
          onChange={(v) => setTab(v as QualityTab)}
          options={[
            { value: "trends", label: "Trends", testId: "quality-tab-trends" },
            { value: "posture", label: "Security posture", testId: "quality-tab-posture" },
            { value: "completion", label: "Completion", testId: "quality-tab-completion" },
            { value: "rules", label: "Rule health", testId: "quality-tab-rules" },
          ]}
        />
      </div>

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {tab === "trends" ? (
        <DigestPage workspace={workspace} onNotify={onNotify} onOpenInbox={onOpenOverview} />
      ) : null}

      {tab === "posture" ? <SecurityPosturePage workspace={workspace} /> : null}

      {tab === "completion" ? (
        loading && !health ? (
          <Skeleton className="h-56 w-full" />
        ) : health ? (
          <section className="flex flex-col gap-4">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="panel p-4">
                <p className="text-[12px] text-ink-subtle">Completion rate</p>
                <p className="mt-1 flex items-center gap-2 font-mono text-2xl font-semibold tabular-nums text-ink">
                  {health.healthyTargetOk ? (
                    <CheckCircle2 className="size-5 text-ok" />
                  ) : (
                    <AlertTriangle className="size-5 text-warn" />
                  )}
                  {health.completionRate.toFixed(1)}%
                </p>
                <p className="text-[12px] text-ink-subtle">Target: 95% of eligible runs</p>
              </div>
              <div className="panel p-4">
                <p className="text-[12px] text-ink-subtle">Completed</p>
                <p className="mt-1 font-mono text-2xl font-semibold tabular-nums text-ink">{health.completed}</p>
                <p className="text-[12px] text-ink-subtle">
                  {health.completedClean} clean / {health.needsAttention} attention
                </p>
              </div>
              <div className="panel p-4">
                <p className="text-[12px] text-ink-subtle">Incomplete / partial</p>
                <p className="mt-1 font-mono text-2xl font-semibold tabular-nums text-ink">{health.incomplete}</p>
                <p className="text-[12px] text-ink-subtle">{health.partial} completed with skipped files</p>
              </div>
              <div className="panel p-4">
                <p className="text-[12px] text-ink-subtle">Failed</p>
                <p className="mt-1 font-mono text-2xl font-semibold tabular-nums text-ink">{health.failed}</p>
                <p className="text-[12px] text-ink-subtle">{health.pending} pending</p>
              </div>
            </div>

            <div className="panel p-4">
              <PanelHead title="Top failure and incomplete causes" hint="Grouped with concrete remediation steps." />
              {health.topCauses.length === 0 ? (
                <EmptyState title="No failed or incomplete runs">Every eligible run completed cleanly.</EmptyState>
              ) : (
                <ul className="mt-2 divide-y divide-line text-[13px]">
                  {health.topCauses.map((c) => (
                    <li key={c.cause} className="flex flex-wrap items-center justify-between gap-3 py-3">
                      <div>
                        <p className="font-medium text-ink">{c.cause}</p>
                        <p className="text-ink-subtle">{c.action}</p>
                      </div>
                      <span className="rounded-full bg-surface-inset px-2.5 py-0.5 font-mono text-xs tabular-nums text-ink">
                        {c.count}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </section>
        ) : null
      ) : null}

      {tab === "rules" ? (
        <section className="panel p-4">
          <PanelHead
            title="Rule signal and noise"
            hint="Rules with at least 30 findings and under 10% fixed are flagged for pausing."
          />
          {loading && stats.length === 0 ? (
            <Skeleton className="mt-3 h-40 w-full" />
          ) : stats.length === 0 ? (
            <EmptyState title="No rule outcomes recorded yet">
              As pull requests receive follow-up pushes, fixed and dismissed rates populate here.
            </EmptyState>
          ) : (
            <div className="mt-3 overflow-x-auto" tabIndex={0} role="region" aria-label="Rule signal and noise table">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-b border-line text-[12px] font-medium text-ink-subtle">
                    <th className="py-2 pr-3">Rule</th>
                    <th className="px-2 py-2 text-right">Findings</th>
                    <th className="px-2 py-2 text-right">Fixed</th>
                    <th className="px-2 py-2 text-right">Fix rate</th>
                    <th className="px-2 py-2 text-right">Dismissed</th>
                    <th className="py-2 pl-2 text-right">Action</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {stats.map((st) => {
                    const rate = st.totalFindings > 0 ? (st.fixedCount * 100) / st.totalFindings : 0;
                    const linked = customRules.find((r) => r.ruleKey === st.ruleKey);
                    return (
                      <tr key={st.ruleKey}>
                        <td className="py-2.5 pr-3 font-mono text-xs text-ink">
                          {st.ruleKey}
                          {st.suggestedPause ? (
                            <span className="ml-2 rounded border border-warn-border bg-warn-soft px-1.5 py-0.5 font-sans text-[11px] font-medium text-warn">
                              Suggested pause
                            </span>
                          ) : null}
                        </td>
                        <td className="px-2 py-2.5 text-right tabular-nums">{st.totalFindings}</td>
                        <td className="px-2 py-2.5 text-right tabular-nums text-ok">{st.fixedCount}</td>
                        <td className="px-2 py-2.5 text-right tabular-nums">{rate.toFixed(1)}%</td>
                        <td className="px-2 py-2.5 text-right tabular-nums text-ink-subtle">{st.dismissedCount}</td>
                        <td className="py-2.5 pl-2 text-right">
                          {canOperate && linked ? (
                            linked.mode === "paused" ? (
                              <Button variant="outline" size="sm" onClick={() => void toggleRuleMode(st, "active")}>
                                <Play className="size-3.5" /> Resume
                              </Button>
                            ) : (
                              <div className="inline-flex gap-1.5">
                                <Button variant="ghost" size="sm" onClick={() => void toggleRuleMode(st, "shadow_only")}>
                                  Shadow
                                </Button>
                                <Button variant="outline" size="sm" onClick={() => void toggleRuleMode(st, "paused")}>
                                  <Pause className="size-3.5" /> Pause
                                </Button>
                              </div>
                            )
                          ) : (
                            <span className="text-[12px] text-ink-subtle">-</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : null}
    </div>
  );
}
