import React, { Suspense, lazy, useMemo, useState } from "react";
import {
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Layers,
  RefreshCw,
  Search,
  Wallet,
  X,
} from "lucide-react";
import {
  api,
  type OverviewPayload,
  type OverviewPRRow,
  type ProjectLane,
  type Repository,
} from "@/api/client";
import { EmptyState, PageHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn, formatRelativeTime } from "@/lib/utils";

const QueuePage = lazy(() => import("@/pages/QueuePage").then((m) => ({ default: m.QueuePage })));
const WorkbenchPage = lazy(() => import("@/pages/WorkbenchPage").then((m) => ({ default: m.WorkbenchPage })));

interface OverviewPageProps {
  workMode: "overview" | "triage";
  actTab: "queue" | "patch";
  onActTabChange: (tab: "queue" | "patch") => void;
  workspace: string;
  canReview: boolean;
  overview: OverviewPayload | null;
  repositories: Repository[];
  projectFilter: string;
  onProjectFilterChange: (fullName: string) => void;
  loading: boolean;
  error: string;
  onRefresh: () => void;
  onOpenSnapshot: (snapshotId: string, repoFullName: string) => void;
  onOpenStats: (tab?: "summary" | "spend" | "security" | "rules") => void;
  onOpenSettings: (section?: string) => void;
  onDismissNotice: (owner: string, repo: string) => Promise<void>;
  onPrefetchDesk?: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  localMode?: boolean;
  localCaptureControls?: React.ReactNode;
}

type StatusFilter = "all" | "attention" | "clean" | "incomplete" | "failed";

function fmtUSD(v: number): string {
  if (v === 0) return "$0.00";
  if (v < 0.01) return `$${v.toFixed(4)}`;
  return `$${v.toFixed(2)}`;
}

function CompletionGauge({ rate, targetOk }: { rate: number; targetOk: boolean }): React.ReactElement {
  const clamped = Math.max(0, Math.min(100, rate));
  const r = 42;
  const halfCirc = Math.PI * r;
  const dash = (clamped / 100) * halfCirc;
  return (
    <svg viewBox="0 0 112 66" className="h-[66px] w-[112px] shrink-0" role="img" aria-label={`Completion rate ${clamped.toFixed(1)} percent`}>
      <path
        d="M 14 56 A 42 42 0 0 1 98 56"
        fill="none"
        stroke="var(--surface-inset)"
        strokeWidth="10"
        strokeLinecap="round"
      />
      <path
        d="M 14 56 A 42 42 0 0 1 98 56"
        fill="none"
        stroke={targetOk ? "var(--ok)" : "var(--amber-brand)"}
        strokeWidth="10"
        strokeLinecap="round"
        strokeDasharray={`${dash} ${halfCirc}`}
      />
      <text
        x="56"
        y="50"
        textAnchor="middle"
        className="fill-[var(--ink)] font-mono text-[19px] font-semibold tabular-nums"
      >
        {Math.round(clamped)}%
      </text>
    </svg>
  );
}

function ProjectRiverStrip({
  lanes,
  quietLanes,
  projectFilter,
  onPickProject,
}: {
  lanes: ProjectLane[];
  quietLanes: number;
  projectFilter: string;
  onPickProject: (fullName: string) => void;
}): React.ReactElement {
  const [showQuiet, setShowQuiet] = useState(false);
  const visible = useMemo(() => {
    const base = showQuiet ? lanes : lanes.filter((l) => l.openPrs > 0 || l.attentionPrs > 0 || l.failedPrs > 0);
    return base.slice(0, 60);
  }, [lanes, showQuiet]);

  if (lanes.length === 0) {
    return (
      <div className="panel px-4 py-3 text-[13px] text-ink-subtle">
        No active repositories connected yet. Open Settings to connect a forge or review local changes.
      </div>
    );
  }

  return (
    <section className="panel p-4 sm:p-5" aria-label="Project lanes" data-testid="overview-river">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-[14px] font-semibold text-ink">Project lanes</h2>
          <p className="text-[12.5px] text-ink-subtle">
            Select a lane to filter every view. Amber marks pull requests needing a human.
          </p>
        </div>
        {quietLanes > 0 ? (
          <Button variant="ghost" size="sm" onClick={() => setShowQuiet((v) => !v)}>
            {showQuiet ? `Hide ${quietLanes} quiet` : `${quietLanes} quiet project${quietLanes === 1 ? "" : "s"}`}
          </Button>
        ) : null}
      </div>

      {/* Screen-reader accessible summary table */}
      <div className="sr-only">
        <table>
          <caption>Active project review lanes</caption>
          <thead>
            <tr>
              <th>Project</th>
              <th>Open PRs</th>
              <th>Needs attention</th>
              <th>Clean</th>
              <th>Incomplete or failed</th>
              <th>Open findings</th>
              <th>Fixed findings</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((lane) => (
              <tr key={lane.repositoryId}>
                <td>{lane.fullName}</td>
                <td>{lane.openPrs}</td>
                <td>{lane.attentionPrs}</td>
                <td>{lane.cleanPrs}</td>
                <td>{lane.incompletePrs + lane.failedPrs}</td>
                <td>{lane.openFindings}</td>
                <td>{lane.fixedFindings}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <div className="flex flex-col gap-1.5">
        {visible.map((lane) => {
          const total = Math.max(1, lane.openPrs);
          const attW = (lane.attentionPrs / total) * 100;
          const failW = ((lane.failedPrs + lane.incompletePrs) / total) * 100;
          const cleanW = (lane.cleanPrs / total) * 100;
          const selected = projectFilter === lane.fullName;
          return (
            <button
              key={lane.repositoryId}
              type="button"
              data-testid={`lane-${lane.fullName}`}
              onClick={() => onPickProject(selected ? "" : lane.fullName)}
              className={cn(
                "grid w-full cursor-pointer grid-cols-[minmax(140px,220px)_1fr_auto] items-center gap-3 rounded-[10px] border px-3 py-2.5 text-left transition-colors duration-150 ease-[var(--ease-out)] max-sm:grid-cols-1 max-sm:gap-1.5",
                selected
                  ? "border-ink bg-surface-inset"
                  : "border-transparent hover:border-line hover:bg-surface-hover",
              )}
            >
              <span className="truncate font-mono text-[12.5px] font-medium text-ink">{lane.fullName}</span>
              <svg viewBox="0 0 240 12" className="h-3 w-full" aria-hidden="true">
                <rect x="0" y="2" width="240" height="8" rx="4" fill="var(--surface-inset)" />
                {attW > 0 ? (
                  <rect x="0" y="2" width={(attW * 240) / 100} height="8" rx="4" fill="var(--amber-brand)" />
                ) : null}
                {failW > 0 ? (
                  <rect
                    x={(attW * 240) / 100}
                    y="2"
                    width={Math.max(4, (failW * 240) / 100)}
                    height="8"
                    rx="2"
                    fill="var(--danger)"
                  />
                ) : null}
                {cleanW > 0 ? (
                  <rect
                    x={((attW + failW) * 240) / 100}
                    y="2"
                    width={Math.max(4, (cleanW * 240) / 100)}
                    height="8"
                    rx="2"
                    fill="var(--seg-done)"
                  />
                ) : null}
              </svg>
              <span className="flex items-center gap-2 text-[12px] tabular-nums text-ink-subtle">
                <span>{lane.openPrs} PR</span>
                {lane.attentionPrs > 0 ? (
                  <span className="rounded-full bg-amber-brand px-1.5 py-0.5 text-[11px] font-semibold text-[#171914]">
                    {lane.attentionPrs}
                  </span>
                ) : null}
                {lane.fixedFindings > 0 ? (
                  <span className="text-ok">{lane.fixedFindings} fixed</span>
                ) : null}
              </span>
            </button>
          );
        })}
      </div>
    </section>
  );
}

export function OverviewPage({
  workMode,
  actTab,
  onActTabChange,
  workspace,
  canReview,
  overview,
  repositories,
  projectFilter,
  onProjectFilterChange,
  loading,
  error,
  onRefresh,
  onOpenSnapshot,
  onOpenStats,
  onOpenSettings,
  onDismissNotice,
  onPrefetchDesk,
  onNotify,
  localMode = false,
  localCaptureControls,
}: OverviewPageProps): React.ReactElement {
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [query, setQuery] = useState("");
  const [healthOpen, setHealthOpen] = useState(false);

  const filteredPRs = useMemo(() => {
    const list = overview?.prs ?? [];
    const q = query.trim().toLowerCase();
    return list.filter((pr: OverviewPRRow) => {
      if (statusFilter === "attention" && pr.verdict !== "needs_attention") return false;
      if (statusFilter === "clean" && pr.verdict !== "clean") return false;
      if (statusFilter === "incomplete" && pr.state !== "incomplete") return false;
      if (statusFilter === "failed" && pr.state !== "failed") return false;
      if (q) {
        const hay = `${pr.fullName} #${pr.pullNumber} ${pr.title} ${pr.author ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [overview?.prs, statusFilter, query]);

  const health = overview?.health;
  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);
  const stackedCount = useMemo(() => (overview?.prs ?? []).filter((p) => Boolean(p.stack)).length, [overview?.prs]);
  const totalFindings = (overview?.openFindings ?? 0) + (overview?.fixedFindings ?? 0);
  const fixPct = totalFindings > 0 ? Math.round(((overview?.fixedFindings ?? 0) * 100) / totalFindings) : 0;
  const budgetUsd = overview?.monthBudgetUsd ?? 0;
  const spendUsd = overview?.monthSpendUsd ?? 0;
  const budgetPct = budgetUsd > 0 ? Math.min(100, Math.round((spendUsd / budgetUsd) * 100)) : 0;

  async function dismiss(repo: ProjectLane) {
    try {
      await onDismissNotice(repo.owner, repo.name);
    } catch {
      void api.dismissRepoNotice(repo.owner, repo.name);
    }
  }

  // ACT mode: manual triage queue and patch tester.
  if (workMode === "triage") {
    return (
      <div className="flex flex-col gap-5" data-testid="overview-page" data-lens="act">
        <PageHead
          title="Action desk"
          actions={
            <Segmented
              label="Action desk view"
              value={actTab}
              onChange={(v) => onActTabChange(v as "queue" | "patch")}
              options={[
                { value: "queue", label: "Triage queue", testId: "act-tab-queue" },
                ...(canReview ? [{ value: "patch" as const, label: "Try a patch", testId: "act-tab-patch" }] : []),
              ]}
            />
          }
        >
          Manual queue and patch tester. Switch to Watch for overview.
        </PageHead>

        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          {actTab === "queue" ? (
            <QueuePage
              headingLevel={2}
              workspace={workspace}
              repositories={repositories}
              canReview={canReview}
              onOpenSnapshot={onOpenSnapshot}
              onPrefetchDesk={onPrefetchDesk}
              onNotify={onNotify}
            />
          ) : (
            <WorkbenchPage headingLevel={2} onNotify={onNotify} />
          )}
        </Suspense>
      </div>
    );
  }

  // WATCH mode: calm observatory and telemetry overview.
  return (
    <div className="flex flex-col gap-5" data-testid="overview-page" data-lens="watch">
      <PageHead
        title="Overview"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {localCaptureControls}
            <Button variant="outline" size="sm" onClick={() => onOpenStats("summary")} data-testid="overview-open-stats">
              View stats <ArrowUpRight className="size-3.5" />
            </Button>
            <Button variant="outline" size="sm" onClick={onRefresh} disabled={loading} data-testid="overview-refresh">
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
            </Button>
          </div>
        }
      >
        {overview
          ? `${overview.prs.length} active pull request${overview.prs.length === 1 ? "" : "s"} across ${activeRepos.length || overview.lanes.length} project${(activeRepos.length || overview.lanes.length) === 1 ? "" : "s"}. Watching in calm read-only mode.`
          : "Every project, review outcome, and spend signal in one calm observatory."}
      </PageHead>

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {/* Dismissible disconnect notices (R50-12) */}
      {(overview?.disconnectedRepos ?? []).map((repo) => (
        <div
          key={repo.repositoryId}
          data-testid={`disconnect-notice-${repo.fullName}`}
          className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-warn-border bg-warn-soft px-4 py-2.5 text-[13px] text-warn"
        >
          <span className="flex items-center gap-2">
            <AlertTriangle className="size-4 shrink-0" />
            <span>
              <strong>{repo.fullName}</strong> is no longer connected
              {repo.lastError ? ` (${repo.lastError})` : ""}. Historical runs stay in Settings -&gt; Connections.
            </span>
          </span>
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => onOpenSettings("connections")}>
              Manage
            </Button>
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              aria-label={`Dismiss notice for ${repo.fullName}`}
              onClick={() => void dismiss(repo)}
            >
              <X className="size-3.5" />
            </Button>
          </div>
        </div>
      ))}

      {/* Noisy rule alert link */}
      {(overview?.noisyRuleAlerts ?? 0) > 0 ? (
        <button
          type="button"
          onClick={() => onOpenStats("rules")}
          className="panel-interactive flex w-full cursor-pointer items-center justify-between gap-3 rounded-[12px] border border-line bg-surface px-4 py-2.5 text-left text-[13px] text-ink"
        >
          <span>
            <strong>{overview?.noisyRuleAlerts}</strong> rule{overview?.noisyRuleAlerts === 1 ? " is" : "s are"} generating low-action findings and suggested for pausing.
          </span>
          <ChevronRight className="size-4 text-ink-subtle" />
        </button>
      ) : null}

      {loading && !overview ? (
        <div className="flex flex-col gap-3">
          <Skeleton className="h-36 w-full" />
          <Skeleton className="h-64 w-full" />
        </div>
      ) : (
        <>
          {/* Asymmetric 12-column Observatory Bento Strip */}
          <div className="grid gap-3 lg:grid-cols-12" data-testid="overview-bento">
            {/* Reliability & Completion */}
            <section className="panel flex flex-col justify-between gap-3 p-4 sm:p-5 lg:col-span-5" data-testid="overview-health">
              {health && health.total > 0 ? (
                <>
                  <div className="flex items-center justify-between gap-4">
                    <div className="min-w-0">
                      <p className="text-[12.5px] font-medium text-ink-subtle">Review reliability</p>
                      <p className="mt-1 flex items-center gap-1.5 text-[15px] font-semibold text-ink">
                        {health.healthyTargetOk ? (
                          <CheckCircle2 className="size-4 text-ok" />
                        ) : (
                          <AlertTriangle className="size-4 text-warn" />
                        )}
                        {health.healthyTargetOk ? "On target" : "Below 95% target"}
                      </p>
                      <p className="mt-1 text-[12px] text-ink-subtle tabular-nums">
                        {health.completedClean} clean, {health.needsAttention} attention, {health.incomplete} incomplete, {health.failed} failed
                      </p>
                    </div>
                    <CompletionGauge rate={health.completionRate} targetOk={health.healthyTargetOk} />
                  </div>

                  {/* Proportional outcome bar */}
                  <div className="flex h-2 w-full overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
                    {health.completedClean > 0 ? (
                      <span
                        className="h-full bg-ok"
                        style={{ width: `${(health.completedClean / Math.max(1, health.total)) * 100}%` }}
                      />
                    ) : null}
                    {health.needsAttention > 0 ? (
                      <span
                        className="h-full bg-amber-brand"
                        style={{ width: `${(health.needsAttention / Math.max(1, health.total)) * 100}%` }}
                      />
                    ) : null}
                    {health.incomplete > 0 ? (
                      <span
                        className="h-full bg-[var(--seg-done)]"
                        style={{ width: `${(health.incomplete / Math.max(1, health.total)) * 100}%` }}
                      />
                    ) : null}
                    {health.failed > 0 ? (
                      <span
                        className="h-full bg-danger"
                        style={{ width: `${(health.failed / Math.max(1, health.total)) * 100}%` }}
                      />
                    ) : null}
                  </div>

                  {health.topCauses.length > 0 ? (
                    <div className="border-t border-line pt-2">
                      <button
                        type="button"
                        onClick={() => setHealthOpen((o) => !o)}
                        className="flex w-full cursor-pointer items-center justify-between text-[12px] font-medium text-ink-muted hover:text-ink"
                      >
                        <span>
                          {healthOpen ? "Hide failure causes" : `${health.topCauses.length} top cause${health.topCauses.length === 1 ? "" : "s"}`}
                        </span>
                        <ChevronDown className={cn("size-3.5 transition-transform", healthOpen && "rotate-180")} />
                      </button>
                      {healthOpen ? (
                        <ul className="mt-2 divide-y divide-line text-[12px]">
                          {health.topCauses.map((c) => (
                            <li key={c.cause} className="flex items-start justify-between gap-2 py-2">
                              <div className="min-w-0">
                                <p className="font-medium text-ink">{c.cause}</p>
                                <p className="text-ink-subtle">{c.action}</p>
                              </div>
                              <span className="shrink-0 rounded-full bg-surface-inset px-2 py-0.5 font-mono text-[11px] tabular-nums text-ink-muted">
                                {c.count}
                              </span>
                            </li>
                          ))}
                        </ul>
                      ) : null}
                    </div>
                  ) : null}
                </>
              ) : (
                <div className="flex h-full flex-col justify-center">
                  <p className="text-[12.5px] font-medium text-ink-subtle">Review reliability</p>
                  <p className="mt-1 text-[14px] text-ink-muted">No completed runs recorded yet.</p>
                </div>
              )}
            </section>

            {/* Signal & Auto-Fix Velocity */}
            <section className="panel flex flex-col justify-between gap-3 p-4 sm:p-5 lg:col-span-4">
              <div>
                <p className="text-[12.5px] font-medium text-ink-subtle">Findings velocity</p>
                <div className="mt-2 flex items-baseline gap-4 tabular-nums">
                  <div>
                    <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] text-ink">
                      {overview?.openFindings ?? 0}
                    </span>
                    <span className="ml-1.5 text-[12.5px] text-ink-subtle">open</span>
                  </div>
                  <div>
                    <span className="font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] text-ok">
                      {overview?.fixedFindings ?? 0}
                    </span>
                    <span className="ml-1.5 text-[12.5px] text-ink-subtle">fixed</span>
                  </div>
                </div>
              </div>

              <div>
                <div className="mb-1.5 flex items-center justify-between text-[12px] text-ink-subtle tabular-nums">
                  <span>Auto-closed on push</span>
                  <span className="font-medium text-ink">{fixPct}%</span>
                </div>
                <div className="h-2 w-full overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
                  <div className="h-full rounded-full bg-ok" style={{ width: `${fixPct}%` }} />
                </div>
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-2 text-[12px] text-ink-subtle">
                <span>{overview?.prs.length ?? 0} active PR{(overview?.prs.length ?? 0) === 1 ? "" : "s"}</span>
                {stackedCount > 0 ? (
                  <span className="inline-flex items-center gap-1 font-medium text-ink-muted">
                    <Layers className="size-3.5" /> {stackedCount} in stacks
                  </span>
                ) : (
                  <span>No stacked PRs</span>
                )}
              </div>
            </section>

            {/* Spend & Coverage Pulse */}
            <section className="panel flex flex-col justify-between gap-3 p-4 sm:p-5 lg:col-span-3">
              <div>
                <div className="flex items-center justify-between gap-2">
                  <p className="text-[12.5px] font-medium text-ink-subtle">Month spend</p>
                  <Wallet className="size-3.5 text-ink-subtle" aria-hidden="true" />
                </div>
                <p className="mt-2 font-mono text-[28px] font-semibold leading-none tracking-[-0.03em] tabular-nums text-ink">
                  {fmtUSD(spendUsd)}
                </p>
                {budgetUsd > 0 ? (
                  <>
                    <div className="mt-3 h-2 w-full overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
                      <div
                        className={cn("h-full rounded-full", budgetPct >= 100 ? "bg-danger" : budgetPct >= 80 ? "bg-amber-brand" : "bg-ink")}
                        style={{ width: `${budgetPct}%` }}
                      />
                    </div>
                    <p className="mt-1.5 text-[12px] text-ink-subtle tabular-nums">
                      {budgetPct}% of {fmtUSD(budgetUsd)} cap
                    </p>
                  </>
                ) : (
                  <button
                    type="button"
                    onClick={() => onOpenSettings("budget")}
                    className="mt-2 cursor-pointer text-[12px] text-ink-subtle underline underline-offset-2 hover:text-ink"
                  >
                    Set a monthly budget cap
                  </button>
                )}
              </div>

              <button
                type="button"
                onClick={() => onOpenStats("spend")}
                className="flex cursor-pointer items-center justify-between border-t border-line pt-2 text-[12px] font-medium text-ink-muted hover:text-ink"
              >
                <span>Open spend breakdown</span>
                <ChevronRight className="size-3.5" />
              </button>
            </section>
          </div>

          {!localMode ? (
            <ProjectRiverStrip
              lanes={overview?.lanes ?? []}
              quietLanes={overview?.quietLanes ?? 0}
              projectFilter={projectFilter}
              onPickProject={onProjectFilterChange}
            />
          ) : null}

          {/* Toolbar */}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative w-64 max-sm:w-full">
                <Search className="pointer-events-none absolute left-2.5 top-2.5 size-4 text-ink-subtle" />
                <Input
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Search PR title, repo, or author"
                  className="pl-8"
                  aria-label="Search pull requests"
                  data-testid="overview-search"
                />
              </div>
              {activeRepos.length > 1 ? (
                <SelectField
                  aria-label="Filter by project"
                  data-testid="overview-project-filter"
                  value={projectFilter}
                  onChange={(e) => onProjectFilterChange(e.target.value)}
                  searchable
                >
                  <option value="">All projects ({activeRepos.length})</option>
                  {activeRepos.map((r) => (
                    <option key={r.id} value={r.fullName}>
                      {r.fullName}
                    </option>
                  ))}
                </SelectField>
              ) : null}
            </div>
            <Segmented
              label="Filter pull requests by outcome"
              value={statusFilter}
              onChange={(v) => setStatusFilter(v as StatusFilter)}
              options={[
                { value: "all", label: "All" },
                { value: "attention", label: "Attention" },
                { value: "clean", label: "Clean" },
                { value: "incomplete", label: "Incomplete" },
                { value: "failed", label: "Failed" },
              ]}
            />
          </div>

          {/* Deduplicated 1-row-per-PR feed */}
          <section className="panel overflow-hidden" data-testid="overview-pr-list">
            {filteredPRs.length === 0 ? (
              <EmptyState title="No pull requests match">
                {projectFilter || query || statusFilter !== "all"
                  ? "Clear the active filters to see all connected activity."
                  : "Open a pull request on a connected repository or capture local changes to start."}
              </EmptyState>
            ) : (
              <ul className="divide-y divide-line">
                {filteredPRs.map((pr) => {
                  const needsHuman = pr.verdict === "needs_attention";
                  return (
                    <li key={`${pr.repositoryId}#${pr.pullNumber}`}>
                      <button
                        type="button"
                        data-testid={`overview-pr-${pr.pullNumber}`}
                        onClick={() => onOpenSnapshot(pr.snapshotId, pr.fullName)}
                        onMouseEnter={onPrefetchDesk}
                        className="flex w-full cursor-pointer items-center justify-between gap-4 px-4 py-3.5 text-left transition-colors duration-150 hover:bg-surface-hover max-sm:flex-col max-sm:items-start max-sm:gap-2"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span
                              className={cn(
                                "size-2 shrink-0 rounded-full",
                                needsHuman
                                  ? "bg-amber-brand"
                                  : pr.state === "failed"
                                    ? "bg-danger"
                                    : pr.state === "incomplete"
                                      ? "bg-warn"
                                      : pr.verdict === "clean"
                                        ? "bg-ok"
                                        : "bg-ink-subtle",
                              )}
                              aria-hidden="true"
                            />
                            <span className="font-mono text-[12px] text-ink-subtle">{pr.fullName}</span>
                            <span className="font-mono text-[12px] font-medium text-ink">#{pr.pullNumber}</span>
                            {pr.stack ? (
                              <span className="inline-flex items-center gap-1 rounded-md border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">
                                <Layers className="size-3" /> Stack {pr.stack.index}/{pr.stack.total}
                              </span>
                            ) : null}
                          </div>
                          <p className="mt-0.5 truncate text-[14px] font-medium text-ink">
                            {pr.title || `Pull request #${pr.pullNumber}`}
                          </p>
                        </div>

                        <div className="flex shrink-0 items-center gap-3 text-[12px] tabular-nums">
                          {pr.openFindings > 0 ? (
                            <span className="rounded-full border border-amber-border bg-amber-soft px-2 py-0.5 font-medium text-amber-ink">
                              {pr.openFindings} open
                            </span>
                          ) : null}
                          {pr.fixedFindings > 0 ? (
                            <span className="rounded-full border border-ok-border bg-ok-soft px-2 py-0.5 font-medium text-ok">
                              {pr.fixedFindings} fixed
                            </span>
                          ) : null}
                          <span className="min-w-16 text-right text-ink-subtle capitalize">
                            {pr.verdict === "needs_attention" ? "attention" : pr.state === "completed" ? pr.verdict : pr.state}
                          </span>
                          <span className="min-w-14 text-right text-ink-subtle">
                            {formatRelativeTime(pr.updatedAt)}
                          </span>
                        </div>
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </>
      )}
    </div>
  );
}
