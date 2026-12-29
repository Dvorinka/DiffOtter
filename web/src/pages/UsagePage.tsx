import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Download, RefreshCw } from "lucide-react";
import {
  api,
  ApiProblemError,
  type ProviderModelRecord,
  type ProviderRecord,
  type UsageBreakdownRow,
  type UsageDailyBucket,
  type UsageSummary,
} from "@/api/client";
import { EmptyState, PageHead, PanelHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, Skeleton } from "@/components/ui/primitives";
import { Tooltip } from "@/components/ui/tooltip";
import { formatProviderLatency, formatProviderPercent } from "@/lib/providerDisplay";
import { cn } from "@/lib/utils";

interface UsagePageProps {
  workspace: string;
  projectFilter?: string;
  headingLevel?: 1 | 2;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate?: boolean;
}

type BreakdownTab = "model" | "provider" | "project" | "pr" | "step";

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

function DailyStackedChart({
  daily,
  metric,
}: {
  daily: UsageDailyBucket[];
  metric: "tokens" | "usd";
}): React.ReactElement {
  const maxVal = useMemo(() => {
    let m = 0;
    for (const d of daily) {
      const v =
        metric === "usd"
          ? d.costUsd
          : d.inputTokens + d.cachedTokens + d.outputTokens + d.reasoningTokens;
      if (v > m) m = v;
    }
    return m > 0 ? m : 1;
  }, [daily, metric]);

  const width = Math.max(460, daily.length * 40 + 68);
  const height = 196;
  const chartTop = 18;
  const chartBottom = 160;
  const chartH = chartBottom - chartTop;
  const padL = 52;
  const barW = 22;
  const ticks = [0, 0.25, 0.5, 0.75, 1];

  return (
    <div className="overflow-x-auto pb-1" tabIndex={0} role="region" aria-label="Daily usage chart">
      <svg
        viewBox={`0 0 ${width} ${height}`}
        className="h-[196px] w-full min-w-[460px]"
        role="img"
        aria-label={`Daily ${metric === "usd" ? "spend in USD" : "token usage"} bar chart`}
      >
        {ticks.map((t) => {
          const y = chartBottom - t * chartH;
          const val = t * maxVal;
          const lbl =
            metric === "usd"
              ? val === 0
                ? "$0"
                : val < 0.1
                  ? `$${val.toFixed(2)}`
                  : `$${val.toFixed(val >= 10 ? 0 : 1)}`
              : fmtTokens(Math.round(val));
          return (
            <g key={t}>
              <line
                x1={padL}
                y1={y}
                x2={width - 16}
                y2={y}
                stroke={t === 0 ? "var(--line-strong)" : "var(--line)"}
                strokeDasharray={t === 0 ? undefined : "4 4"}
                strokeWidth="1"
              />
              <text
                x={padL - 8}
                y={y + 4}
                textAnchor="end"
                className="fill-[var(--ink-subtle)] font-mono text-[10px] tabular-nums"
              >
                {lbl}
              </text>
            </g>
          );
        })}
        {daily.map((d, idx) => {
          const x = padL + 10 + idx * 40;
          if (metric === "usd") {
            const h = Math.max(d.costUsd > 0 ? 3 : 0, (d.costUsd / maxVal) * chartH);
            return (
              <g key={d.day}>
                <rect x={x} y={chartBottom - h} width={barW} height={h} rx="4" fill="var(--ink)" />
                <text
                  x={x + barW / 2}
                  y={height - 12}
                  textAnchor="middle"
                  className="fill-[var(--ink-subtle)] font-mono text-[10px]"
                >
                  {d.day.slice(5)}
                </text>
              </g>
            );
          }
          const scale = chartH / maxVal;
          const hIn = d.inputTokens * scale;
          const hCache = d.cachedTokens * scale;
          const hOut = d.outputTokens * scale;
          const hReason = d.reasoningTokens * scale;
          let y = chartBottom;
          const yIn = (y -= hIn);
          const yCache = (y -= hCache);
          const yOut = (y -= hOut);
          const yReason = (y -= hReason);
          return (
            <g key={d.day}>
              {hIn > 0 ? <rect x={x} y={yIn} width={barW} height={Math.max(1.5, hIn)} rx="2" fill="var(--ink)" /> : null}
              {hCache > 0 ? (
                <rect x={x} y={yCache} width={barW} height={Math.max(1.5, hCache)} fill="var(--ok)" />
              ) : null}
              {hOut > 0 ? (
                <rect x={x} y={yOut} width={barW} height={Math.max(1.5, hOut)} fill="var(--seg-done)" />
              ) : null}
              {hReason > 0 ? (
                <rect x={x} y={yReason} width={barW} height={Math.max(1.5, hReason)} rx="2" fill="var(--amber-brand)" />
              ) : null}
              <text
                x={x + barW / 2}
                y={height - 12}
                textAnchor="middle"
                className="fill-[var(--ink-subtle)] font-mono text-[10px]"
              >
                {d.day.slice(5)}
              </text>
            </g>
          );
        })}
      </svg>
      {metric === "tokens" ? (
        <div className="mt-2 flex flex-wrap items-center gap-4 text-[12px] text-ink-subtle">
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-[2px] bg-ink" /> Input
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-[2px] bg-ok" /> Cached
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-[2px] bg-[var(--seg-done)]" /> Output
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-[2px] bg-amber-brand" /> Reasoning
          </span>
        </div>
      ) : null}
    </div>
  );
}

function BreakdownTable({ rows, label }: { rows: UsageBreakdownRow[]; label: string }): React.ReactElement {
  if (rows.length === 0) {
    return <p className="py-6 text-center text-[13px] text-ink-subtle">No recorded calls in this range.</p>;
  }
  return (
    <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Usage breakdown table">
      <table className="w-full text-left text-[13px]">
        <thead>
          <tr className="border-b border-line text-[12px] font-medium text-ink-subtle">
            <th className="py-2.5 pr-3 font-medium">{label}</th>
            <th className="px-2 py-2.5 text-right font-medium">Calls</th>
            <th className="px-2 py-2.5 text-right font-medium">Failed</th>
            <th className="px-2 py-2.5 text-right font-medium">Avg latency</th>
            <th className="px-2 py-2.5 text-right font-medium">Input</th>
            <th className="px-2 py-2.5 text-right font-medium">Cached</th>
            <th className="px-2 py-2.5 text-right font-medium">Output</th>
            <th className="py-2.5 pl-2 text-right font-medium">Spend</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line">
          {rows.map((r) => (
            <tr key={r.key} className="hover:bg-surface-hover/70">
              <td className="py-2.5 pr-3 font-mono text-[12px] text-ink">
                {r.key}
                {r.unknownPriceCalls > 0 ? (
                  <span className="ml-2 rounded border border-warn-border bg-warn-soft px-1.5 py-0.5 font-sans text-[11px] font-medium text-warn">
                    {r.unknownPriceCalls} unpriced
                  </span>
                ) : null}
              </td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{r.calls}</td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-subtle">{r.failedCalls}</td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{formatProviderLatency(r.avgLatencyMs)}</td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{fmtTokens(r.inputTokens)}</td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{fmtTokens(r.cachedTokens)}</td>
              <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{fmtTokens(r.outputTokens)}</td>
              <td className="py-2.5 pl-2 text-right font-mono text-[12px] tabular-nums text-ink">
                {r.unknownPriceCalls === r.calls && r.costUsd === 0 ? "unknown" : fmtUSD(r.costUsd)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function UsagePage({
  workspace,
  projectFilter = "",
  headingLevel = 1,
  onNotify,
  canOperate = true,
}: UsagePageProps): React.ReactElement {
  const [summary, setSummary] = useState<UsageSummary | null>(null);
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [metric, setMetric] = useState<"tokens" | "usd">("tokens");
  const [tab, setTab] = useState<BreakdownTab>("model");
  const [providerModels, setProviderModels] = useState<Record<string, ProviderModelRecord[]>>({});
  const [legacyActive, setLegacyActive] = useState(false);
  const [priceDraft, setPriceDraft] = useState<Record<string, { inPrice: string; outPrice: string }>>({});
  const [savingModel, setSavingModel] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [sum, provs] = await Promise.all([
        api.getUsageSummary({ workspace, project: projectFilter || undefined }),
        api.listProviders(workspace).catch(() => null),
      ]);
      setSummary(sum);
      const providerList = provs?.providers ?? [];
      setProviders(providerList);
      setLegacyActive(Boolean(provs?.legacy?.configured && provs?.activeSource === "environment"));
      const loaded = await Promise.all(
        providerList.map((p) =>
          api
            .listProviderModels(p.id)
            .then((res) => [p.id, res.models] as const)
            .catch(() => [p.id, [] as ProviderModelRecord[]] as const),
        ),
      );
      setProviderModels(Object.fromEntries(loaded));
    } catch (err) {
      setError(err instanceof ApiProblemError ? err.detail : err instanceof Error ? err.message : "Failed to load usage");
    } finally {
      setLoading(false);
    }
  }, [workspace, projectFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  const unpricedModels = useMemo(
    () => (summary?.byModel ?? []).filter((m) => m.unknownPriceCalls > 0),
    [summary],
  );

  async function saveModelPrice(modelId: string) {
    const provider =
      providers.find((p) => (providerModels[p.id] ?? []).some((m) => m.modelId === modelId)) ?? providers[0];
    if (!provider) {
      onNotify("Import or add a managed provider first before setting model pricing.", "error");
      return;
    }
    const draft = priceDraft[modelId];
    const inVal = Number(draft?.inPrice ?? "0");
    const outVal = Number(draft?.outPrice ?? "0");
    if (Number.isNaN(inVal) || Number.isNaN(outVal) || inVal < 0 || outVal < 0) {
      onNotify("Prices must be zero or positive numbers.", "error");
      return;
    }
    setSavingModel(modelId);
    try {
      await api.updateModelPrice(provider.id, modelId, {
        inputPricePer1m: inVal,
        outputPricePer1m: outVal,
      });
      onNotify(`Saved pricing for ${modelId}.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save price", "error");
    } finally {
      setSavingModel("");
    }
  }

  function exportJSON() {
    if (!summary) return;
    const blob = new Blob([JSON.stringify(summary, null, 2)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `diffotter-usage-${summary.from}-${summary.to}.json`;
    a.click();
    URL.revokeObjectURL(url);
  }

  function exportCSV() {
    if (!summary) return;
    const rows = [
      "day,calls,inputTokens,cachedTokens,outputTokens,reasoningTokens,costUsd",
      ...summary.daily.map(
        (d) => `${d.day},${d.calls},${d.inputTokens},${d.cachedTokens},${d.outputTokens},${d.reasoningTokens},${d.costUsd.toFixed(6)}`,
      ),
    ];
    const blob = new Blob([rows.join("\n") + "\n"], { type: "text/csv" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `diffotter-usage-${summary.from}-${summary.to}.csv`;
    a.click();
    URL.revokeObjectURL(url);
  }

  const budgetPct = Math.min(100, Math.round(summary?.budgetPercentUsed ?? 0));
  const budgetOver = (summary?.budgetPercentUsed ?? 0) >= 100;
  const budgetWarn = (summary?.budgetPercentUsed ?? 0) >= 80 && !budgetOver;

  return (
    <div className="flex flex-col gap-5" data-testid="usage-page">
      <PageHead
        level={headingLevel}
        title={headingLevel === 2 ? "Spend & token breakdown" : "Usage"}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Tooltip content="Export daily usage CSV">
              <Button variant="outline" size="sm" onClick={exportCSV} disabled={!summary}>
                <Download className="size-3.5" /> CSV
              </Button>
            </Tooltip>
            <Button variant="outline" size="sm" onClick={exportJSON} disabled={!summary}>
              <Download className="size-3.5" /> JSON
            </Button>
            <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
            </Button>
          </div>
        }
      >
        {summary
          ? `Tokens, cache savings, and spend from ${summary.from} to ${summary.to}${projectFilter ? ` for ${projectFilter}` : ""}. Unknown prices are never shown as zero.`
          : "Every provider call, cached token, and dollar spent."}
      </PageHead>

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {loading && !summary ? (
        <div className="flex flex-col gap-4">
          <Skeleton className="h-24 w-full" />
          <Skeleton className="h-56 w-full" />
        </div>
      ) : summary ? (
        <>
          <section className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
            <div className="plate flex flex-col justify-between gap-2 p-4">
              <p className="eyebrow">This period</p>
              <p className="text-[28px] font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink" data-testid="usage-total-spend">
                {fmtUSD(summary.totalCostUsd)}
              </p>
              <p className="font-mono text-[10.5px] tabular-nums text-ink-subtle">{summary.totalCalls} calls</p>
            </div>
            <div className="plate flex flex-col justify-between gap-2 p-4">
              <p className="eyebrow">Projected 30d</p>
              <p className="text-[28px] font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink">
                {fmtUSD(summary.projectedMonthUsd)}
              </p>
              <p className="text-[11.5px] text-ink-subtle">At current pace</p>
            </div>
            <div className="plate flex flex-col justify-between gap-2 p-4">
              <p className="eyebrow">Avg per PR</p>
              <p className="text-[28px] font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink">
                {fmtUSD(summary.avgCostPerPrUsd)}
              </p>
              <p className="text-[11.5px] text-ink-subtle">{summary.expensivePrs.length} PRs tracked</p>
            </div>
            <div className="plate flex flex-col justify-between gap-2 p-4">
              <p className="eyebrow">Cache hit rate</p>
              <p className="text-[28px] font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink">
                {summary.cacheHitRate.toFixed(1)}%
              </p>
              <p className="text-[11.5px] text-ink-subtle">{fmtTokens(summary.totalCachedTokens)} cached</p>
            </div>
            <div className={cn("plate flex flex-col justify-between gap-2 p-4", budgetOver && "plate-danger")}>
              <p className="eyebrow">Monthly budget</p>
              <p className="text-[28px] font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink">
                {summary.budgetLimitUsd ? fmtUSD(summary.budgetLimitUsd) : "No cap"}
              </p>
              {summary.budgetLimitUsd ? (
                <div className="mt-1 flex flex-col gap-1.5">
                  <div className="h-2 w-full overflow-hidden rounded-full bg-surface-inset">
                    <div
                      className={cn(
                        "h-full rounded-full transition-all",
                        budgetOver ? "bg-danger" : budgetWarn ? "bg-amber-brand" : "bg-ok",
                      )}
                      style={{ width: `${budgetPct}%` }}
                    />
                  </div>
                  <span className="font-mono text-[10.5px] tabular-nums text-ink-subtle">
                    {summary.budgetPercentUsed.toFixed(1)}% used
                  </span>
                </div>
              ) : (
                <p className="text-[11.5px] text-ink-subtle">Set a cap in Settings</p>
              )}
            </div>
          </section>

          <section
            className="panel flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3 text-[12.5px] text-ink-muted"
            data-testid="usage-reliability-strip"
            aria-label="Reliability and token totals"
          >
            <span className="inline-flex items-center gap-1.5">
              <strong className="font-semibold tabular-nums text-ink">{summary.totalCalls}</strong> calls
            </span>
            <span className="inline-flex items-center gap-1.5">
              <strong className="font-semibold tabular-nums text-ink">{formatProviderPercent(summary.successRate)}</strong> success rate
              <span className="text-ink-subtle">({summary.failedCalls} failed)</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <strong className="font-semibold tabular-nums text-ink">{formatProviderLatency(summary.avgLatencyMs)}</strong> avg latency
            </span>
            <span className="inline-flex items-center gap-1.5">
              <strong className="font-semibold tabular-nums text-ink">{fmtTokens(summary.totalTokens)}</strong> tokens
              <span className="text-ink-subtle">({fmtTokens(summary.totalReasoningTokens)} reasoning)</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <strong className="font-semibold tabular-nums text-ink">{summary.costKnownCalls}</strong> priced calls
              <span className="text-ink-subtle">{summary.unknownPriceCalls} unpriced</span>
            </span>
          </section>

          {legacyActive && providers.length === 0 ? (
            <Alert variant="amber">
              The operator ENV provider setup is active but is not in the managed registry. Import it in Settings -&gt; AI providers to set model pricing here.
            </Alert>
          ) : null}

          {summary.unknownPriceCalls > 0 ? (
            <section className="panel border-warn-border bg-warn-soft/50 p-4" data-testid="usage-unpriced-banner">
              <p className="text-sm font-semibold text-warn">
                {summary.unknownPriceCalls} call{summary.unknownPriceCalls === 1 ? "" : "s"} with no price
              </p>
              <p className="mt-0.5 text-[13px] text-ink-muted">
                These calls stay excluded from dollar totals until you enter per-million-token rates.
              </p>
              {canOperate && unpricedModels.length > 0 ? (
                <div className="mt-3 flex flex-col gap-2">
                  {unpricedModels.map((m) => {
                    const draft = priceDraft[m.key] ?? { inPrice: "", outPrice: "" };
                    return (
                      <div key={m.key} className="flex flex-wrap items-end gap-2">
                        <span className="min-w-44 font-mono text-xs text-ink">{m.key}</span>
                        <div>
                          <Label htmlFor={`in-${m.key}`} className="text-[11px]">
                            Input $/1M
                          </Label>
                          <Input
                            id={`in-${m.key}`}
                            value={draft.inPrice}
                            onChange={(e) =>
                              setPriceDraft((p) => ({ ...p, [m.key]: { ...draft, inPrice: e.target.value } }))
                            }
                            placeholder="0.40"
                            className="h-8 w-24 font-mono text-xs"
                          />
                        </div>
                        <div>
                          <Label htmlFor={`out-${m.key}`} className="text-[11px]">
                            Output $/1M
                          </Label>
                          <Input
                            id={`out-${m.key}`}
                            value={draft.outPrice}
                            onChange={(e) =>
                              setPriceDraft((p) => ({ ...p, [m.key]: { ...draft, outPrice: e.target.value } }))
                            }
                            placeholder="1.60"
                            className="h-8 w-24 font-mono text-xs"
                          />
                        </div>
                        <Button
                          size="sm"
                          disabled={savingModel === m.key}
                          onClick={() => void saveModelPrice(m.key)}
                        >
                          Save price
                        </Button>
                      </div>
                    );
                  })}
                </div>
              ) : null}
            </section>
          ) : null}

          <section className="panel overflow-hidden">
            <PanelHead title="Daily usage" hint="Stacked by UTC day.">
              <Segmented
                label="Chart metric"
                value={metric}
                onChange={(v) => setMetric(v as "tokens" | "usd")}
                options={[
                  { value: "tokens", label: "Tokens" },
                  { value: "usd", label: "USD" },
                ]}
              />
            </PanelHead>
            {summary.daily.length === 0 ? (
              <EmptyState title="No provider calls recorded yet">
                Deterministic local reviews use zero tokens. Add a provider in Settings to track model spend here.
              </EmptyState>
            ) : (
              <div className="p-4 sm:p-5">
                <div>
                  <DailyStackedChart daily={summary.daily} metric={metric} />
                </div>
                <details className="mt-3 border-t border-line pt-2 text-[13px]">
                  <summary className="cursor-pointer font-medium text-ink-muted hover:text-ink">
                    View daily data table ({summary.daily.length} days)
                  </summary>
                  <div className="mt-2 overflow-x-auto" tabIndex={0} role="region" aria-label="Daily usage data table">
                    <table className="w-full text-left text-[12px]">
                      <thead>
                        <tr className="border-b border-line text-[12px] font-medium text-ink-subtle">
                          <th className="py-1.5 pr-3">Day</th>
                          <th className="px-2 py-1.5 text-right">Calls</th>
                          <th className="px-2 py-1.5 text-right">Input</th>
                          <th className="px-2 py-1.5 text-right">Cached</th>
                          <th className="px-2 py-1.5 text-right">Output</th>
                          <th className="px-2 py-1.5 text-right">Reasoning</th>
                          <th className="py-1.5 pl-2 text-right">USD</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-line font-mono tabular-nums">
                        {summary.daily.map((d) => (
                          <tr key={d.day}>
                            <td className="py-1.5 pr-3">{d.day}</td>
                            <td className="px-2 py-1.5 text-right">{d.calls}</td>
                            <td className="px-2 py-1.5 text-right">{fmtTokens(d.inputTokens)}</td>
                            <td className="px-2 py-1.5 text-right">{fmtTokens(d.cachedTokens)}</td>
                            <td className="px-2 py-1.5 text-right">{fmtTokens(d.outputTokens)}</td>
                            <td className="px-2 py-1.5 text-right">{fmtTokens(d.reasoningTokens)}</td>
                            <td className="py-1.5 pl-2 text-right">{fmtUSD(d.costUsd)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </details>
              </div>
            )}
          </section>

          <section className="panel p-5">
            <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[14px] font-semibold leading-none text-ink">Breakdown</h2>
              <Segmented
                label="Usage breakdown"
                value={tab}
                onChange={(v) => setTab(v as BreakdownTab)}
                options={[
                  { value: "model", label: "By model" },
                  { value: "provider", label: "By provider" },
                  { value: "project", label: "By project" },
                  { value: "pr", label: "By PR" },
                  { value: "step", label: "By step" },
                ]}
              />
            </div>
            {tab === "model" ? <BreakdownTable rows={summary.byModel} label="Model" /> : null}
            {tab === "provider" ? <BreakdownTable rows={summary.byProvider} label="Provider" /> : null}
            {tab === "project" ? <BreakdownTable rows={summary.byProject} label="Project" /> : null}
            {tab === "step" ? <BreakdownTable rows={summary.byStep} label="Step" /> : null}
            {tab === "pr" ? (
              summary.expensivePrs.length === 0 ? (
                <p className="py-6 text-center text-[13px] text-ink-subtle">No pull request calls recorded yet.</p>
              ) : (
                <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Most expensive pull requests table">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-line text-[12px] font-medium text-ink-subtle">
                        <th className="py-2 pr-3 font-medium">Repository</th>
                        <th className="px-2 py-2 font-medium">Snapshot</th>
                        <th className="px-2 py-2 text-right font-medium">Calls</th>
                        <th className="px-2 py-2 text-right font-medium">Tokens</th>
                        <th className="px-2 py-2 font-medium">Why</th>
                        <th className="py-2 pl-2 text-right font-medium">Spend</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-line">
                      {summary.expensivePrs.map((pr, idx) => (
                        <tr key={`${pr.repository}-${pr.snapshotId ?? idx}`} className="hover:bg-surface-hover/70">
                          <td className="py-2.5 pr-3 font-medium text-ink">{pr.repository || "unscoped"}</td>
                          <td className="px-2 py-2.5 font-mono text-[12px] text-ink-subtle">{pr.snapshotId || "-"}</td>
                          <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{pr.calls}</td>
                          <td className="px-2 py-2.5 text-right tabular-nums text-ink-muted">{fmtTokens(pr.tokens)}</td>
                          <td className="px-2 py-2.5 text-ink-muted">{pr.reason}</td>
                          <td className="py-2.5 pl-2 text-right font-mono text-[12px] tabular-nums text-ink">
                            {fmtUSD(pr.costUsd)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )
            ) : null}
          </section>
        </>
      ) : null}
    </div>
  );
}
