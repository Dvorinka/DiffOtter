import React, { useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, ChevronRight, Layers, RefreshCw, Search, X } from "lucide-react";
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

interface OverviewPageProps {
  overview: OverviewPayload | null;
  repositories: Repository[];
  projectFilter: string;
  onProjectFilterChange: (fullName: string) => void;
  loading: boolean;
  error: string;
  onRefresh: () => void;
  onOpenSnapshot: (snapshotId: string, repoFullName: string) => void;
  onOpenSettings: (section?: string) => void;
  onDismissNotice: (owner: string, repo: string) => Promise<void>;
  localMode?: boolean;
  localCaptureControls?: React.ReactNode;
}

type StatusFilter = "all" | "attention" | "clean" | "incomplete" | "failed";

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
    <section className="panel p-4" aria-label="Project lanes" data-testid="overview-river">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-[14px] font-semibold text-ink">Project lanes</h2>
          <p className="text-[12px] text-ink-subtle">
            Click any project to filter every view. Amber marks pull requests needing a human.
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

      <div className="flex flex-col gap-2">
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
                "grid w-full cursor-pointer grid-cols-[minmax(140px,220px)_1fr_auto] items-center gap-3 rounded-lg border px-3 py-2 text-left transition-colors max-sm:grid-cols-1 max-sm:gap-1.5",
                selected
                  ? "border-ink bg-surface-inset"
                  : "border-transparent hover:border-line hover:bg-surface-hover",
              )}
            >
              <span className="truncate font-mono text-[12.5px] font-medium text-ink">{lane.fullName}</span>
              <svg viewBox="0 0 200 12" className="h-3 w-full" aria-hidden="true">
                <rect x="0" y="2" width="200" height="8" rx="4" fill="var(--surface-inset)" />
                {attW > 0 ? (
                  <rect x="0" y="2" width={(attW * 200) / 100} height="8" rx="4" fill="var(--amber-brand)" />
                ) : null}
                {failW > 0 ? (
                  <rect
                    x={(attW * 200) / 100}
                    y="2"
                    width={Math.max(4, (failW * 200) / 100)}
                    height="8"
                    rx="2"
                    fill="var(--danger)"
                  />
                ) : null}
                {cleanW > 0 ? (
                  <rect
                    x={((attW + failW) * 200) / 100}
                    y="2"
                    width={Math.max(4, (cleanW * 200) / 100)}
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
  overview,
  repositories,
  projectFilter,
  onProjectFilterChange,
  loading,
  error,
  onRefresh,
  onOpenSnapshot,
  onOpenSettings,
  onDismissNotice,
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

  async function dismiss(repo: ProjectLane) {
    try {
      await onDismissNotice(repo.owner, repo.name);
    } catch {
      void api.dismissRepoNotice(repo.owner, repo.name);
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="overview-page">
      <PageHead
        title="Overview"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {localCaptureControls}
            <Button variant="outline" size="sm" onClick={onRefresh} disabled={loading} data-testid="overview-refresh">
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
            </Button>
          </div>
        }
      >
        {overview
          ? `${overview.prs.length} active pull request${overview.prs.length === 1 ? "" : "s"}, ${overview.openFindings} open finding${overview.openFindings === 1 ? "" : "s"}, ${overview.fixedFindings} fixed on the way.`
          : "Every project and pull request in one calm view."}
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
              {repo.lastError ? ` (${repo.lastError})` : ""}. Historical runs stay in Settings -&gt; Projects.
            </span>
          </span>
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => onOpenSettings("projects")}>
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
          onClick={() => onOpenSettings("review")}
          className="flex w-full cursor-pointer items-center justify-between gap-3 rounded-[10px] border border-line bg-surface px-4 py-2.5 text-left text-[13px] text-ink hover:bg-surface-hover"
        >
          <span>
            <strong>{overview?.noisyRuleAlerts}</strong> rule{overview?.noisyRuleAlerts === 1 ? " is" : "s are"} generating low-action findings and suggested for pausing.
          </span>
          <ChevronRight className="size-4 text-ink-subtle" />
        </button>
      ) : null}

      {loading && !overview ? (
        <div className="flex flex-col gap-3">
          <Skeleton className="h-28 w-full" />
          <Skeleton className="h-64 w-full" />
        </div>
      ) : (
        <>
          {/* Completion health bar (R50-01) */}
          {health && health.total > 0 ? (
            <section className="panel px-4 py-3" data-testid="overview-health">
              <button
                type="button"
                onClick={() => setHealthOpen((o) => !o)}
                className="flex w-full cursor-pointer flex-wrap items-center justify-between gap-3 text-left"
              >
                <div className="flex flex-wrap items-center gap-3 text-[13px]">
                  {health.healthyTargetOk ? (
                    <CheckCircle2 className="size-4 text-ok" />
                  ) : (
                    <AlertTriangle className="size-4 text-warn" />
                  )}
                  <span className="font-semibold text-ink tabular-nums">
                    {health.completionRate.toFixed(1)}% completed
                  </span>
                  <span className="text-ink-subtle tabular-nums">
                    {health.completedClean} clean, {health.needsAttention} attention, {health.incomplete} incomplete, {health.failed} failed
                  </span>
                </div>
                {health.topCauses.length > 0 ? (
                  <span className="inline-flex items-center gap-1 text-[12px] text-ink-subtle">
                    {healthOpen ? "Hide causes" : `${health.topCauses.length} top cause${health.topCauses.length === 1 ? "" : "s"}`}
                    <ChevronDown className={cn("size-3.5 transition-transform", healthOpen && "rotate-180")} />
                  </span>
                ) : null}
              </button>
              {healthOpen && health.topCauses.length > 0 ? (
                <ul className="mt-3 divide-y divide-line border-t border-line pt-2 text-[12.5px]">
                  {health.topCauses.map((c) => (
                    <li key={c.cause} className="flex flex-wrap items-center justify-between gap-2 py-2">
                      <div>
                        <span className="font-medium text-ink">{c.cause}</span>
                        <span className="ml-2 text-ink-subtle">{c.action}</span>
                      </div>
                      <span className="rounded-full bg-surface-inset px-2 py-0.5 font-mono text-[11px] tabular-nums text-ink-muted">
                        {c.count}
                      </span>
                    </li>
                  ))}
                </ul>
              ) : null}
            </section>
          ) : null}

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
                        className="flex w-full cursor-pointer items-center justify-between gap-4 px-4 py-3 text-left transition-colors hover:bg-surface-hover max-sm:flex-col max-sm:items-start max-sm:gap-2"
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
