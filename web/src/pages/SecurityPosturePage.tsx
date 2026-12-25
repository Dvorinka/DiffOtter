import React, { useEffect, useState } from "react";
import { RefreshCw, ShieldAlert, ShieldCheck, ShieldQuestion } from "lucide-react";
import { api, type SecurityPostureResponse } from "@/api/client";
import { Bars, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Skeleton } from "@/components/ui/primitives";
import { plural } from "@/lib/verdict";

const COVERAGE_META: Record<string, { name: string; fill: string; icon: React.ComponentType<{ className?: string }> }> = {
  complete: { name: "Complete", fill: "var(--ok)", icon: ShieldCheck },
  partial: { name: "Partial", fill: "var(--amber-brand)", icon: ShieldAlert },
  none: { name: "No scans", fill: "var(--seg-done)", icon: ShieldQuestion },
};

const SBOM_META: Record<string, { name: string; hint: string }> = {
  available: { name: "Available", hint: "Dependency/SBOM scan findings are recorded in this scope." },
  not_configured: { name: "Not configured", hint: "No dependency/SBOM scanning input has been recorded. This is not a clean bill of health." },
  unavailable: { name: "Unavailable", hint: "No scan data exists in this scope to derive dependency posture from." },
};

interface SecurityPosturePageProps {
  workspace: string;
}

export function SecurityPosturePage({ workspace }: SecurityPosturePageProps): React.ReactElement {
  const [posture, setPosture] = useState<SecurityPostureResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");

  async function load(nextFrom: string = fromDate, nextTo: string = toDate) {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getWorkspaceSecurityPosture(workspace, nextFrom || undefined, nextTo || undefined);
      setPosture(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load security posture");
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

  if (loading) {
    return (
      <div className="flex flex-col gap-6" data-testid="posture-loading" aria-label="Loading security posture">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
      </div>
    );
  }

  if (error || !posture) {
    return (
      <Alert variant="danger">
        <p className="font-semibold">Security posture did not load</p>
        <p className="text-[13px] text-ink-muted">{error}</p>
        <div className="pt-2">
          <Button size="sm" variant="outline" onClick={() => void load()}>
            Try again
          </Button>
        </div>
      </Alert>
    );
  }

  const severityRows = [
    { name: "Error", count: posture.severityError, fill: "var(--danger)" },
    { name: "Warning", count: posture.severityWarning, fill: "var(--amber-brand)" },
    { name: "Info", count: posture.severityInfo, fill: "var(--seg-done)" },
  ];
  const activeTotal = posture.severityError + posture.severityWarning + posture.severityInfo;
  const coverageMeta = COVERAGE_META[posture.coverageState] ?? COVERAGE_META.none!;
  const CoverageIcon = coverageMeta.icon;
  const sbomMeta = SBOM_META[posture.sbomStatus] ?? SBOM_META.unavailable!;

  const runStateRows = [
    { name: "Completed", count: posture.runsCompleted },
    { name: "Incomplete", count: posture.runsIncomplete },
    { name: "Failed", count: posture.runsFailed },
    { name: "Pending", count: posture.runsPending },
    { name: "Other", count: posture.runsOther },
  ].filter((r) => r.count > 0);

  const dispositionRows = [
    { name: "Open", count: posture.openFindings, fill: "var(--amber-brand)" },
    { name: "Accepted", count: posture.acceptedFindings, fill: "var(--ink)" },
    { name: "Resolved", count: posture.resolvedFindings, fill: "var(--ok)" },
    { name: "Dismissed", count: posture.dismissedFindings, fill: "var(--line-strong)" },
  ];

  const agingRows = [
    { name: "0-7 days", count: posture.aging0To7Days },
    { name: "8-30 days", count: posture.aging8To30Days },
    { name: "31+ days", count: posture.aging31PlusDays },
    { name: "Unknown age", count: posture.agingUnknown },
  ];

  return (
    <div className="flex flex-col gap-6" data-testid="posture-page">
      <PageHead
        title="Security Posture"
        actions={
          <Button variant="outline" onClick={() => void load()} data-testid="posture-refresh">
            <RefreshCw className="size-3.5" />
            Refresh
          </Button>
        }
      >
        {posture.repository
          ? `Repository ${posture.repository} in workspace ${posture.workspace}.`
          : `Workspace ${posture.workspace}.`}{" "}
        Unscanned or incomplete scope is shown explicitly, never as healthy.
      </PageHead>

      {/* Range filter */}
      <section className="panel flex flex-col gap-4 p-4 sm:p-5" data-testid="posture-range-panel">
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void load();
          }}
        >
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            From
            <Input
              type="date"
              aria-label="From date"
              data-testid="posture-from"
              value={fromDate}
              onChange={(e) => setFromDate(e.target.value)}
              className="w-44 font-mono text-[12.5px]"
            />
          </label>
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            To
            <Input
              type="date"
              aria-label="To date"
              data-testid="posture-to"
              value={toDate}
              onChange={(e) => setToDate(e.target.value)}
              className="w-44 font-mono text-[12.5px]"
            />
          </label>
          <Button type="submit" variant="outline" size="sm" data-testid="posture-apply-range">
            Apply range
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={clearRange} data-testid="posture-clear-range">
            All time
          </Button>
        </form>
        <p className="text-[13px] text-ink-muted" data-testid="posture-range-note">
          {posture.from || posture.to
            ? `Showing ${posture.from || "start"} to ${posture.to || "now"} (inclusive UTC).`
            : "Showing all recorded history."}
        </p>
      </section>

      {/* Empty state */}
      {posture.isEmpty ? (
        <section className="panel p-6" data-testid="posture-empty">
          <p className="text-sm font-semibold text-ink">No scan data in this scope</p>
          <p className="mt-1 text-[13px] text-ink-muted">
            There are no runs or snapshots in the selected range. This is an explicit empty state, not a clean
            bill of health. Adjust the range or run a review to populate posture data.
          </p>
        </section>
      ) : null}

      {/* Coverage state banner */}
      {!posture.isEmpty ? (
        <section
          className="panel flex items-start gap-3 p-4 sm:p-5"
          data-testid="posture-coverage-banner"
          data-coverage-state={posture.coverageState}
        >
          <CoverageIcon className="mt-0.5 size-5 shrink-0" aria-hidden="true" />
          <div className="flex flex-col gap-1">
            <p className="text-sm font-semibold text-ink" data-testid="posture-coverage-state">
              Scan coverage: {coverageMeta.name}
            </p>
            <p className="text-[13px] text-ink-muted" data-testid="posture-coverage-detail">
              {posture.snapshotsScanned} of {plural(posture.snapshotsTotal, "snapshot")} scanned,{" "}
              {posture.snapshotsUnscanned} unscanned. {plural(posture.runsWithoutCoverage, "run")} without coverage
              records, {posture.runsIncomplete} incomplete, {posture.runsFailed} failed.{" "}
              {posture.unanchoredResults > 0
                ? `${plural(posture.unanchoredResults, "unanchored SARIF result")} could not be anchored to visible diff lines.`
                : ""}
              {posture.coverageState !== "complete"
                ? " Partial or missing coverage is never presented as clean."
                : ""}
            </p>
          </div>
        </section>
      ) : null}

      {/* Severity distribution */}
      <section className="panel" data-testid="posture-severity">
        <PanelHead
          title="Active findings by severity"
          hint="Suppressed, dismissed and resolved findings are excluded from this distribution and shown separately below."
        />
        <div className="flex flex-col gap-4 p-4 sm:p-5">
          {activeTotal === 0 ? (
            <p className="py-4 text-center text-sm text-ink-muted" data-testid="posture-severity-empty">
              No active findings in this scope.
            </p>
          ) : (
            <>
              <div
                data-testid="posture-severity-chart"
                role="img"
                aria-label={`Active findings by severity: ${posture.severityError} error, ${posture.severityWarning} warning, ${posture.severityInfo} info. Accessible table follows.`}
              >
                <div className="flex h-7 gap-[3px]" aria-hidden="true">
                  {severityRows
                    .filter((r) => r.count > 0)
                    .map((r) => (
                      <span
                        key={r.name}
                        className="rounded-[5px]"
                        style={{ flex: `${r.count} 1 0`, background: r.fill }}
                      />
                    ))}
                </div>
              </div>
              <div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Severity distribution table">
                <table className="w-full border-collapse text-left text-[13px]" data-testid="posture-severity-table">
                  <caption className="sr-only">Active findings by severity</caption>
                  <thead>
                    <tr className="border-b border-line text-xs text-ink-muted">
                      <th scope="col" className="py-2 pr-3 font-medium">Severity</th>
                      <th scope="col" className="py-2 text-right font-medium">Count</th>
                    </tr>
                  </thead>
                  <tbody>
                    {severityRows.map((r) => (
                      <tr key={r.name} className="border-b border-line last:border-0" data-testid={`posture-severity-row-${r.name.toLowerCase()}`}>
                        <th scope="row" className="py-2 pr-3 font-normal text-ink">
                          <span className="mr-1.5 inline-block size-2.5 rounded-[3px]" style={{ background: r.fill }} aria-hidden="true" />
                          {r.name}
                        </th>
                        <td className="py-2 text-right tabular-nums">{r.count}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </div>
      </section>

      {/* Dispositions */}
      <section className="panel" data-testid="posture-dispositions">
        <PanelHead
          title="Finding dispositions"
          hint={`${plural(posture.suppressedFindings, "suppressed finding")} hidden by policy, shown separately and never counted as active.`}
        />
        <div className="p-4 sm:p-5">
          <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-[13px] sm:grid-cols-4">
            {dispositionRows.map((d) => (
              <div key={d.name}>
                <dt className="flex items-center gap-1.5 text-ink-muted">
                  <span className="size-2.5 rounded-[3px]" style={{ background: d.fill }} aria-hidden="true" />
                  {d.name}
                </dt>
                <dd>
                  <span className="text-lg font-semibold tabular-nums text-ink" data-testid={`posture-disp-${d.name.toLowerCase()}`}>
                    {d.count}
                  </span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </section>

      {/* Run states */}
      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel" data-testid="posture-run-states">
          <PanelHead title="Run states" hint="A run without a completed state never counts as clean." />
          <div className="p-4">
            {runStateRows.length === 0 ? (
              <p className="py-4 text-center text-sm text-ink-muted">No runs in this scope.</p>
            ) : (
              <Bars rows={runStateRows.map((r) => ({ name: r.name, count: r.count }))} />
            )}
          </div>
        </section>

        <section className="panel" data-testid="posture-verdicts">
          <PanelHead title="Run verdicts" hint="Unknown verdicts are explicit and never counted as clean." />
          <div className="p-4">
            <Bars
              rows={[
                { name: "Clean", count: posture.verdictClean, fill: "var(--ok)" },
                { name: "Needs attention", count: posture.verdictNeedsAttention, fill: "var(--amber-brand)" },
                { name: "No verdict", count: posture.verdictUnknown, fill: "var(--seg-done)" },
              ]}
            />
          </div>
        </section>
      </div>

      {/* Coverage detail */}
      <section className="panel" data-testid="posture-coverage">
        <PanelHead title="Scan coverage detail" hint="Files seen, analyzed and skipped across runs in this range." />
        <div className="p-4 sm:p-5">
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {[
              { name: "Files seen", value: posture.filesSeen },
              { name: "Analyzed", value: posture.filesAnalyzed },
              { name: "Skipped files", value: posture.filesSkipped },
              { name: "Runs without coverage", value: posture.runsWithoutCoverage },
            ].map((item) => (
              <div key={item.name}>
                <dt className="text-[13px] text-ink-muted">{item.name}</dt>
                <dd>
                  <span className="text-xl font-semibold tabular-nums text-ink">{item.value}</span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </section>

      {/* Top rules and files */}
      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel" data-testid="posture-top-rules">
          <PanelHead title="Top rules" hint="Bounded to 10, by active finding count." />
          <div className="p-4">
            {posture.topRules.length === 0 ? (
              <p className="py-4 text-center text-sm text-ink-muted" data-testid="posture-top-rules-empty">
                No active findings to rank.
              </p>
            ) : (
              <Bars mono rows={posture.topRules.map((r) => ({ name: r.name, count: r.count }))} />
            )}
          </div>
        </section>

        <section className="panel" data-testid="posture-top-files">
          <PanelHead title="Top files" hint="Bounded to 10, by active finding count." />
          <div className="p-4">
            {posture.topFiles.length === 0 ? (
              <p className="py-4 text-center text-sm text-ink-muted" data-testid="posture-top-files-empty">
                No active findings to rank.
              </p>
            ) : (
              <Bars mono rows={posture.topFiles.map((f) => ({ name: f.name, count: f.count }))} />
            )}
          </div>
        </section>
      </div>

      {/* Aging */}
      <section className="panel" data-testid="posture-aging">
        <PanelHead
          title="Aging open findings"
          hint={
            posture.agingReference
              ? `Age relative to ${posture.agingReference} (deterministic reference, never wall-clock).`
              : "No timestamp reference available in this scope."
          }
        />
        <div className="p-4 sm:p-5">
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {agingRows.map((a) => (
              <div key={a.name}>
                <dt className="text-[13px] text-ink-muted">{a.name}</dt>
                <dd>
                  <span className="text-xl font-semibold tabular-nums text-ink" data-testid={`posture-aging-${a.name.replace(/[^a-z0-9]/gi, "-").toLowerCase()}`}>
                    {a.count}
                  </span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </section>

      {/* Dependency/SBOM */}
      <section className="panel" data-testid="posture-sbom">
        <PanelHead title="Dependency and SBOM inputs" hint="Derived only from stored records; never invented." />
        <div className="flex flex-col gap-3 p-4 sm:p-5">
          <div className="flex items-center gap-2">
            <span
              className="inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium"
              style={{
                background: posture.sbomStatus === "available" ? "var(--ok)" : posture.sbomStatus === "not_configured" ? "var(--amber-brand)" : "var(--seg-done)",
                color: "var(--surface)",
              }}
              data-testid="posture-sbom-status"
            >
              {sbomMeta.name}
            </span>
            <span className="text-[13px] text-ink-muted" data-testid="posture-sbom-hint">
              {sbomMeta.hint}
            </span>
          </div>
          <dl className="grid grid-cols-2 gap-4 text-[13px]">
            <div>
              <dt className="text-ink-muted">Dependency/SBOM findings</dt>
              <dd>
                <span className="text-lg font-semibold tabular-nums text-ink" data-testid="posture-dependency-inputs">
                  {posture.dependencyInputs}
                </span>
              </dd>
            </div>
            <div>
              <dt className="text-ink-muted">SARIF-ingested findings</dt>
              <dd>
                <span className="text-lg font-semibold tabular-nums text-ink" data-testid="posture-sarif-inputs">
                  {posture.sarifInputs}
                </span>
              </dd>
            </div>
          </dl>
        </div>
      </section>
    </div>
  );
}
