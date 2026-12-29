import React, { useEffect, useState } from "react";
import { Check, Copy, RefreshCw } from "lucide-react";
import { api, type WorkspaceDigest } from "@/api/client";
import { Bars, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Skeleton } from "@/components/ui/primitives";
import { DateField } from "@/components/ui/date-field";
import { plural } from "@/lib/verdict";

const VERDICTS: Record<string, { name: string; fill: string }> = {
  clean: { name: "Clean", fill: "var(--ok)" },
  needs_attention: { name: "Needs attention", fill: "var(--amber-brand)" },
  unknown: { name: "No verdict", fill: "var(--seg-done)" },
};

interface DigestPageProps {
  workspace: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenInbox: () => void;
}

export function DigestPage({ workspace, onNotify, onOpenInbox }: DigestPageProps): React.ReactElement {
  const [digest, setDigest] = useState<WorkspaceDigest | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");

  async function load(nextFrom: string = fromDate, nextTo: string = toDate) {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getWorkspaceDigest(workspace, nextFrom || undefined, nextTo || undefined);
      setDigest(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load workspace digest");
    } finally {
      setLoading(false);
    }
  }

  function clearRange() {
    setFromDate("");
    setToDate("");
    void load("", "");
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspace]);

  async function copyMarkdown() {
    if (!digest) return;
    try {
      await navigator.clipboard.writeText(digest.markdownSummary);
      setCopied(true);
      onNotify("Report copied", "ok");
      setTimeout(() => setCopied(false), 1500);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  function downloadJSON() {
    if (!digest) return;
    const blob = new Blob([JSON.stringify(digest, null, 2)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `diffotter-digest-${digest.workspace}.json`;
    a.click();
    URL.revokeObjectURL(url);
    onNotify("Digest downloaded", "ok");
  }

  if (loading) {
    return (
      <div className="flex flex-col gap-6" data-testid="digest-loading" role="status" aria-label="Loading digest">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
      </div>
    );
  }

  if (error || !digest) {
    return (
      <Alert variant="danger">
        <p className="font-semibold">The digest did not load</p>
        <p className="text-[13px] text-ink-muted">{error}</p>
        <div className="pt-2">
          <Button size="sm" variant="outline" onClick={() => void load()}>
            Try again
          </Button>
        </div>
      </Alert>
    );
  }

  const outcomes = [
    { name: "Open", count: digest.openFindings, fill: "var(--amber-brand)", hint: "still need a decision" },
    { name: "Accepted", count: digest.acceptedFindings, fill: "var(--ink)", hint: "confirmed as real" },
    { name: "Resolved", count: digest.resolvedFindings, fill: "var(--ok)", hint: "fixed" },
    { name: "Dismissed", count: digest.dismissedFindings, fill: "var(--line-strong)", hint: "not worth acting on" },
  ];
  const decided = digest.acceptedFindings + digest.resolvedFindings + digest.dismissedFindings;
  const rate = typeof digest.acceptanceRate === "number" && decided > 0 ? Math.round(digest.acceptanceRate * 100) : null;
  const trends = digest.trends;
  const maxTrendRuns = Math.max(1, ...trends.map((t) => t.runs));
  const firstTrendDay = trends[0]?.day ?? "";
  const lastTrendDay = trends[trends.length - 1]?.day ?? "";

  return (
    <div className="flex flex-col gap-6" data-testid="digest-page">
      <PageHead
        level={2}
        title="Digest"
        actions={
          <>
            <Button variant="outline" onClick={() => void load()}>
              <RefreshCw className="size-3.5" />
              Refresh
            </Button>
            <Button variant="outline" onClick={downloadJSON} data-testid="digest-download-json">
              Download JSON
            </Button>
          </>
        }
      >
        {plural(digest.totalRuns, "run")} over {plural(digest.totalSnapshots, "snapshot")} in{" "}
        {plural(digest.totalRepositories, "repository", "repositories")}, workspace {digest.workspace}.
      </PageHead>

      <section className="panel flex flex-col gap-4 p-4 sm:p-5" data-testid="digest-range-panel">
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void load();
          }}
        >
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            From
            <DateField
              aria-label="From date"
              data-testid="digest-from"
              value={fromDate}
              onChange={setFromDate}
              className="w-44 font-mono text-[12.5px]"
            />
          </label>
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            To
            <DateField
              aria-label="To date"
              data-testid="digest-to"
              value={toDate}
              onChange={setToDate}
              className="w-44 font-mono text-[12.5px]"
            />
          </label>
          <Button type="submit" variant="outline" size="sm" data-testid="digest-apply-range">
            Apply range
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={clearRange} data-testid="digest-clear-range">
            All time
          </Button>
        </form>
        <p className="text-[13px] text-ink-muted" data-testid="digest-range-note">
          {digest.from || digest.to
            ? `Showing ${digest.from || "start"} to ${digest.to || "now"} (inclusive UTC).`
            : "Showing all recorded history."}
        </p>
      </section>

      <section className="panel grid gap-x-10 gap-y-6 p-5 sm:p-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <div className="flex flex-col justify-center gap-1.5">
          <p className="text-[clamp(1.375rem,2.2vw,1.75rem)] font-semibold leading-[1.2] tracking-[-0.02em] text-ink">
            {rate === null ? (
              <span data-testid="precision-ring-value">Automatic tracking active</span>
            ) : (
              <>
                <span data-testid="precision-ring-value">{rate}%</span> of decided findings were worth raising
              </>
            )}
          </p>
          <p className="max-w-[52ch] text-sm text-ink-muted">
            {rate === null
              ? "Findings close automatically when follow-up pushes fix the flagged lines. Switch to Act mode for manual accept or dismiss decisions."
              : `Accepted or resolved, out of ${decided} decided. ${decided < 20 ? "Too few to lean on yet." : ""}`}
          </p>
          {digest.openFindings > 0 ? (
            <Button variant="outline" size="sm" className="mt-2 self-start" onClick={onOpenInbox} data-testid="digest-open-inbox">
              Open overview
            </Button>
          ) : null}
        </div>

        <div className="flex flex-col gap-3">
          <h2 className="text-sm font-semibold text-ink">What happened to {plural(digest.totalFindings, "finding")}</h2>
          <div className="flex h-7 gap-[3px]" aria-hidden="true">
            {digest.totalFindings === 0 ? (
              <span className="hatched flex-1 rounded-[5px]" />
            ) : (
              outcomes
                .filter((o) => o.count > 0)
                .map((o) => (
                  <span key={o.name} className="rounded-[5px]" style={{ flex: `${o.count} 1 0`, background: o.fill }} />
                ))
            )}
          </div>
          <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-[13px] sm:grid-cols-4">
            {outcomes.map((o) => (
              <div key={o.name}>
                <dt className="flex items-center gap-1.5 text-ink-muted">
                  <span className="size-2.5 rounded-[3px]" style={{ background: o.fill }} aria-hidden="true" />
                  {o.name}
                </dt>
                <dd>
                  <span className="text-lg font-semibold tabular-nums text-ink">{o.count}</span>
                  <span className="block text-xs text-ink-subtle">{o.hint}</span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </section>

      <section className="panel" data-testid="digest-coverage">
        <PanelHead title="Coverage" hint="Files analyzed, skipped or missing across the runs in this range." />
        <div className="p-4 sm:p-5">
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {[
              { name: "Files seen", value: digest.coverage.filesSeen },
              { name: "Analyzed", value: digest.coverage.filesAnalyzed },
              { name: "Skipped files", value: digest.coverage.skippedFiles },
              { name: "Runs without coverage", value: digest.coverage.unavailableRuns },
            ].map((item) => (
              <div key={item.name}>
                <dt className="text-[13px] text-ink-muted">{item.name}</dt>
                <dd>
                  <span className="text-xl font-semibold tabular-nums text-ink">{item.value}</span>
                </dd>
              </div>
            ))}
          </dl>
          {digest.coverage.unavailableRuns > 0 ? (
            <p className="mt-3 text-[13px] text-ink-subtle" data-testid="digest-coverage-note">
              {plural(digest.coverage.unavailableRuns, "run")} had no stored coverage record; missing coverage is never counted as analyzed.
            </p>
          ) : null}
        </div>
      </section>

      <section className="panel overflow-hidden" data-testid="digest-trends">
        <PanelHead title="Daily trend" hint="Runs, findings, dispositions, coverage and skipped files by UTC day." />
        <div className="flex flex-col gap-5 p-4 sm:p-5">
          {trends.length === 0 ? (
            <p className="py-6 text-center text-sm text-ink-muted" data-testid="digest-trends-empty">
              No runs in this time range.
            </p>
          ) : (
            <>
              <div
                data-testid="digest-trend-chart"
                role="img"
                aria-label={`Daily runs from ${firstTrendDay} to ${lastTrendDay}, peak ${maxTrendRuns} runs. Accessible table follows.`}
              >
                <div className="flex h-28 items-end gap-1.5" aria-hidden="true">
                  {trends.map((t) => {
                    const height = Math.max(4, Math.round((t.runs / maxTrendRuns) * 100));
                    return (
                      <div key={t.day} className="flex h-full min-w-[10px] flex-1 items-end">
                        <div
                          className="w-full rounded-t-[3px] bg-ink-muted opacity-80"
                          style={{ height: `${height}%` }}
                          aria-label={`${t.day}: ${t.runs} run(s), ${t.findings} finding(s)`}
                        />
                      </div>
                    );
                  })}
                </div>
                <div className="mt-1 flex justify-between font-mono text-[11px] text-ink-subtle" aria-hidden="true">
                  <span>{firstTrendDay}</span>
                  <span>{lastTrendDay}</span>
                </div>
              </div>
              <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Daily trend table">
                <table className="w-full min-w-[820px] border-collapse text-left text-[13px]" data-testid="digest-trends-table">
                  <caption className="sr-only">Daily workspace review trend by UTC day</caption>
                  <thead>
                    <tr className="border-b border-line text-xs text-ink-muted">
                      <th scope="col" className="py-2 pr-3 font-medium">Day</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Runs</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Clean</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Needs attention</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">No verdict</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Findings</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Accepted</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Dismissed</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Resolved</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Open</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Seen</th>
                      <th scope="col" className="py-2 pr-3 text-right font-medium">Analyzed</th>
                      <th scope="col" className="py-2 text-right font-medium">Skipped</th>
                    </tr>
                  </thead>
                  <tbody>
                    {trends.map((t) => (
                      <tr key={t.day} data-testid={`digest-trend-row-${t.day}`} className="border-b border-line last:border-0">
                        <th scope="row" className="py-2 pr-3 font-mono text-[12.5px] font-normal text-ink">{t.day}</th>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.runs}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.clean}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.needsAttention}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.unknownVerdict}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.findings}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.accepted}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.dismissed}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.resolved}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.open}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.filesSeen}</td>
                        <td className="py-2 pr-3 text-right tabular-nums">{t.filesAnalyzed}</td>
                        <td className="py-2 text-right tabular-nums">{t.skippedFiles}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </div>
      </section>

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel">
          <PanelHead title="How runs ended" hint="A run without a verdict never counts as clean." />
          <div className="p-4">
            <Bars
              rows={digest.verdictBreakdown.map((v) => ({
                name: VERDICTS[v.name]?.name ?? v.name,
                count: v.count,
                fill: VERDICTS[v.name]?.fill,
              }))}
            />
          </div>
        </section>
        <section className="panel">
          <PanelHead
            title="What comes up most"
            hint={`${digest.suppressedFindings} more hidden by policy. ${plural(digest.learnedRulesApproved, "learned rule")} in force, ${digest.learnedRulesProposed} waiting for approval.`}
          />
          <div className="p-4">
            {digest.topCategories.length === 0 ? (
              <p className="py-6 text-center text-sm text-ink-muted">No findings recorded.</p>
            ) : (
              <Bars mono rows={digest.topCategories.map((c) => ({ name: c.name, count: c.count }))} />
            )}
          </div>
        </section>
      </div>

      <section className="panel overflow-hidden">
        <PanelHead title="Report to share" hint="Markdown, ready for a pull request or a team update.">
          <Button size="sm" onClick={() => void copyMarkdown()} data-testid="digest-copy-md">
            {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
            {copied ? "Copied" : "Copy report"}
          </Button>
        </PanelHead>
        <pre className="m-0 whitespace-pre-wrap break-words p-4 font-mono text-[12.5px] leading-relaxed text-ink-muted">
          {digest.markdownSummary}
        </pre>
      </section>
    </div>
  );
}
