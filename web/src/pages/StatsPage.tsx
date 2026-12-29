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

function tierStampClass(tier: string): string {
  if (tier === "Elite") return "stamp-ok";
  if (tier === "High") return "stamp-neutral";
  if (tier === "Fair") return "stamp-attn";
  return "stamp-muted";
}

function Gauge({
  value,
  targetOk,
  label,
}: {
  value: number;
  targetOk: boolean;
  label?: string;
}): React.ReactElement {
  const clamped = Math.max(0, Math.min(100, value));
  const cx = 80;
  const cy = 86;
  const r = 60;
  const arcLen = Math.PI * r;
  const dash = (clamped / 100) * arcLen;
  const angle = Math.PI - (clamped / 100) * Math.PI;
  const endX = cx + Math.cos(angle) * r;
  const endY = cy - Math.sin(angle) * r;
  const ticks = Array.from({ length: 11 });
  return (
    <svg
      viewBox="0 0 160 104"
      className="h-auto w-[164px] shrink-0"
      role="img"
      aria-label={label ?? `Completion rate ${clamped.toFixed(1)} percent`}
    >
      {ticks.map((_, i) => {
        const a = Math.PI - (i / 10) * Math.PI;
        const major = i % 5 === 0;
        const r1 = r + 8;
        const r2 = r + (major ? 15 : 12);
        return (
          <line
            key={i}
            x1={cx + Math.cos(a) * r1}
            y1={cy - Math.sin(a) * r1}
            x2={cx + Math.cos(a) * r2}
            y2={cy - Math.sin(a) * r2}
            stroke="var(--line-strong)"
            strokeWidth={major ? 1.5 : 1}
            strokeLinecap="round"
          />
        );
      })}
      <path
        d={`M ${cx - r} ${cy} A ${r} ${r} 0 0 1 ${cx + r} ${cy}`}
        fill="none"
        stroke="var(--surface-inset)"
        strokeWidth="10"
        strokeLinecap="round"
      />
      <path
        d={`M ${cx - r} ${cy} A ${r} ${r} 0 0 1 ${cx + r} ${cy}`}
        fill="none"
        stroke={targetOk ? "var(--ok)" : "var(--amber-brand)"}
        strokeWidth="10"
        strokeLinecap="round"
        strokeDasharray={`${dash} ${arcLen}`}
        className="transition-[stroke-dasharray] duration-700 ease-[var(--ease-out)]"
      />
      {clamped > 0.5 ? (
        <circle cx={endX} cy={endY} r="4" fill="var(--surface)" stroke={targetOk ? "var(--ok)" : "var(--amber-brand)"} strokeWidth="2.5" />
      ) : null}
      <text
        x={cx}
        y={cy - 8}
        textAnchor="middle"
        className="fill-[var(--ink)] font-serif text-[34px] tabular-nums"
      >
        {Math.round(clamped)}%
      </text>
    </svg>
  );
}

function MetricPlate({
  label,
  value,
  hint,
  onClick,
  tone,
  testId,
}: {
  label: string;
  value: React.ReactNode;
  hint: React.ReactNode;
  onClick?: () => void;
  tone?: "danger";
  testId?: string;
}): React.ReactElement {
  const cls = cn(
    "plate flex min-w-0 flex-col justify-between gap-2 p-4 text-left",
    tone === "danger" && "plate-danger",
    onClick && "plate-interactive",
  );
  const body = (
    <>
      <span className={cn("eyebrow", tone === "danger" && "text-danger")}>{label}</span>
      <span
        className={cn(
          "font-serif text-[34px] leading-[0.86] tabular-nums",
          tone === "danger" ? "text-danger" : "text-ink",
        )}
      >
        {value}
      </span>
      <span className="flex items-center gap-1 text-[11.5px] leading-snug text-ink-subtle">{hint}</span>
    </>
  );
  if (onClick) {
    return (
      <button type="button" onClick={onClick} data-testid={testId} className={cls}>
        {body}
      </button>
    );
  }
  return (
    <div data-testid={testId} className={cls}>
      {body}
    </div>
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
    <ul className="flex flex-col gap-4">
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
        const dotClass =
          tone === "negative"
            ? "bg-danger"
            : tone === "severity" && r.key === "error"
              ? "bg-danger"
              : tone === "severity" && r.key === "warning"
                ? "bg-amber-brand"
                : "bg-ok";
        return (
          <li key={r.key} className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-3 text-[13px]">
              <span className="flex min-w-0 items-center gap-2">
                <span className={cn("size-2 shrink-0 rounded-[2px]", dotClass)} aria-hidden="true" />
                <span className="truncate font-medium text-ink">{r.label}</span>
              </span>
              <span className="shrink-0 font-mono text-[11px] tabular-nums text-ink-muted">
                <span className="text-ink">
                  {tone === "negative" ? `${r.negativeVotes}` : `${r.implemented}/${r.sent}`}
                </span>{" "}
                <span className="text-ink-subtle">({Math.round(r.rate)}%)</span>
              </span>
            </div>
            <div className="tick-track relative h-2.5 w-full overflow-hidden rounded-[4px] bg-surface-inset" aria-hidden="true">
              <div
                className="absolute inset-y-0 left-0 rounded-[4px] bg-[var(--seg-done)]/30"
                style={{ width: `${barW}%` }}
              />
              <div
                className={cn("absolute inset-y-0 left-0 rounded-[4px]", fillClass)}
                style={{ width: `${tone === "negative" ? Math.min(100, r.rate) : implW}%` }}
              />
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

function smoothPath(pts: Array<{ x: number; y: number }>): string {
  const first = pts[0];
  if (!first) return "";
  if (pts.length === 1) return `M ${first.x} ${first.y}`;
  let d = `M ${first.x.toFixed(1)} ${first.y.toFixed(1)}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p1 = pts[i];
    const p2 = pts[i + 1];
    if (!p1 || !p2) continue;
    const p0 = pts[i - 1] ?? p1;
    const p3 = pts[i + 2] ?? p2;
    const c1x = p1.x + (p2.x - p0.x) / 6;
    const c1y = p1.y + (p2.y - p0.y) / 6;
    const c2x = p2.x - (p3.x - p1.x) / 6;
    const c2y = p2.y - (p3.y - p1.y) / 6;
    d += ` C ${c1x.toFixed(1)} ${c1y.toFixed(1)}, ${c2x.toFixed(1)} ${c2y.toFixed(1)}, ${p2.x.toFixed(1)} ${p2.y.toFixed(1)}`;
  }
  return d;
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

  const W = 840;
  const H = 248;
  const padL = 54;
  const padR = 22;
  const padT = 20;
  const padB = 36;
  const chartW = W - padL - padR;
  const chartH = H - padT - padB;
  const baseY = padT + chartH;

  const step = chartW / Math.max(1, points.length);
  const barW = Math.max(8, Math.min(22, step * 0.32));
  const ticks = [0, 0.25, 0.5, 0.75, 1];
  const accent =
    metric === "rate" ? "var(--ok)" : metric === "usd" ? "var(--amber-brand)" : "var(--river)";

  function fmtTick(v: number): string {
    if (metric === "rate") return `${Math.round(v)}%`;
    if (metric === "usd") return v < 0.1 && v > 0 ? `$${v.toFixed(2)}` : `$${v.toFixed(v >= 10 ? 0 : 1)}`;
    if (metric === "tokens") return fmtTokens(Math.round(v));
    return String(Math.round(v));
  }

  const coords = points.map((p, idx) => ({
    x: padL + idx * step + step / 2,
    y: baseY - (Math.max(0, p.value) / maxVal) * chartH,
  }));
  const line = smoothPath(coords);
  const firstCoord = coords[0];
  const lastCoord = coords[coords.length - 1];
  const area =
    firstCoord && lastCoord
      ? `${line} L ${lastCoord.x.toFixed(1)} ${baseY} L ${firstCoord.x.toFixed(1)} ${baseY} Z`
      : "";

  const activeIdx = selectedIdx !== null && points[selectedIdx] ? selectedIdx : points.length - 1;
  const active = coords[activeIdx];
  const labelEvery = Math.max(1, Math.ceil(points.length / 7));

  return (
    <div className="flex flex-col gap-2">
      <div
        className="overflow-x-auto pb-1 focus-visible:outline-none"
        tabIndex={0}
        role="region"
        aria-label={`Daily ${metric} chart. Use left and right arrow keys to inspect a day.`}
        onKeyDown={(e) => {
          if (e.key === "ArrowRight") {
            e.preventDefault();
            onSelect(Math.min(points.length - 1, activeIdx + 1));
          } else if (e.key === "ArrowLeft") {
            e.preventDefault();
            onSelect(Math.max(0, activeIdx - 1));
          }
        }}
      >
        <svg viewBox={`0 0 ${W} ${H}`} className="h-[248px] w-full min-w-[560px]" aria-hidden="true">
          <defs>
            <linearGradient id="trend-area" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={accent} stopOpacity="0.24" />
              <stop offset="100%" stopColor={accent} stopOpacity="0" />
            </linearGradient>
          </defs>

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
                  strokeDasharray={t === 0 ? undefined : "3 5"}
                  strokeWidth="1"
                />
                <text
                  x={padL - 10}
                  y={y + 3.5}
                  textAnchor="end"
                  className="fill-[var(--ink-subtle)] font-mono text-[10px] tabular-nums"
                >
                  {fmtTick(t * maxVal)}
                </text>
              </g>
            );
          })}

          {/* Quiet bars behind the curve */}
          {points.map((p, idx) => {
            const cx = padL + idx * step + step / 2;
            const h = Math.max(p.value > 0 ? 3 : 0, (Math.max(0, p.value) / maxVal) * chartH);
            const isActive = idx === activeIdx;
            return (
              <g key={p.day}>
                <rect
                  x={cx - barW / 2}
                  y={baseY - h}
                  width={barW}
                  height={h}
                  rx="4"
                  fill={isActive ? accent : "var(--seg-done)"}
                  opacity={isActive ? 0.34 : 0.22}
                />
              </g>
            );
          })}

          {/* Area + curve */}
          {coords.length > 1 ? (
            <>
              <path d={area} fill="url(#trend-area)" />
              <path d={line} fill="none" stroke={accent} strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" />
            </>
          ) : null}

          {/* Active crosshair */}
          {active ? (
            <line
              x1={active.x}
              y1={padT}
              x2={active.x}
              y2={baseY}
              stroke="var(--ink-subtle)"
              strokeWidth="1"
              strokeDasharray="3 4"
              opacity="0.75"
            />
          ) : null}

          {/* Points */}
          {coords.map((c, idx) => {
            const isActive = idx === activeIdx;
            const day = points[idx]?.day ?? String(idx);
            return (
              <g key={`dot-${day}`}>
                <circle
                  cx={c.x}
                  cy={c.y}
                  r={isActive ? 5 : 2.8}
                  fill={isActive ? "var(--surface)" : "var(--surface)"}
                  stroke={accent}
                  strokeWidth={isActive ? 2.6 : 1.6}
                />
                {isActive ? (
                  <circle cx={c.x} cy={c.y} r="11" fill={accent} opacity="0.14" />
                ) : null}
              </g>
            );
          })}

          {/* Hit targets + x labels */}
          {points.map((p, idx) => {
            const cx = padL + idx * step + step / 2;
            const isActive = idx === activeIdx;
            const showLabel = idx % labelEvery === 0 || idx === points.length - 1 || isActive;
            return (
              <g key={`hit-${p.day}`} className="cursor-pointer" onMouseEnter={() => onSelect(idx)} onClick={() => onSelect(idx)}>
                <rect x={padL + idx * step} y={padT} width={step} height={chartH + padB} fill="transparent" />
                {showLabel ? (
                  <text
                    x={cx}
                    y={H - 12}
                    textAnchor="middle"
                    className={cn(
                      "font-mono text-[10px] tabular-nums",
                      isActive ? "fill-[var(--ink)] font-semibold" : "fill-[var(--ink-subtle)]",
                    )}
                  >
                    {p.day.slice(5)}
                  </text>
                ) : null}
              </g>
            );
          })}
        </svg>
      </div>
      <div className="sr-only">
        <table>
          <caption>Daily {metric} metrics</caption>
          <thead>
            <tr>
              <th>Day</th>
              <th>Value</th>
              <th>Detail</th>
            </tr>
          </thead>
          <tbody>
            {points.map((p) => (
              <tr key={p.day}>
                <td>{p.day}</td>
                <td>{p.label}</td>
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
  const maxHotspot = Math.max(1, ...hotspots.map((h) => h.findings));
  const trendTitle =
    trendMetric === "rate"
      ? "Implementation rate over time"
      : trendMetric === "runs"
        ? "Review volume over time"
        : trendMetric === "usd"
          ? "Spend over time"
          : "Token usage over time";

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
            <Segmented
              label="Dashboard timeframe"
              value={days}
              onChange={(v) => {
                setDays(v);
                setSelectedDayIdx(null);
              }}
              options={[
                { value: "7", label: "7d" },
                { value: "15", label: "15d" },
                { value: "30", label: "30d" },
                { value: "90", label: "90d" },
              ]}
            />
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
            <Skeleton className="h-52 w-full" />
            <Skeleton className="h-72 w-full" />
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {/* Hero gauge + 4 metric plates */}
            <section className="grid gap-3 lg:grid-cols-12" aria-label="Review KPIs">
              <div className="plate flex min-w-0 flex-col justify-between gap-4 p-5 lg:col-span-5">
                <div className="flex items-start justify-between gap-3">
                  <div>
                    <span className="eyebrow">Implementation rate</span>
                    <p className="mt-1.5 text-[12.5px] text-ink-subtle">
                      Findings fixed after review, last {days} days
                    </p>
                  </div>
                  <span className="stamp stamp-neutral">window {days}d</span>
                </div>
                <div className="flex flex-wrap items-end justify-between gap-4">
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <span className="font-serif text-[58px] leading-[0.8] tracking-[-0.015em] tabular-nums text-ink">
                      {suggestionsSent > 0 ? `${implRate.toFixed(1)}%` : "-"}
                    </span>
                    <span className="font-mono text-[11px] tabular-nums text-ink-subtle">
                      {suggestionsImplemented} of {suggestionsSent} findings fixed
                    </span>
                  </div>
                  <Gauge
                    value={suggestionsSent > 0 ? implRate : 0}
                    targetOk={implRate >= 60}
                    label={`Implementation rate ${implRate.toFixed(1)} percent`}
                  />
                </div>
              </div>

              <div className="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2 lg:col-span-7">
                <MetricPlate
                  label="Suggestions sent"
                  value={suggestionsSent}
                  hint={<span className="tabular-nums">in last {days} days</span>}
                />
                <MetricPlate
                  label="PRs processed"
                  value={prsProcessed}
                  hint={
                    <span className="tabular-nums">
                      {prevPrsProcessed > 0
                        ? `${prevPrsProcessed} previous period`
                        : health
                          ? `${health.completionRate.toFixed(1)}% completed`
                          : "no previous period"}
                    </span>
                  }
                />
                <MetricPlate
                  label="Negative feedback rate"
                  value={typeof negativeVoteRate === "number" ? `${negativeVoteRate.toFixed(1)}%` : "-"}
                  hint={
                    <span className="tabular-nums">
                      {negativeVotes > 0 ? `${negativeVotes} dismissed findings` : "no negative feedback"}
                    </span>
                  }
                />
                <MetricPlate
                  label="Critical not addressed"
                  value={criticalUnaddressed}
                  hint={
                    <>
                      Inspect merged debt <ArrowRight className="size-3" aria-hidden="true" />
                    </>
                  }
                  tone="danger"
                  onClick={() => onTabChange("debt")}
                />
              </div>
            </section>

            {/* Full-width interactive trend chart */}
            <section className="panel overflow-hidden" data-testid="stats-daily-chart">
              <div className="flex flex-wrap items-start justify-between gap-3 border-b border-line px-5 py-4">
                <div>
                  <span className="eyebrow">Daily signal</span>
                  <h2 className="mt-1 font-serif text-[25px] leading-none text-ink">{trendTitle}</h2>
                  <p className="mt-1.5 text-[12px] text-ink-subtle">
                    Hover, click, or use the arrow keys on the chart to inspect exact daily metrics.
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
                <div className="px-4 pt-4 sm:px-5">
                  <div className="bento-well flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 px-3.5 py-2.5">
                    <div className="flex items-baseline gap-3">
                      <span className="font-mono text-[11px] tabular-nums text-ink-subtle">{activeTrendPoint.day}</span>
                      <span className="font-serif text-[26px] leading-none tabular-nums text-ink">{activeTrendPoint.label}</span>
                    </div>
                    <span className="font-mono text-[11px] tabular-nums text-ink-muted">{activeTrendPoint.detail}</span>
                  </div>
                </div>
              ) : null}

              <div className="px-2 pb-3 pt-2 sm:px-4">
                <DashboardTrendChart
                  points={trendPoints}
                  metric={trendMetric}
                  selectedIdx={selectedDayIdx}
                  onSelect={setSelectedDayIdx}
                />
              </div>
            </section>

            {/* Category & Severity breakdown */}
            <div className="grid gap-4 lg:grid-cols-2">
              <section className="panel p-5">
                <div className="mb-4 flex items-start justify-between gap-3">
                  <div>
                    <h2 className="font-serif text-[23px] leading-none text-ink">Fixed by category</h2>
                    <p className="mt-1.5 text-[12px] text-ink-subtle">Sent vs fixed findings across review scopes.</p>
                  </div>
                  <span className="stamp stamp-neutral">scopes</span>
                </div>
                <RateBars rows={byCategory} />
              </section>

              <section className="panel p-5">
                <div className="mb-4 flex items-start justify-between gap-3">
                  <div>
                    <h2 className="font-serif text-[23px] leading-none text-ink">Fixed by severity</h2>
                    <p className="mt-1.5 text-[12px] text-ink-subtle">Expected descending gradient: error &gt; warning &gt; info.</p>
                  </div>
                  <span className="stamp stamp-neutral">severity</span>
                </div>
                <RateBars rows={bySeverity} tone="severity" />
              </section>
            </div>

            {/* Custom rules & Negative feedback */}
            <div className="grid gap-4 lg:grid-cols-2">
              <section className="panel p-5">
                <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h2 className="font-serif text-[23px] leading-none text-ink">Custom rules &amp; learning</h2>
                    <p className="mt-1.5 text-[12px] text-ink-subtle">
                      {cockpit?.learningStatus.enabled
                        ? `Weekly learning active (${cockpit.learningStatus.windowDays}d window, ${cockpit.learningStatus.draftedCount} drafted).`
                        : "Track rule signal and pause noisy rules automatically."}
                    </p>
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => onOpenSettings("review")}>
                    Manage <ChevronRight className="size-3.5" aria-hidden="true" />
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
                        <li key={s.ruleKey} className="flex flex-wrap items-center justify-between gap-2 py-3">
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono text-[12px] font-medium text-ink">{s.ruleKey}</span>
                              {s.suggestedPause ? <span className="stamp stamp-attn">noisy</span> : null}
                            </div>
                            <p className="mt-1 font-mono text-[10.5px] tabular-nums text-ink-subtle">
                              {s.fixedCount}/{s.totalFindings} fixed ({pct}%) / {s.dismissedCount} dismissed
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
                  <p className="mt-2 border-t border-line pt-2.5 text-[12px] text-warn">
                    {noisyCount} rule{noisyCount === 1 ? " is" : "s are"} flagged for low fix rate.
                  </p>
                ) : null}
              </section>

              <section className="panel p-5">
                <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h2 className="font-serif text-[23px] leading-none text-ink">Negative feedback</h2>
                    <p className="mt-1.5 text-[12px] text-ink-subtle">Where reviewers dismissed DiffOtter suggestions.</p>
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
                  <div className="bento-well px-4 py-6 text-center text-[13px] tabular-nums text-ink-muted">
                    {negativeVotes} dismissed findings recorded ({typeof negativeVoteRate === "number" ? `${negativeVoteRate.toFixed(1)}%` : "-"} of suggestions).
                  </div>
                )}
              </section>
            </div>

            {/* Spend pulse strip */}
            <div className="panel flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-5 py-4">
              <div className="flex flex-wrap items-center gap-x-6 gap-y-2 tabular-nums">
                <div className="flex flex-col gap-1">
                  <span className="eyebrow">Period spend</span>
                  <span className="font-serif text-[26px] leading-none text-ink">
                    {usage ? fmtUSD(usage.totalCostUsd) : "-"}
                  </span>
                </div>
                {totalBudget > 0 ? (
                  <div className="flex flex-col gap-1">
                    <span className="eyebrow">Monthly cap</span>
                    <span className="font-mono text-[12px] text-ink-muted">{fmtUSD(totalBudget)}</span>
                  </div>
                ) : null}
                {usage ? (
                  <div className="flex flex-col gap-1">
                    <span className="eyebrow">Calls</span>
                    <span className="font-mono text-[12px] text-ink-muted">{usage.totalCalls}</span>
                  </div>
                ) : null}
              </div>
              <Button variant="outline" size="sm" onClick={() => onTabChange("spend")}>
                Open spend &amp; tokens <ChevronRight className="size-3.5" aria-hidden="true" />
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
                <thead className="border-b border-line text-ink-subtle">
                  <tr>
                    <th className="px-5 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Pull request</th>
                    <th className="px-4 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Issue</th>
                    <th className="px-4 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Checks</th>
                    <th className="px-4 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Status</th>
                    <th className="px-4 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Summary</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {deliveredItems.map((item) => (
                    <tr key={`${item.snapshotId}-${item.issueKey}`} className="transition-colors hover:bg-surface-hover">
                      <td className="px-5 py-3.5 font-mono text-[12px]">
                        <button
                          type="button"
                          onClick={() => onOpenSnapshot?.(item.snapshotId, item.repository)}
                          className="cursor-pointer font-medium text-ink underline-offset-4 hover:underline"
                        >
                          {item.repository} #{item.pullNumber}
                        </button>
                      </td>
                      <td className="px-4 py-3.5 font-mono text-[11.5px] text-ink-muted">
                        {item.issueKey} <span className="text-ink-subtle">({item.provider})</span>
                      </td>
                      <td className="px-4 py-3.5 font-mono tabular-nums text-ink-muted">
                        {item.passed}/{item.checked}
                      </td>
                      <td className="px-4 py-3.5">
                        <span
                          className={cn(
                            "stamp capitalize",
                            item.status === "passed" || item.status === "met" ? "stamp-ok" : "stamp-attn",
                          )}
                        >
                          {item.status}
                        </span>
                      </td>
                      <td className="px-4 py-3.5 text-ink-muted">{item.summary}</td>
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
              <div key={m.label} className="plate flex flex-col justify-between gap-3 p-5">
                <div className="flex items-start justify-between gap-2">
                  <span className="eyebrow">{m.label}</span>
                </div>
                <div className="flex items-baseline gap-1.5 tabular-nums">
                  <span className="font-serif text-[38px] leading-[0.85] text-ink">{m.value}</span>
                  {m.unit ? <span className="font-mono text-[11px] text-ink-subtle">{m.unit}</span> : null}
                </div>
                <div>
                  <span className={cn("stamp", tierStampClass(m.tier))}>{m.tier}</span>
                </div>
              </div>
            ))}
          </section>

          <section className="panel p-5">
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div>
                <span className="eyebrow">Reliability</span>
                <h2 className="mt-1 font-serif text-[25px] leading-none text-ink">Review completion</h2>
                <p className="mt-2 flex items-center gap-1.5 text-[13px] text-ink-muted">
                  {health?.healthyTargetOk ? (
                    <CheckCircle2 className="size-4 text-ok" aria-hidden="true" />
                  ) : (
                    <AlertTriangle className="size-4 text-warn" aria-hidden="true" />
                  )}
                  {health
                    ? `${health.completed} of ${health.total} eligible runs finished (${health.healthyTargetOk ? "on >=95% target" : "below 95% target"}).`
                    : "No completion health data yet."}
                </p>
              </div>
              {health ? <Gauge value={health.completionRate} targetOk={health.healthyTargetOk} /> : null}
            </div>

            {health && health.total > 0 ? (
              <div className="mt-4 flex flex-col gap-4">
                <div className="tick-track flex h-2.5 w-full overflow-hidden rounded-[4px] bg-surface-inset" aria-hidden="true">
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
                      <li key={c.cause} className="flex items-start justify-between gap-3 py-3">
                        <div>
                          <p className="font-medium text-ink">{c.cause}</p>
                          <p className="mt-0.5 text-[12px] text-ink-subtle">{c.action}</p>
                        </div>
                        <span className="stamp stamp-neutral shrink-0 tabular-nums">{c.count}</span>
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
              <table className="w-full min-w-[640px] text-left text-[13px]">
                <thead className="border-b border-line text-ink-subtle">
                  <tr>
                    <th className="px-5 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">File</th>
                    <th className="px-4 py-3 font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Repository</th>
                    <th className="px-4 py-3 text-right font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Findings</th>
                    <th className="px-4 py-3 text-right font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Errors</th>
                    <th className="px-4 py-3 text-right font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Warnings</th>
                    <th className="px-4 py-3 text-right font-mono text-[10px] font-medium uppercase tracking-[0.1em]">Last seen</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line tabular-nums">
                  {hotspots.map((h) => (
                    <tr key={`${h.repository}-${h.path}`} className="transition-colors hover:bg-surface-hover">
                      <td className="px-5 py-3.5">
                        <div className="font-mono text-[12px] font-medium text-ink">{h.path}</div>
                        <div className="mt-1.5 h-1.5 w-32 overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
                          <span
                            className="block h-full rounded-full bg-danger"
                            style={{ width: `${Math.max(6, (h.findings / maxHotspot) * 100)}%` }}
                          />
                        </div>
                      </td>
                      <td className="px-4 py-3.5 font-mono text-[11.5px] text-ink-muted">{h.repository}</td>
                      <td className="px-4 py-3.5 text-right font-serif text-[22px] leading-none text-ink">{h.findings}</td>
                      <td className="px-4 py-3.5 text-right font-mono text-danger">{h.errors}</td>
                      <td className="px-4 py-3.5 text-right font-mono text-amber-ink">{h.warnings}</td>
                      <td className="px-4 py-3.5 text-right font-mono text-[11px] text-ink-subtle">{formatRelativeTime(h.lastSeenAt)}</td>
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
                  <li
                    key={item.id}
                    className="relative flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 transition-colors hover:bg-surface-hover"
                  >
                    <span
                      aria-hidden="true"
                      className={cn(
                        "absolute inset-y-2 left-0 w-[3px] rounded-r-full",
                        item.severity === "error" ? "bg-danger" : item.severity === "warning" ? "bg-amber-brand" : "bg-line-strong",
                      )}
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span
                          className={cn(
                            "stamp",
                            item.severity === "error"
                              ? "stamp-danger"
                              : item.severity === "warning"
                                ? "stamp-attn"
                                : "stamp-neutral",
                          )}
                        >
                          {item.severity}
                        </span>
                        <span className="text-[13.5px] font-medium text-ink">{item.title}</span>
                      </div>
                      <p className="mt-1 font-mono text-[11px] text-ink-subtle">
                        {item.repository} #{item.pullNumber} / {item.path} ({item.category})
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-3 font-mono text-[11px] text-ink-subtle">
                      <span>{formatRelativeTime(item.createdAt)}</span>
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
              <summary className="flex cursor-pointer items-center justify-between px-5 py-4 font-serif text-[22px] leading-none text-ink transition-colors hover:bg-surface-hover">
                <span>Historical review digest</span>
                <ChevronRight className="size-4 text-ink-subtle transition-transform group-open:rotate-90" aria-hidden="true" />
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
