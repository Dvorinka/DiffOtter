import React, { Suspense, lazy, useCallback, useEffect, useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronRight, Pause, Play, RefreshCw } from "lucide-react";
import {
  api,
  type CompletionHealth,
  type CustomRule,
  type RuleStat,
  type UsageSummary,
  type WorkspaceDigest,
} from "@/api/client";
import { Bars, EmptyState, PageHead, PanelHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

const UsagePage = lazy(() => import("@/pages/UsagePage").then((m) => ({ default: m.UsagePage })));
const SecurityPosturePage = lazy(() =>
  import("@/pages/SecurityPosturePage").then((m) => ({ default: m.SecurityPosturePage })),
);
const DigestPage = lazy(() => import("@/pages/DigestPage").then((m) => ({ default: m.DigestPage })));

export type StatsTabKey = "summary" | "spend" | "security" | "rules";

interface StatsPageProps {
  workspace: string;
  projectFilter?: string;
  tab: StatsTabKey;
  onTabChange: (tab: StatsTabKey) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenOverview: () => void;
  onOpenSettings: (section?: string) => void;
  canOperate?: boolean;
}

type ChartMetric = "tokens" | "usd" | "runs";

function fmtUSD(v: number): string {
  if (v === 0) return "$0.00";
  if (v < 0.01) return `$${v.toFixed(4)}`;
  return `$${v.toFixed(2)}`;
}

function fmtTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

export function StatsPage({
  workspace,
  projectFilter,
  tab,
  onTabChange,
  onNotify,
  onOpenOverview,
  onOpenSettings,
  canOperate = true,
}: StatsPageProps): React.ReactElement {
  const [health, setHealth] = useState<CompletionHealth | null>(null);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [digest, setDigest] = useState<WorkspaceDigest | null>(null);
  const [stats, setStats] = useState<RuleStat[]>([]);
  const [customRules, setCustomRules] = useState<CustomRule[]>([]);
  const [chartMetric, setChartMetric] = useState<ChartMetric>("tokens");
  const [activeDayIdx, setActiveDayIdx] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const loadAll = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [h, u, r, d] = await Promise.all([
        api.getCompletionHealth({ workspace }),
        api.getUsageSummary({ workspace, project: projectFilter || undefined }),
        api.listRules(workspace),
        api.getWorkspaceDigest(workspace),
      ]);
      setHealth(h);
      setUsage(u);
      setStats(r.stats);
      setCustomRules(r.rules);
      setDigest(d);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load stats");
    } finally {
      setLoading(false);
    }
  }, [workspace, projectFilter]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  async function toggleRuleMode(st: RuleStat, mode: "active" | "shadow_only" | "paused") {
    const match = customRules.find((r) => r.ruleKey === st.ruleKey);
    if (!match) {
      onNotify(`No editable custom rule found for ${st.ruleKey}.`, "error");
      return;
    }
    try {
      await api.updateRule(
        match.id,
        { mode, pausedReason: mode === "paused" ? "Paused from Stats -> Rules" : "" },
        workspace,
      );
      onNotify(`Set ${st.ruleKey} to ${mode}.`, "ok");
      await loadAll();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update rule", "error");
    }
  }

  const totalTokens = (usage?.totalInputTokens ?? 0) + (usage?.totalCachedTokens ?? 0);
  const cacheHitPct = totalTokens > 0 ? Math.round(((usage?.totalCachedTokens ?? 0) * 100) / totalTokens) : 0;
  const totalRuleFindings = stats.reduce((acc, s) => acc + s.totalFindings, 0);
  const totalRuleFixed = stats.reduce((acc, s) => acc + s.fixedCount, 0);
  const fixRatePct = totalRuleFindings > 0 ? ((totalRuleFixed * 100) / totalRuleFindings).toFixed(1) : "-";
  const noisyCount = stats.filter((s) => s.suggestedPause).length;

  const chartDays = useMemo(() => {
    if (chartMetric === "runs") {
      return (digest?.trends ?? []).map((d) => ({
        day: d.day,
        total: d.runs,
        primary: d.clean,
        secondary: d.needsAttention,
        tertiary: Math.max(0, d.runs - d.clean - d.needsAttention),
        findings: d.findings,
        usd: 0,
        tokens: 0,
      }));
    }
    return (usage?.daily ?? []).map((d) => ({
      day: d.day,
      total: chartMetric === "usd" ? d.costUsd : d.inputTokens + d.cachedTokens + d.outputTokens + d.reasoningTokens,
      primary: d.inputTokens,
      secondary: d.cachedTokens,
      tertiary: d.outputTokens + d.reasoningTokens,
      findings: 0,
      usd: d.costUsd,
      tokens: d.inputTokens + d.cachedTokens + d.outputTokens + d.reasoningTokens,
    }));
  }, [chartMetric, digest?.trends, usage?.daily]);

  const maxChartVal = useMemo(() => {
    let m = 0;
    for (const d of chartDays) if (d.total > m) m = d.total;
    return m > 0 ? m : 1;
  }, [chartDays]);

  const selectedBar =
    activeDayIdx !== null && chartDays[activeDayIdx]
      ? chartDays[activeDayIdx]
      : chartDays.length > 0
        ? chartDays[chartDays.length - 1]
        : null;

  return (
    <div className="flex flex-col gap-5" data-testid="stats-page">
      <PageHead
        title="Stats"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Segmented
              label="Stats view"
              value={tab}
              onChange={(v) => onTabChange(v as StatsTabKey)}
              options={[
                { value: "summary", label: "Summary", testId: "stats-tab-summary" },
                { value: "spend", label: "Spend & tokens", testId: "stats-tab-spend" },
                { value: "security", label: "Security", testId: "stats-tab-security" },
                { value: "rules", label: "Rules", testId: "stats-tab-rules" },
              ]}
            />
            {tab !== "spend" ? (
              <Button variant="outline" size="sm" onClick={() => void loadAll()} disabled={loading} data-testid="stats-refresh">
                <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
              </Button>
            ) : null}
          </div>
        }
      >
        Reliability, spend, security posture, and rule signal{projectFilter ? ` for ${projectFilter}` : ` across workspace ${workspace}`}.
      </PageHead>

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {tab === "summary" ? (
        loading && !health && !usage ? (
          <div className="flex flex-col gap-3">
            <Skeleton className="h-24 w-full" />
            <Skeleton className="h-64 w-full" />
          </div>
        ) : (
          <div className="flex flex-col gap-5">
            {/* Hairline-divided unified telemetry rail */}
            <section className="panel grid grid-cols-1 divide-y divide-line sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-4 lg:divide-x" aria-label="Key telemetry">
              <div className="flex flex-col gap-1 p-4 sm:p-5">
                <span className="text-[12px] font-medium text-ink-subtle">Completion rate</span>
                <span className="flex items-center gap-2 font-mono text-[26px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {health?.healthyTargetOk ? (
                    <CheckCircle2 className="size-5 text-ok" />
                  ) : (
                    <AlertTriangle className="size-5 text-warn" />
                  )}
                  {health ? `${health.completionRate.toFixed(1)}%` : "-"}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {health ? `${health.completed} of ${health.total} eligible runs` : "No runs yet"}
                </span>
              </div>

              <div className="flex flex-col gap-1 p-4 sm:border-l sm:border-line sm:p-5 lg:border-l-0">
                <span className="text-[12px] font-medium text-ink-subtle">Fix velocity</span>
                <span className="font-mono text-[26px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {fixRatePct === "-" ? "-" : `${fixRatePct}%`}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {totalRuleFixed} fixed / {totalRuleFindings} tracked findings
                </span>
              </div>

              <div className="flex flex-col gap-1 p-4 sm:border-t sm:border-line sm:p-5 lg:border-t-0">
                <span className="text-[12px] font-medium text-ink-subtle">Period spend</span>
                <span className="font-mono text-[26px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {usage ? fmtUSD(usage.totalCostUsd) : "-"}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {usage ? `${usage.totalCalls} calls, ${cacheHitPct}% cache hit` : "No calls recorded"}
                </span>
              </div>

              <div className="flex flex-col gap-1 p-4 sm:border-l sm:border-t sm:border-line sm:p-5 lg:border-l-0 lg:border-t-0">
                <span className="text-[12px] font-medium text-ink-subtle">Rule signal</span>
                <span className="font-mono text-[26px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {customRules.length}
                </span>
                <span className={cn("text-[12px] tabular-nums", noisyCount > 0 ? "text-warn" : "text-ink-subtle")}>
                  {noisyCount > 0 ? `${noisyCount} noisy rule alert${noisyCount === 1 ? "" : "s"}` : "All rules healthy"}
                </span>
              </div>
            </section>

            {/* Interactive Daily Activity & Cost Chart */}
            <section className="panel p-4 sm:p-5" data-testid="stats-daily-chart">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
                <div>
                  <h2 className="text-[15px] font-semibold text-ink">Daily trend</h2>
                  <p className="text-[12.5px] text-ink-subtle">
                    Hover or focus any bar to inspect exact figures for that day.
                  </p>
                </div>
                <Segmented
                  label="Daily chart metric"
                  value={chartMetric}
                  onChange={(v) => {
                    setChartMetric(v as ChartMetric);
                    setActiveDayIdx(null);
                  }}
                  options={[
                    { value: "tokens", label: "Tokens" },
                    { value: "usd", label: "USD" },
                    { value: "runs", label: "Runs" },
                  ]}
                />
              </div>

              {selectedBar ? (
                <div className="bento-well mb-3 flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-[12.5px] tabular-nums">
                  <span className="font-mono font-medium text-ink">{selectedBar.day}</span>
                  <div className="flex flex-wrap items-center gap-4 text-ink-muted">
                    {chartMetric === "runs" ? (
                      <>
                        <span>{selectedBar.total} runs</span>
                        <span className="text-ok">{selectedBar.primary} clean</span>
                        <span className="text-amber-ink">{selectedBar.secondary} attention</span>
                        <span>{selectedBar.findings} findings</span>
                      </>
                    ) : chartMetric === "usd" ? (
                      <>
                        <span className="font-mono font-semibold text-ink">{fmtUSD(selectedBar.usd)}</span>
                        <span>{fmtTokens(selectedBar.tokens)} tokens</span>
                      </>
                    ) : (
                      <>
                        <span>{fmtTokens(selectedBar.primary)} input</span>
                        <span className="text-ok">{fmtTokens(selectedBar.secondary)} cached</span>
                        <span>{fmtTokens(selectedBar.tertiary)} output+reasoning</span>
                      </>
                    )}
                  </div>
                </div>
              ) : null}

              {chartDays.length === 0 ? (
                <EmptyState title="No daily records yet">Activity appears here once reviews run.</EmptyState>
              ) : (
                <div className="overflow-x-auto pb-1" tabIndex={0} role="region" aria-label="Daily telemetry chart">
                  <div className="flex min-w-[360px] items-end gap-2 pt-3" style={{ height: 180 }}>
                    {chartDays.map((d, idx) => {
                      const pct = Math.max(d.total > 0 ? 4 : 1, (d.total / maxChartVal) * 100);
                      const isSel = selectedBar?.day === d.day;
                      return (
                        <button
                          key={d.day}
                          type="button"
                          onMouseEnter={() => setActiveDayIdx(idx)}
                          onFocus={() => setActiveDayIdx(idx)}
                          onClick={() => setActiveDayIdx(idx)}
                          aria-label={`${d.day}: ${chartMetric === "usd" ? fmtUSD(d.usd) : chartMetric === "runs" ? `${d.total} runs` : `${fmtTokens(d.tokens)} tokens`}`}
                          className="group flex h-full min-w-[36px] flex-1 cursor-pointer flex-col items-center justify-end gap-1.5 rounded-md focus-visible:outline"
                        >
                          <div className="flex w-full max-w-[34px] flex-1 flex-col justify-end">
                            <div
                              className={cn(
                                "w-full overflow-hidden rounded-t-[5px] transition-opacity duration-150",
                                isSel ? "opacity-100" : "opacity-75 group-hover:opacity-100",
                              )}
                              style={{ height: `${pct}%` }}
                            >
                              {chartMetric === "runs" ? (
                                <div className="flex h-full flex-col justify-end">
                                  {d.tertiary > 0 ? <div className="bg-[var(--seg-done)]" style={{ flex: d.tertiary }} /> : null}
                                  {d.secondary > 0 ? <div className="bg-amber-brand" style={{ flex: d.secondary }} /> : null}
                                  {d.primary > 0 ? <div className="bg-ok" style={{ flex: d.primary }} /> : null}
                                </div>
                              ) : chartMetric === "usd" ? (
                                <div className="h-full bg-ink" />
                              ) : (
                                <div className="flex h-full flex-col justify-end">
                                  {d.tertiary > 0 ? <div className="bg-[var(--seg-done)]" style={{ flex: d.tertiary }} /> : null}
                                  {d.secondary > 0 ? <div className="bg-ok" style={{ flex: d.secondary }} /> : null}
                                  {d.primary > 0 ? <div className="bg-ink" style={{ flex: d.primary }} /> : null}
                                </div>
                              )}
                            </div>
                          </div>
                          <span className={cn("font-mono text-[10.5px] tabular-nums", isSel ? "font-semibold text-ink" : "text-ink-subtle")}>
                            {d.day.slice(5)}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </section>

            {/* 2-Column Analytical Breakdown */}
            <div className="grid gap-4 lg:grid-cols-2">
              <section className="panel flex flex-col gap-3 p-4 sm:p-5">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <h2 className="text-[14px] font-semibold text-ink">Completion &amp; causes</h2>
                    <p className="text-[12px] text-ink-subtle">Why runs did not finish cleanly.</p>
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => onOpenSettings("providers")}>
                    Providers <ChevronRight className="size-3.5" />
                  </Button>
                </div>
                {health && health.total > 0 ? (
                  <>
                    <div className="flex h-3 w-full overflow-hidden rounded-[4px] bg-surface-inset" aria-hidden="true">
                      {health.completedClean > 0 ? (
                        <span className="h-full bg-ok" style={{ width: `${(health.completedClean / health.total) * 100}%` }} />
                      ) : null}
                      {health.needsAttention > 0 ? (
                        <span className="h-full bg-amber-brand" style={{ width: `${(health.needsAttention / health.total) * 100}%` }} />
                      ) : null}
                      {health.incomplete > 0 ? (
                        <span className="h-full bg-[var(--seg-done)]" style={{ width: `${(health.incomplete / health.total) * 100}%` }} />
                      ) : null}
                      {health.failed > 0 ? (
                        <span className="h-full bg-danger" style={{ width: `${(health.failed / health.total) * 100}%` }} />
                      ) : null}
                    </div>
                    {health.topCauses.length === 0 ? (
                      <p className="text-[13px] text-ok">All eligible runs completed cleanly.</p>
                    ) : (
                      <ul className="divide-y divide-line text-[13px]">
                        {health.topCauses.map((c) => (
                          <li key={c.cause} className="flex items-start justify-between gap-3 py-2.5">
                            <div className="min-w-0">
                              <p className="font-medium text-ink">{c.cause}</p>
                              <p className="text-[12px] text-ink-subtle">{c.action}</p>
                            </div>
                            <span className="shrink-0 rounded-full bg-surface-inset px-2 py-0.5 font-mono text-[11px] tabular-nums text-ink-muted">
                              {c.count}
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </>
                ) : (
                  <p className="text-[13px] text-ink-subtle">No runs recorded yet.</p>
                )}
              </section>

              <section className="panel flex flex-col gap-4 p-4 sm:p-5">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <h2 className="text-[14px] font-semibold text-ink">Top models &amp; projects</h2>
                    <p className="text-[12px] text-ink-subtle">Call volume across models and repositories.</p>
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => onTabChange("spend")}>
                    Full spend <ChevronRight className="size-3.5" />
                  </Button>
                </div>
                {usage && usage.byModel.length > 0 ? (
                  <Bars
                    mono
                    rows={usage.byModel.slice(0, 5).map((m) => ({
                      name: m.key,
                      count: m.calls,
                      fill: "var(--ink)",
                    }))}
                  />
                ) : (
                  <p className="text-[13px] text-ink-subtle">No provider calls recorded yet.</p>
                )}
                {usage && usage.byProject.length > 0 ? (
                  <div className="border-t border-line pt-3">
                    <Bars
                      mono
                      rows={usage.byProject.slice(0, 4).map((p) => ({
                        name: p.key,
                        count: p.calls,
                        fill: "var(--ok)",
                      }))}
                    />
                  </div>
                ) : null}
              </section>
            </div>
          </div>
        )
      ) : null}

      {tab === "spend" ? (
        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          <UsagePage
            headingLevel={2}
            workspace={workspace}
            projectFilter={projectFilter}
            onNotify={onNotify}
            canOperate={canOperate}
          />
        </Suspense>
      ) : null}

      {tab === "security" ? (
        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          <SecurityPosturePage workspace={workspace} />
        </Suspense>
      ) : null}

      {tab === "rules" ? (
        <div className="flex flex-col gap-5">
          <section className="panel p-4 sm:p-5">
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

          <details className="panel p-4">
            <summary className="cursor-pointer text-[14px] font-semibold text-ink">
              Historical workspace digest &amp; JSON export
            </summary>
            <div className="mt-4">
              <Suspense fallback={<Skeleton className="h-48 w-full" />}>
                <DigestPage workspace={workspace} onNotify={onNotify} onOpenInbox={onOpenOverview} />
              </Suspense>
            </div>
          </details>
        </div>
      ) : null}
    </div>
  );
}
