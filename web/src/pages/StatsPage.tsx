import React, { Suspense, lazy, useCallback, useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  ChevronRight,
  Pause,
  Play,
  RefreshCw,
} from "lucide-react";
import {
  api,
  type CockpitCategoryStat,
  type CockpitDebtItem,
  type CockpitHotspot,
  type CockpitSummary,
  type CompletionHealth,
  type CustomRule,
  type OverviewPayload,
  type Repository,
  type RuleStat,
  type UsageSummary,
  type WorkspaceDigest,
} from "@/api/client";
import { ChartEmptyState, EmptyState, PageHead, Segmented, UnderlineTabs } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn, formatRelativeTime } from "@/lib/utils";

const UsagePage = lazy(() => import("@/pages/UsagePage").then((m) => ({ default: m.UsagePage })));
const SecurityPosturePage = lazy(() =>
  import("@/pages/SecurityPosturePage").then((m) => ({ default: m.SecurityPosturePage })),
);
const DigestPage = lazy(() => import("@/pages/DigestPage").then((m) => ({ default: m.DigestPage })));

export type StatsTabKey =
  | "summary"
  | "delivered"
  | "productivity"
  | "hotspots"
  | "debt"
  | "spend"
  | "security";

interface StatsPageProps {
  workspace: string;
  projectFilter?: string;
  onProjectFilterChange?: (fullName: string) => void;
  repositories?: Repository[];
  overview?: OverviewPayload | null;
  tab: StatsTabKey;
  onTabChange: (tab: StatsTabKey) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenSnapshot?: (snapshotId: string, fullName: string) => void;
  onOpenOverview: () => void;
  onOpenSettings: (
    section?: string,
    opts?: {
      providersSubTab?: "providers" | "routing" | "budget";
      integrationsTab?: "issues" | "mcp";
    },
  ) => void;
  canOperate?: boolean;
}

type TrendMetric = "rate" | "runs" | "tokens" | "usd";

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

function tierBadgeClass(tier: string): string {
  if (tier === "Elite") return "border-ok-border bg-ok-soft text-ok";
  if (tier === "High") return "border-line-strong bg-surface-inset text-ink";
  if (tier === "Fair") return "border-amber-border bg-amber-soft text-amber-ink";
  return "border-line bg-surface-inset text-ink-subtle";
}

function CompletionGauge({ rate, targetOk }: { rate: number; targetOk: boolean }): React.ReactElement {
  const clamped = Math.max(0, Math.min(100, rate));
  const r = 46;
  const halfCirc = Math.PI * r;
  const dash = (clamped / 100) * halfCirc;
  return (
    <svg viewBox="0 0 120 72" className="h-[72px] w-[120px] shrink-0" role="img" aria-label={`Completion rate ${clamped.toFixed(1)} percent`}>
      <path
        d="M 14 60 A 46 46 0 0 1 106 60"
        fill="none"
        stroke="var(--surface-inset)"
        strokeWidth="10"
        strokeLinecap="round"
      />
      <path
        d="M 14 60 A 46 46 0 0 1 106 60"
        fill="none"
        stroke={targetOk ? "var(--ok)" : "var(--amber-brand)"}
        strokeWidth="10"
        strokeLinecap="round"
        strokeDasharray={`${dash} ${halfCirc}`}
      />
      <text
        x="60"
        y="53"
        textAnchor="middle"
        className="fill-[var(--ink)] font-mono text-[20px] font-semibold tabular-nums"
      >
        {Math.round(clamped)}%
      </text>
    </svg>
  );
}

function RateBars({
  rows,
  tone = "default",
}: {
  rows: CockpitCategoryStat[];
  tone?: "default" | "severity" | "negative";
}): React.ReactElement {
  if (rows.length === 0) {
    return (
      <ChartEmptyState
        title="Once enough data exists, metrics appear here."
        detail={tone === "negative" ? "No dismissed or negative votes recorded in this period." : "Complete reviews to populate this breakdown."}
      />
    );
  }
  const maxSent = Math.max(1, ...rows.map((r) => r.sent));
  return (
    <ul className="flex flex-col gap-3">
      {rows.map((r) => {
        const barW = Math.max(2, Math.min(100, (r.sent / maxSent) * 100));
        const implW = r.sent > 0 ? Math.max(0, Math.min(100, (r.implemented / r.sent) * 100)) : 0;
        const fillClass =
          tone === "negative"
            ? "bg-danger"
            : tone === "severity" && r.key === "error"
              ? "bg-danger"
              : tone === "severity" && r.key === "warning"
                ? "bg-amber-brand"
                : "bg-ok";
        return (
          <li key={r.key} className="flex flex-col gap-1">
            <div className="flex items-center justify-between gap-2 text-[12.5px]">
              <span className="truncate font-medium text-ink">{r.label}</span>
              <span className="shrink-0 font-mono text-[12px] tabular-nums text-ink-muted">
                {tone === "negative"
                  ? `${r.negativeVotes} dismissed (${Math.round(r.rate)}%)`
                  : `${r.implemented}/${r.sent} (${Math.round(r.rate)}%)`}
              </span>
            </div>
            <div className="h-2.5 w-full overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
              <div className="relative h-full rounded-full bg-[var(--seg-done)]/35" style={{ width: `${barW}%` }}>
                <div
                  className={cn("h-full rounded-full", fillClass)}
                  style={{ width: `${tone === "negative" ? Math.min(100, r.rate) : implW}%` }}
                />
              </div>
            </div>
          </li>
        );
      })}
    </ul>
  );
}

interface TrendPoint {
  day: string;
  value: number;
  label: string;
  detail: string;
  secondaryValue?: number;
}

function DashboardTrendChart({
  points,
  metric,
  onSelect,
  selectedIdx,
}: {
  points: TrendPoint[];
  metric: TrendMetric;
  onSelect: (idx: number) => void;
  selectedIdx: number | null;
}): React.ReactElement {
  if (points.length === 0) {
    return (
      <ChartEmptyState
        title="Once enough data exists, trend lines appear here."
        detail="Run PR or CLI reviews to chart implementation rate, volume, and spend."
        className="py-12"
      />
    );
  }

  const maxVal = (() => {
    if (metric === "rate") return 100;
    let m = 0;
    for (const p of points) if (p.value > m) m = p.value;
    return m > 0 ? m * 1.15 : 1;
  })();

  const W = 820;
  const H = 224;
  const padL = 52;
  const padR = 20;
  const padT = 18;
  const padB = 34;
  const chartW = W - padL - padR;
  const chartH = H - padT - padB;
  const baseY = padT + chartH;

  const step = chartW / Math.max(1, points.length);
  const barW = Math.max(10, Math.min(34, step * 0.56));
  const ticks = [0, 0.25, 0.5, 0.75, 1];

  function fmtTick(v: number): string {
    if (metric === "rate") return `${Math.round(v)}%`;
    if (metric === "usd") return v < 0.1 && v > 0 ? `$${v.toFixed(2)}` : `$${v.toFixed(v >= 10 ? 0 : 1)}`;
    if (metric === "tokens") return fmtTokens(Math.round(v));
    return String(Math.round(v));
  }

  const linePoints = points
    .map((p, idx) => {
      const cx = padL + idx * step + step / 2;
      const cy = baseY - (Math.max(0, p.value) / maxVal) * chartH;
      return `${cx.toFixed(1)},${cy.toFixed(1)}`;
    })
    .join(" ");

  const activeIdx = selectedIdx !== null && points[selectedIdx] ? selectedIdx : points.length - 1;

  return (
    <div className="flex flex-col gap-2">
      <div className="overflow-x-auto pb-1" tabIndex={0} role="region" aria-label={`Daily ${metric} chart`}>
        <svg
          viewBox={`0 0 ${W} ${H}`}
          className="h-[224px] w-full min-w-[540px]"
          aria-hidden="true"
        >
          {/* Dashed horizontal gridlines and Y-axis ticks */}
          {ticks.map((t) => {
            const y = baseY - t * chartH;
            return (
              <g key={t}>
                <line
                  x1={padL}
                  y1={y}
                  x2={W - padR}
                  y2={y}
                  stroke="var(--line)"
                  strokeDasharray={t === 0 ? undefined : "4 4"}
                  strokeWidth="1"
                />
                <text
                  x={padL - 8}
                  y={y + 4}
                  textAnchor="end"
                  className="fill-[var(--ink-subtle)] font-mono text-[10.5px] tabular-nums"
                >
                  {fmtTick(t * maxVal)}
                </text>
              </g>
            );
          })}

          {/* Bars */}
          {points.map((p, idx) => {
            const cx = padL + idx * step + step / 2;
            const x = cx - barW / 2;
            const h = Math.max(p.value > 0 ? 3 : 0, (Math.max(0, p.value) / maxVal) * chartH);
            const isActive = idx === activeIdx;
            return (
              <g
                key={p.day}
                className="cursor-pointer"
                onMouseEnter={() => onSelect(idx)}
                onClick={() => onSelect(idx)}
              >
                <rect x={padL + idx * step} y={padT} width={step} height={chartH + padB} fill="transparent" />
                <rect
                  x={x}
                  y={baseY - h}
                  width={barW}
                  height={h}
                  rx="4"
                  fill={
                    isActive
                      ? metric === "rate"
                        ? "var(--ok)"
                        : metric === "usd"
                          ? "var(--amber-brand)"
                          : "var(--ink)"
                      : metric === "rate"
                        ? "color-mix(in srgb, var(--ok) 45%, var(--surface-inset))"
                        : "var(--seg-done)"
                  }
                  opacity={isActive ? 1 : 0.72}
                />
                <text
                  x={cx}
                  y={H - 12}
                  textAnchor="middle"
                  className={cn(
                    "font-mono text-[10.5px] tabular-nums",
                    isActive ? "fill-[var(--ink)] font-semibold" : "fill-[var(--ink-subtle)]",
                  )}
                >
                  {p.day.slice(5)}
                </text>
              </g>
            );
          })}

          {/* Smooth trend polyline overlay */}
          {points.length > 1 ? (
            <>
              <polyline
                points={linePoints}
                fill="none"
                stroke={metric === "rate" ? "var(--amber-brand)" : "var(--ink)"}
                strokeWidth="2"
                strokeLinejoin="round"
                strokeLinecap="round"
                opacity={metric === "rate" ? 0.95 : 0.6}
              />
              {points.map((p, idx) => {
                const cx = padL + idx * step + step / 2;
                const cy = baseY - (Math.max(0, p.value) / maxVal) * chartH;
                const isActive = idx === activeIdx;
                return (
                  <circle
                    key={`dot-${p.day}`}
                    cx={cx}
                    cy={cy}
                    r={isActive ? 4 : 2.5}
                    fill={isActive ? (metric === "rate" ? "var(--amber-brand)" : "var(--ink)") : "var(--surface)"}
                    stroke={metric === "rate" ? "var(--amber-brand)" : "var(--ink)"}
                    strokeWidth="1.5"
                  />
                );
              })}
            </>
          ) : null}
        </svg>
      </div>
      <div className="sr-only">
        <table>
          <caption>Daily {metric} metrics</caption>
          <thead>
            <tr>
              <th>Day</th>
              <th>Detail</th>
            </tr>
          </thead>
          <tbody>
            {points.map((p) => (
              <tr key={p.day}>
                <td>{p.day}</td>
                <td>{p.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function StatsPage({
  workspace,
  projectFilter = "",
  onProjectFilterChange,
  repositories = [],
  overview,
  tab,
  onTabChange,
  onNotify,
  onOpenSnapshot,
  onOpenOverview,
  onOpenSettings,
  canOperate = true,
}: StatsPageProps): React.ReactElement {
  const [days, setDays] = useState<string>("15");
  const [cockpit, setCockpit] = useState<CockpitSummary | null>(null);
  const [health, setHealth] = useState<CompletionHealth | null>(null);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [digest, setDigest] = useState<WorkspaceDigest | null>(null);
  const [stats, setStats] = useState<RuleStat[]>([]);
  const [customRules, setCustomRules] = useState<CustomRule[]>([]);
  const [trendMetric, setTrendMetric] = useState<TrendMetric>("rate");
  const [selectedDayIdx, setSelectedDayIdx] = useState<number | null>(null);
  const [negMode, setNegMode] = useState<"category" | "trend">("category");
  const [debtSev, setDebtSev] = useState<"all" | "error" | "warning" | "info">("all");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);

  const loadAll = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [c, h, u, r, d] = await Promise.all([
        api.getCockpitSummary({ workspace, project: projectFilter || undefined, days: Number(days) || 15 }).catch(() => null),
        api.getCompletionHealth({ workspace }).catch(() => null),
        api.getUsageSummary({ workspace, project: projectFilter || undefined }).catch(() => null),
        api.listRules(workspace).catch(() => ({ rules: [] as CustomRule[], library: [], stats: [] as RuleStat[] })),
        api.getWorkspaceDigest(workspace).catch(() => null),
      ]);
      setCockpit(c);
      setHealth(h);
      setUsage(u);
      setStats(r.stats);
      setCustomRules(r.rules);
      setDigest(d);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load dashboard");
    } finally {
      setLoading(false);
    }
  }, [workspace, projectFilter, days]);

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
        { mode, pausedReason: mode === "paused" ? "Paused from Dashboard" : "" },
        workspace,
      );
      onNotify(`Set ${st.ruleKey} to ${mode}.`, "ok");
      await loadAll();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update rule", "error");
    }
  }

  // Truthful derived fallbacks when cockpit endpoint is not yet populated.
  const totalRuleFindings = stats.reduce((acc, s) => acc + s.totalFindings, 0);
  const totalRuleFixed = stats.reduce((acc, s) => acc + s.fixedCount, 0);
  const totalDismissed = stats.reduce((acc, s) => acc + s.dismissedCount, 0);

  const suggestionsSent = cockpit?.suggestionsSent ?? totalRuleFindings;
  const suggestionsImplemented = cockpit?.suggestionsImplemented ?? totalRuleFixed;
  const implRate =
    cockpit?.implementationRate ??
    (suggestionsSent > 0 ? (suggestionsImplemented * 100) / suggestionsSent : 0);
  const prsProcessed = cockpit?.prsProcessed ?? health?.total ?? 0;
  const prevPrsProcessed = cockpit?.prevPrsProcessed ?? 0;
  const negativeVotes = cockpit?.negativeVotes ?? totalDismissed;
  const negativeVoteRate =
    cockpit?.negativeVoteRate ??
    (suggestionsSent > 0 && negativeVotes > 0 ? (negativeVotes * 100) / suggestionsSent : undefined);
  const criticalUnaddressed =
    cockpit?.criticalUnaddressed ??
    stats.reduce((acc, s) => acc + s.mergedOpenCount, 0);

  const trendPoints = useMemo<TrendPoint[]>(() => {
    if (trendMetric === "tokens" || trendMetric === "usd") {
      return (usage?.daily ?? []).map((d) => {
        const toks = d.inputTokens + d.cachedTokens + d.outputTokens + d.reasoningTokens;
        return {
          day: d.day,
          value: trendMetric === "usd" ? d.costUsd : toks,
          label: trendMetric === "usd" ? fmtUSD(d.costUsd) : fmtTokens(toks),
          detail:
            trendMetric === "usd"
              ? `${fmtUSD(d.costUsd)} across ${d.calls} call${d.calls === 1 ? "" : "s"}`
              : `${fmtTokens(d.inputTokens)} in, ${fmtTokens(d.cachedTokens)} cached, ${fmtTokens(d.outputTokens + d.reasoningTokens)} out`,
        };
      });
    }
    if (cockpit && cockpit.weeklyTrend.length > 0) {
      return cockpit.weeklyTrend.map((p) => ({
        day: p.day,
        value: trendMetric === "rate" ? p.rate : p.runs,
        label: trendMetric === "rate" ? `${Math.round(p.rate)}%` : `${p.runs} runs`,
        detail:
          trendMetric === "rate"
            ? `${Math.round(p.rate)}% fixed (${p.implemented}/${p.sent})`
            : `${p.runs} runs (${p.clean} clean, ${p.attention} attention)`,
      }));
    }
    return (digest?.trends ?? []).map((d) => ({
      day: d.day,
      value: trendMetric === "rate" ? (d.runs > 0 ? (d.clean * 100) / d.runs : 0) : d.runs,
      label: trendMetric === "rate" ? `${d.runs > 0 ? Math.round((d.clean * 100) / d.runs) : 0}%` : `${d.runs} runs`,
      detail:
        trendMetric === "rate"
          ? `${d.clean}/${d.runs} clean runs, ${d.findings} findings`
          : `${d.runs} runs (${d.clean} clean, ${d.needsAttention} attention, ${d.findings} findings)`,
    }));
  }, [cockpit, digest?.trends, trendMetric, usage?.daily]);

  const activeTrendPoint =
    selectedDayIdx !== null && trendPoints[selectedDayIdx]
      ? trendPoints[selectedDayIdx]
      : trendPoints.length > 0
        ? trendPoints[trendPoints.length - 1]
        : null;

  const byCategory = useMemo<CockpitCategoryStat[]>(() => {
    if (cockpit?.byCategory && cockpit.byCategory.length > 0) return cockpit.byCategory;
    return stats.map((s) => ({
      key: s.ruleKey,
      label: s.ruleKey,
      sent: s.totalFindings,
      implemented: s.fixedCount,
      rate: s.totalFindings > 0 ? (s.fixedCount * 100) / s.totalFindings : 0,
      negativeVotes: s.dismissedCount,
    }));
  }, [cockpit?.byCategory, stats]);

  const bySeverity = useMemo<CockpitCategoryStat[]>(() => {
    if (cockpit?.bySeverity && cockpit.bySeverity.length > 0) return cockpit.bySeverity;
    return [];
  }, [cockpit?.bySeverity]);

  const negativeByCategory = useMemo<CockpitCategoryStat[]>(() => {
    if (cockpit?.negativeByCategory && cockpit.negativeByCategory.length > 0) return cockpit.negativeByCategory;
    return stats
      .filter((s) => s.dismissedCount > 0)
      .map((s) => ({
        key: s.ruleKey,
        label: s.ruleKey,
        sent: s.totalFindings,
        implemented: s.fixedCount,
        rate: s.totalFindings > 0 ? (s.dismissedCount * 100) / s.totalFindings : 0,
        negativeVotes: s.dismissedCount,
      }));
  }, [cockpit?.negativeByCategory, stats]);

  const hotspots: CockpitHotspot[] = cockpit?.hotspots ?? [];
  const debtItems: CockpitDebtItem[] = useMemo(() => {
    const base = cockpit?.debtItems ?? [];
    if (debtSev === "all") return base;
    return base.filter((d) => d.severity === debtSev);
  }, [cockpit?.debtItems, debtSev]);
  const deliveredItems = cockpit?.deliveredAsAsked ?? [];
  const noisyCount = stats.filter((s) => s.suggestedPause).length;
  const totalBudget = overview?.monthBudgetUsd ?? 0;

  return (
    <div className="flex flex-col gap-5" data-testid="stats-page">
      <PageHead
        title="Dashboard"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {activeRepos.length > 1 && onProjectFilterChange ? (
              <SelectField
                aria-label="Filter dashboard by repository"
                value={projectFilter}
                onChange={(e) => onProjectFilterChange(e.target.value)}
                searchable
                className="h-9 text-[12.5px]"
              >
                <option value="">All repositories</option>
                {activeRepos.map((r) => (
                  <option key={r.id} value={r.fullName}>
                    {r.fullName}
                  </option>
                ))}
              </SelectField>
            ) : null}
            <SelectField
              aria-label="Dashboard timeframe"
              value={days}
              onChange={(e) => setDays(e.target.value)}
              className="h-9 text-[12.5px]"
            >
              <option value="7">Last 7 days</option>
              <option value="15">Last 15 days</option>
              <option value="30">Last 30 days</option>
              <option value="90">Last 90 days</option>
            </SelectField>
            {tab !== "spend" ? (
              <Button variant="outline" size="sm" className="h-9" onClick={() => void loadAll()} disabled={loading} data-testid="stats-refresh">
                <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
              </Button>
            ) : null}
          </div>
        }
      >
        Review impact, delivery velocity, hotspots, debt, and spend{projectFilter ? ` for ${projectFilter}` : ` across workspace ${workspace}`}.
      </PageHead>

      <UnderlineTabs
        label="Dashboard view"
        value={tab}
        onChange={onTabChange}
        options={[
          { value: "summary", label: "Reviews", testId: "stats-tab-summary" },
          { value: "delivered", label: "Delivered as asked", count: deliveredItems.length || undefined, testId: "stats-tab-delivered" },
          { value: "productivity", label: "Productivity", testId: "stats-tab-productivity" },
          { value: "hotspots", label: "Code hotspots", count: hotspots.length || undefined, testId: "stats-tab-hotspots" },
          { value: "debt", label: "Tech debt", count: (cockpit?.debtItems.length ?? 0) > 0 ? cockpit?.debtItems.length : undefined, testId: "stats-tab-debt" },
          { value: "spend", label: "Spend & tokens", testId: "stats-tab-spend" },
          { value: "security", label: "Security", testId: "stats-tab-security" },
        ]}
      />

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {tab === "summary" ? (
        loading && !cockpit && !health && !usage ? (
          <div className="flex flex-col gap-4">
            <Skeleton className="h-28 w-full" />
            <Skeleton className="h-64 w-full" />
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {/* 5-column KPI strip */}
            <section className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5" aria-label="Review KPIs">
              <div className="panel kpi-card flex flex-col justify-between gap-2 p-4">
                <span className="text-[12px] font-medium text-ink-subtle">Implementation rate</span>
                <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {suggestionsSent > 0 ? `${implRate.toFixed(1)}%` : "-"}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {suggestionsImplemented} of {suggestionsSent} findings fixed
                </span>
              </div>

              <div className="panel kpi-card flex flex-col justify-between gap-2 p-4">
                <span className="text-[12px] font-medium text-ink-subtle">Suggestions sent</span>
                <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {suggestionsSent}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">in last {days} days</span>
              </div>

              <div className="panel kpi-card flex flex-col justify-between gap-2 p-4">
                <span className="text-[12px] font-medium text-ink-subtle">PRs processed</span>
                <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {prsProcessed}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {prevPrsProcessed > 0
                    ? `${prevPrsProcessed} previous period`
                    : health
                      ? `${health.completionRate.toFixed(1)}% completed`
                      : "no previous period"}
                </span>
              </div>

              <div className="panel kpi-card flex flex-col justify-between gap-2 p-4">
                <span className="text-[12px] font-medium text-ink-subtle">Negative feedback rate</span>
                <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {typeof negativeVoteRate === "number" ? `${negativeVoteRate.toFixed(1)}%` : "-"}
                </span>
                <span className="text-[12px] text-ink-subtle tabular-nums">
                  {negativeVotes > 0 ? `${negativeVotes} dismissed findings` : "no negative feedback"}
                </span>
              </div>

              <button
                type="button"
                onClick={() => onTabChange("debt")}
                className="panel-alert-danger flex cursor-pointer flex-col justify-between gap-2 p-4 text-left transition-colors hover:border-danger"
              >
                <span className="text-[12px] font-medium text-danger">Critical not addressed</span>
                <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-danger">
                  {criticalUnaddressed}
                </span>
                <span className="inline-flex items-center gap-1 text-[12px] text-ink-muted">
                  Inspect merged debt <ArrowRight className="size-3" />
                </span>
              </button>
            </section>

            {/* Full-width interactive trend chart */}
            <section className="panel p-4 sm:p-5" data-testid="stats-daily-chart">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
                <div>
                  <h2 className="text-[15px] font-semibold text-ink">
                    {trendMetric === "rate"
                      ? "Implementation rate - over time"
                      : trendMetric === "runs"
                        ? "Review volume - over time"
                        : trendMetric === "usd"
                          ? "Spend - over time"
                          : "Token usage - over time"}
                  </h2>
                  <p className="text-[12.5px] text-ink-subtle">
                    Hover or focus any point to inspect exact daily metrics.
                  </p>
                </div>
                <Segmented
                  label="Trend metric"
                  value={trendMetric}
                  onChange={(v) => {
                    setTrendMetric(v as TrendMetric);
                    setSelectedDayIdx(null);
                  }}
                  options={[
                    { value: "rate", label: "Fix rate" },
                    { value: "runs", label: "Runs" },
                    { value: "tokens", label: "Tokens" },
                    { value: "usd", label: "USD" },
                  ]}
                />
              </div>

              {activeTrendPoint ? (
                <div className="bento-well mb-3 flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-[12.5px] tabular-nums">
                  <span className="font-mono font-semibold text-ink">{activeTrendPoint.day}</span>
                  <span className="font-mono font-medium text-ink-muted">{activeTrendPoint.detail}</span>
                </div>
              ) : null}

              <DashboardTrendChart
                points={trendPoints}
                metric={trendMetric}
                selectedIdx={selectedDayIdx}
                onSelect={setSelectedDayIdx}
              />
            </section>

            {/* Category & Severity breakdown */}
            <div className="grid gap-4 lg:grid-cols-2">
              <section className="panel p-4 sm:p-5">
                <div className="mb-4">
                  <h2 className="text-[14.5px] font-semibold text-ink">Implementation rate by category</h2>
                  <p className="text-[12px] text-ink-subtle">Sent vs fixed findings across review scopes.</p>
                </div>
                <RateBars rows={byCategory} />
              </section>

              <section className="panel p-4 sm:p-5">
                <div className="mb-4">
                  <h2 className="text-[14.5px] font-semibold text-ink">Implementation rate by severity</h2>
                  <p className="text-[12px] text-ink-subtle">Expected descending gradient: error &gt; warning &gt; info.</p>
                </div>
                <RateBars rows={bySeverity} tone="severity" />
              </section>
            </div>

            {/* Custom rules & Negative feedback */}
            <div className="grid gap-4 lg:grid-cols-2">
              <section className="panel p-4 sm:p-5">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-[14.5px] font-semibold text-ink">Custom rules &amp; learning</h2>
                    <p className="text-[12px] text-ink-subtle">
                      {cockpit?.learningStatus.enabled
                        ? `Weekly learning active (${cockpit.learningStatus.windowDays}d window, ${cockpit.learningStatus.draftedCount} drafted).`
                        : "Track rule signal and pause noisy rules automatically."}
                    </p>
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => onOpenSettings("review")}>
                    Manage <ChevronRight className="size-3.5" />
                  </Button>
                </div>
                {stats.length === 0 ? (
                  <ChartEmptyState title="No tracked rule signal yet." detail="Enable rules in Settings -> Review & rules." />
                ) : (
                  <ul className="divide-y divide-line text-[13px]">
                    {stats.slice(0, 6).map((s) => {
                      const pct = s.totalFindings > 0 ? Math.round((s.fixedCount * 100) / s.totalFindings) : 0;
                      const match = customRules.find((r) => r.ruleKey === s.ruleKey);
                      return (
                        <li key={s.ruleKey} className="flex flex-wrap items-center justify-between gap-2 py-2.5">
                          <div className="min-w-0">
                            <span className="font-mono text-[12.5px] font-medium text-ink">{s.ruleKey}</span>
                            {s.suggestedPause ? (
                              <span className="ml-2 rounded-full border border-warn-border bg-warn-soft px-2 py-0.5 text-[11px] font-medium text-warn">
                                Noisy
                              </span>
                            ) : null}
                            <p className="text-[12px] text-ink-subtle tabular-nums">
                              {s.fixedCount}/{s.totalFindings} fixed ({pct}%) - {s.dismissedCount} dismissed
                            </p>
                          </div>
                          {canOperate && match ? (
                            <Button
                              variant="outline"
                              size="sm"
                              className="h-7 text-xs"
                              onClick={() => void toggleRuleMode(s, match.mode === "paused" ? "active" : "paused")}
                            >
                              {match.mode === "paused" ? (
                                <>
                                  <Play className="size-3" /> Resume
                                </>
                              ) : (
                                <>
                                  <Pause className="size-3" /> Pause
                                </>
                              )}
                            </Button>
                          ) : null}
                        </li>
                      );
                    })}
                  </ul>
                )}
                {noisyCount > 0 ? (
                  <p className="mt-2 border-t border-line pt-2 text-[12px] text-warn">
                    {noisyCount} rule{noisyCount === 1 ? " is" : "s are"} flagged for low fix rate.
                  </p>
                ) : null}
              </section>

              <section className="panel p-4 sm:p-5">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-[14.5px] font-semibold text-ink">Negative feedback</h2>
                    <p className="text-[12px] text-ink-subtle">Where reviewers dismissed DiffOtter suggestions.</p>
                  </div>
                  <Segmented
                    label="Negative feedback view"
                    value={negMode}
                    onChange={(v) => setNegMode(v as "category" | "trend")}
                    options={[
                      { value: "category", label: "By category" },
                      { value: "trend", label: "Trend" },
                    ]}
                  />
                </div>
                {negMode === "category" ? (
                  <RateBars rows={negativeByCategory} tone="negative" />
                ) : negativeVotes === 0 ? (
                  <ChartEmptyState title="No negative feedback in this period." detail="Dismissed findings will trend here over time." />
                ) : (
                  <div className="bento-well px-4 py-6 text-center text-[13px] text-ink-muted tabular-nums">
                    {negativeVotes} dismissed findings recorded ({typeof negativeVoteRate === "number" ? `${negativeVoteRate.toFixed(1)}%` : "-"} of suggestions).
                  </div>
                )}
              </section>
            </div>

            {/* Compact Spend Pulse Footer */}
            <div className="panel flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-[13px]">
              <div className="flex flex-wrap items-center gap-4 tabular-nums">
                <span className="text-ink-subtle">Period spend</span>
                <span className="font-mono font-semibold text-ink">{usage ? fmtUSD(usage.totalCostUsd) : "-"}</span>
                {totalBudget > 0 ? (
                  <span className="text-ink-subtle">of {fmtUSD(totalBudget)} monthly cap</span>
                ) : null}
                {usage ? (
                  <span className="text-ink-subtle">{usage.totalCalls} calls</span>
                ) : null}
              </div>
              <Button variant="ghost" size="sm" onClick={() => onTabChange("spend")}>
                Open spend &amp; tokens <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </div>
        )
      ) : null}

      {tab === "delivered" ? (
        <section className="panel overflow-hidden">
          {deliveredItems.length === 0 ? (
            <EmptyState
              title="No issue-linked validations yet"
              action={
                <Button size="sm" onClick={() => onOpenSettings("integrations", { integrationsTab: "issues" })}>
                  Connect issue trackers
                </Button>
              }
            >
              Turn on Git Issues, Linear, Jira, or Sentry in Settings -&gt; Integrations to verify every pull request against the issue it implements.
            </EmptyState>
          ) : (
            <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Delivered as asked table">
              <table className="w-full min-w-[680px] text-left text-[13px]">
                <thead className="border-b border-line bg-surface-inset/70 text-[12px] text-ink-subtle">
                  <tr>
                    <th className="px-4 py-2.5 font-medium">Pull request</th>
                    <th className="px-4 py-2.5 font-medium">Issue</th>
                    <th className="px-4 py-2.5 font-medium">Checks</th>
                    <th className="px-4 py-2.5 font-medium">Status</th>
                    <th className="px-4 py-2.5 font-medium">Summary</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {deliveredItems.map((item) => (
                    <tr key={`${item.snapshotId}-${item.issueKey}`} className="hover:bg-surface-hover">
                      <td className="px-4 py-3 font-mono text-[12.5px]">
                        <button
                          type="button"
                          onClick={() => onOpenSnapshot?.(item.snapshotId, item.repository)}
                          className="cursor-pointer font-medium text-ink hover:underline"
                        >
                          {item.repository} #{item.pullNumber}
                        </button>
                      </td>
                      <td className="px-4 py-3 font-mono text-[12px] text-ink-muted">
                        {item.issueKey} <span className="text-ink-subtle">({item.provider})</span>
                      </td>
                      <td className="px-4 py-3 font-mono tabular-nums text-ink-muted">
                        {item.passed}/{item.checked}
                      </td>
                      <td className="px-4 py-3">
                        <span
                          className={cn(
                            "inline-flex rounded-full border px-2 py-0.5 text-[11px] font-medium capitalize",
                            item.status === "passed" || item.status === "met"
                              ? "border-ok-border bg-ok-soft text-ok"
                              : "border-amber-border bg-amber-soft text-amber-ink",
                          )}
                        >
                          {item.status}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-ink-muted">{item.summary}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : null}

      {tab === "productivity" ? (
        <div className="flex flex-col gap-4">
          <section className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4" aria-label="Delivery metrics">
            {[
              {
                label: "Review frequency",
                value: cockpit ? `${cockpit.productivity.deployFreqPerWeek.toFixed(1)}` : `${prsProcessed}`,
                unit: cockpit ? "/week" : "total",
                tier: cockpit?.productivity.deployFreqTier ?? "Needs data",
              },
              {
                label: "PR cycle time (p75)",
                value: cockpit ? `${Math.round(cockpit.productivity.cycleTimeHoursP75)}` : "-",
                unit: cockpit ? "h" : "",
                tier: cockpit?.productivity.cycleTimeTier ?? "Needs data",
              },
              {
                label: "Attention ratio",
                value: cockpit ? `${Math.round(cockpit.productivity.bugRatio)}` : "-",
                unit: cockpit ? "%" : "",
                tier: cockpit?.productivity.bugRatioTier ?? "Needs data",
              },
              {
                label: "PR size (p75)",
                value: cockpit ? `${cockpit.productivity.prSizeLinesP75}` : "-",
                unit: cockpit ? "lines" : "",
                tier: cockpit?.productivity.prSizeTier ?? "Needs data",
              },
            ].map((m) => (
              <div key={m.label} className="panel kpi-card flex flex-col justify-between gap-2 p-4 sm:p-5">
                <span className="text-[12px] font-medium text-ink-subtle">{m.label}</span>
                <div className="flex items-baseline gap-1.5 tabular-nums">
                  <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] text-ink">
                    {m.value}
                  </span>
                  {m.unit ? <span className="text-[12.5px] text-ink-subtle">{m.unit}</span> : null}
                </div>
                <div>
                  <span className={cn("inline-flex rounded-full border px-2 py-0.5 text-[11px] font-medium", tierBadgeClass(m.tier))}>
                    {m.tier}
                  </span>
                </div>
              </div>
            ))}
          </section>

          <section className="panel p-4 sm:p-5">
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div>
                <h2 className="text-[15px] font-semibold text-ink">Review reliability &amp; completion</h2>
                <p className="mt-0.5 flex items-center gap-1.5 text-[13px] text-ink-muted">
                  {health?.healthyTargetOk ? (
                    <CheckCircle2 className="size-4 text-ok" />
                  ) : (
                    <AlertTriangle className="size-4 text-warn" />
                  )}
                  {health
                    ? `${health.completed} of ${health.total} eligible runs finished (${health.healthyTargetOk ? "on >=95% target" : "below 95% target"}).`
                    : "No completion health data yet."}
                </p>
              </div>
              {health ? <CompletionGauge rate={health.completionRate} targetOk={health.healthyTargetOk} /> : null}
            </div>

            {health && health.total > 0 ? (
              <div className="mt-4 flex flex-col gap-3">
                <div className="flex h-2.5 w-full overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
                  {health.completedClean > 0 ? (
                    <span className="h-full bg-ok" style={{ width: `${(health.completedClean / Math.max(1, health.total)) * 100}%` }} />
                  ) : null}
                  {health.needsAttention > 0 ? (
                    <span className="h-full bg-amber-brand" style={{ width: `${(health.needsAttention / Math.max(1, health.total)) * 100}%` }} />
                  ) : null}
                  {health.incomplete > 0 ? (
                    <span className="h-full bg-[var(--seg-done)]" style={{ width: `${(health.incomplete / Math.max(1, health.total)) * 100}%` }} />
                  ) : null}
                  {health.failed > 0 ? (
                    <span className="h-full bg-danger" style={{ width: `${(health.failed / Math.max(1, health.total)) * 100}%` }} />
                  ) : null}
                </div>

                {health.topCauses.length > 0 ? (
                  <ul className="divide-y divide-line text-[13px]">
                    {health.topCauses.map((c) => (
                      <li key={c.cause} className="flex items-start justify-between gap-3 py-2.5">
                        <div>
                          <p className="font-medium text-ink">{c.cause}</p>
                          <p className="text-[12px] text-ink-subtle">{c.action}</p>
                        </div>
                        <span className="shrink-0 rounded-full bg-surface-inset px-2 py-0.5 font-mono text-[11px] tabular-nums text-ink-muted">
                          {c.count}
                        </span>
                      </li>
                    ))}
                  </ul>
                ) : null}

                <div>
                  <Button variant="outline" size="sm" onClick={() => onOpenSettings("providers")}>
                    Tune provider failover
                  </Button>
                </div>
              </div>
            ) : null}
          </section>
        </div>
      ) : null}

      {tab === "hotspots" ? (
        <section className="panel overflow-hidden">
          {hotspots.length === 0 ? (
            <EmptyState title="No code hotspots detected yet">
              Files with repeated findings across pull requests will appear here ranked by concentration.
            </EmptyState>
          ) : (
            <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Code hotspots table">
              <table className="w-full min-w-[620px] text-left text-[13px]">
                <thead className="border-b border-line bg-surface-inset/70 text-[12px] text-ink-subtle">
                  <tr>
                    <th className="px-4 py-2.5 font-medium">File</th>
                    <th className="px-4 py-2.5 font-medium">Repository</th>
                    <th className="px-4 py-2.5 text-right font-medium">Findings</th>
                    <th className="px-4 py-2.5 text-right font-medium">Errors</th>
                    <th className="px-4 py-2.5 text-right font-medium">Warnings</th>
                    <th className="px-4 py-2.5 text-right font-medium">Last seen</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line tabular-nums">
                  {hotspots.map((h) => (
                    <tr key={`${h.repository}-${h.path}`} className="hover:bg-surface-hover">
                      <td className="px-4 py-3 font-mono text-[12.5px] font-medium text-ink">{h.path}</td>
                      <td className="px-4 py-3 font-mono text-[12px] text-ink-muted">{h.repository}</td>
                      <td className="px-4 py-3 text-right font-mono font-semibold text-ink">{h.findings}</td>
                      <td className="px-4 py-3 text-right font-mono text-danger">{h.errors}</td>
                      <td className="px-4 py-3 text-right font-mono text-amber-ink">{h.warnings}</td>
                      <td className="px-4 py-3 text-right text-ink-subtle">{formatRelativeTime(h.lastSeenAt)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : null}

      {tab === "debt" ? (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented
              label="Filter debt severity"
              value={debtSev}
              onChange={(v) => setDebtSev(v as "all" | "error" | "warning" | "info")}
              options={[
                { value: "all", label: "All" },
                { value: "error", label: "Error" },
                { value: "warning", label: "Warning" },
                { value: "info", label: "Info" },
              ]}
            />
            <Button variant="outline" size="sm" onClick={() => onOpenSettings("approval")}>
              Auto-create debt issues settings
            </Button>
          </div>
          <section className="panel overflow-hidden">
            {debtItems.length === 0 ? (
              <EmptyState title="No unaddressed tech debt items">
                Unimplemented suggestions from merged pull requests will be tracked here automatically.
              </EmptyState>
            ) : (
              <ul className="divide-y divide-line">
                {debtItems.map((item) => (
                  <li key={item.id} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 hover:bg-surface-hover">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2 text-[12px]">
                        <span
                          className={cn(
                            "rounded border px-1.5 py-0.5 font-mono text-[11px] uppercase",
                            item.severity === "error"
                              ? "border-danger-border bg-danger-soft text-danger"
                              : item.severity === "warning"
                                ? "border-amber-border bg-amber-soft text-amber-ink"
                                : "border-line bg-surface-inset text-ink-subtle",
                          )}
                        >
                          {item.severity}
                        </span>
                        <span className="font-medium text-ink">{item.title}</span>
                      </div>
                      <p className="mt-0.5 font-mono text-[12px] text-ink-subtle">
                        {item.repository} #{item.pullNumber} - {item.path} ({item.category})
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-3 text-[12px]">
                      <span className="text-ink-subtle">{formatRelativeTime(item.createdAt)}</span>
                      {onOpenSnapshot ? (
                        <Button variant="outline" size="sm" className="h-7 text-xs" onClick={() => onOpenSnapshot(item.snapshotId, item.repository)}>
                          Open PR
                        </Button>
                      ) : null}
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      ) : null}

      {tab === "spend" ? (
        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          <UsagePage
            workspace={workspace}
            projectFilter={projectFilter}
            headingLevel={2}
            onNotify={onNotify}
            canOperate={canOperate}
          />
        </Suspense>
      ) : null}

      {tab === "security" ? (
        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          <div className="flex flex-col gap-5">
            <SecurityPosturePage workspace={workspace} />
            <details className="panel group overflow-hidden">
              <summary className="flex cursor-pointer items-center justify-between px-4 py-3 text-[14px] font-semibold text-ink hover:bg-surface-hover">
                <span>Historical review digest</span>
                <ChevronRight className="size-4 text-ink-subtle transition-transform group-open:rotate-90" />
              </summary>
              <div className="border-t border-line p-4">
                <DigestPage workspace={workspace} onOpenInbox={onOpenOverview} onNotify={onNotify} />
              </div>
            </details>
          </div>
        </Suspense>
      ) : null}
    </div>
  );
}
