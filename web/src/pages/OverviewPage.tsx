import React, { Suspense, lazy, useMemo, useState } from "react";
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  GitPullRequest,
  Layers,
  RefreshCw,
  Search,
  Terminal,
  X,
} from "lucide-react";
import {
  api,
  type OverviewPayload,
  type OverviewPRRow,
  type ProjectLane,
  type Repository,
} from "@/api/client";
import { EmptyState, PageHead, UnderlineTabs } from "@/components/Page";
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
  onOpenStats: (
    tab?: "summary" | "delivered" | "productivity" | "hotspots" | "debt" | "spend" | "security",
  ) => void;
  onOpenSettings: (
    section?: string,
    opts?: {
      providersSubTab?: "providers" | "routing" | "budget";
      integrationsTab?: "issues" | "mcp";
    },
  ) => void;
  onDismissNotice: (owner: string, repo: string) => Promise<void>;
  onPrefetchDesk?: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  localMode?: boolean;
  localCaptureControls?: React.ReactNode;
}

type SearchScope = "title" | "number" | "author";
type StatusFilter = "all" | "attention" | "clean" | "incomplete" | "failed";
type SuggestionFilter = "all" | "has_open" | "fixed" | "clean";
type SourceTab = "prs" | "cli";

const CLI_SNIPPETS = [
  {
    id: "staged",
    label: "Review staged changes",
    cmd: "diffotter review --staged --compact",
  },
  {
    id: "branch",
    label: "Compare current branch to main",
    cmd: "diffotter review --base main",
  },
  {
    id: "local-ui",
    label: "Open local Review Desk in browser",
    cmd: "diffotter ui --local",
  },
];

function fmtUSD(v: number): string {
  if (v === 0) return "$0.00";
  if (v < 0.01) return `$${v.toFixed(4)}`;
  return `$${v.toFixed(2)}`;
}

function isSameDay(iso: string): boolean {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return false;
  const now = new Date();
  return (
    d.getUTCFullYear() === now.getUTCFullYear() &&
    d.getUTCMonth() === now.getUTCMonth() &&
    d.getUTCDate() === now.getUTCDate()
  );
}

function verdictMeta(row: OverviewPRRow): { label: string; dot: string; tone: string } {
  if (row.skipped) return { label: "Skipped", dot: "bg-ink-subtle", tone: "text-ink-subtle" };
  if (row.state === "failed") return { label: "Failed", dot: "bg-danger", tone: "text-danger font-medium" };
  if (row.state === "incomplete") return { label: "Incomplete", dot: "bg-[var(--seg-done)]", tone: "text-ink-muted" };
  if (row.state === "pending" || row.state === "running") {
    return { label: "Running", dot: "bg-amber-brand", tone: "text-amber-ink font-medium" };
  }
  if (row.verdict === "needs_attention") {
    return { label: "Attention", dot: "bg-amber-brand", tone: "text-amber-ink font-semibold" };
  }
  if (row.verdict === "clean") return { label: "Clean", dot: "bg-ok", tone: "text-ok" };
  return { label: row.state || "Reviewed", dot: "bg-ink-subtle", tone: "text-ink-subtle" };
}

function ProjectLanesDrawer({
  lanes,
  quietLanes,
  projectFilter,
  onPickProject,
  openFindings,
  fixedFindings,
  completionRate,
  monthSpendUsd,
  monthBudgetUsd,
  onOpenStats,
}: {
  lanes: ProjectLane[];
  quietLanes: number;
  projectFilter: string;
  onPickProject: (fullName: string) => void;
  openFindings: number;
  fixedFindings: number;
  completionRate?: number;
  monthSpendUsd: number;
  monthBudgetUsd?: number;
  onOpenStats: (tab?: "summary" | "spend") => void;
}): React.ReactElement {
  const activeLanes = useMemo(
    () => lanes.filter((l) => l.openPrs > 0 || l.attentionPrs > 0 || l.failedPrs > 0),
    [lanes],
  );
  const [expanded, setExpanded] = useState(() => activeLanes.length > 0 && activeLanes.length <= 3);
  const [showQuiet, setShowQuiet] = useState(false);

  const visible = useMemo(() => {
    const base = showQuiet ? lanes : activeLanes;
    return base.slice(0, 60);
  }, [activeLanes, lanes, showQuiet]);

  if (lanes.length === 0) {
    return (
      <div className="panel px-4 py-2.5 text-[12.5px] text-ink-subtle">
        No active repositories connected yet. Connect a forge in Settings -&gt; Repositories or run CLI reviews locally.
      </div>
    );
  }

  return (
    <section className="panel overflow-hidden" aria-label="Project lanes" data-testid="overview-river">
      {/* Compact 1-row summary bar */}
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-2.5">
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
          className="flex min-w-0 cursor-pointer items-center gap-2 text-left text-[12.5px] text-ink-muted hover:text-ink"
        >
          <ChevronDown className={cn("size-3.5 shrink-0 text-ink-subtle transition-transform", !expanded && "-rotate-90")} />
          <span className="font-semibold text-ink">Project lanes</span>
          <span className="text-ink-subtle tabular-nums">
            {activeLanes.length} active
            {quietLanes > 0 ? `, ${quietLanes} quiet` : ""}
          </span>
          <span className="hidden text-line-strong sm:inline" aria-hidden="true">|</span>
          <span className="hidden tabular-nums sm:inline">
            <span className="font-medium text-ink">{openFindings}</span> open
          </span>
          <span className="hidden tabular-nums sm:inline">
            <span className="font-medium text-ok">{fixedFindings}</span> fixed
          </span>
          {typeof completionRate === "number" ? (
            <span className="hidden tabular-nums md:inline">
              <span className={cn("font-medium", completionRate >= 95 ? "text-ok" : "text-warn")}>
                {Math.round(completionRate)}%
              </span>{" "}
              completion
            </span>
          ) : null}
          <span className="hidden tabular-nums lg:inline">
            <span className="font-mono font-medium text-ink">{fmtUSD(monthSpendUsd)}</span>
            {monthBudgetUsd && monthBudgetUsd > 0 ? ` / ${fmtUSD(monthBudgetUsd)}` : " this month"}
          </span>
        </button>

        <div className="flex shrink-0 items-center gap-1.5">
          {expanded && quietLanes > 0 ? (
            <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => setShowQuiet((v) => !v)}>
              {showQuiet ? `Hide ${quietLanes} quiet` : `Show ${quietLanes} quiet`}
            </Button>
          ) : null}
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => onOpenStats("summary")}>
            Dashboard
          </Button>
        </div>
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

      {expanded ? (
        <div className="flex flex-col gap-1 border-t border-line px-3 py-2">
          {visible.length === 0 ? (
            <p className="px-2 py-2 text-[12.5px] text-ink-subtle">No active pull requests across connected projects right now.</p>
          ) : (
            visible.map((lane) => {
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
                    "grid w-full cursor-pointer grid-cols-[minmax(140px,220px)_1fr_auto] items-center gap-3 rounded-[9px] border px-2.5 py-2 text-left transition-colors duration-150 ease-[var(--ease-out)] max-sm:grid-cols-1 max-sm:gap-1.5",
                    selected
                      ? "border-ink bg-surface-inset"
                      : "border-transparent hover:border-line hover:bg-surface-hover",
                  )}
                >
                  <span className="truncate font-mono text-[12.5px] font-medium text-ink">{lane.fullName}</span>
                  <svg viewBox="0 0 240 10" className="h-2.5 w-full" aria-hidden="true">
                    <rect x="0" y="1" width="240" height="8" rx="4" fill="var(--surface-inset)" />
                    {attW > 0 ? (
                      <rect x="0" y="1" width={(attW * 240) / 100} height="8" rx="4" fill="var(--amber-brand)" />
                    ) : null}
                    {failW > 0 ? (
                      <rect
                        x={(attW * 240) / 100}
                        y="1"
                        width={Math.max(4, (failW * 240) / 100)}
                        height="8"
                        rx="2"
                        fill="var(--danger)"
                      />
                    ) : null}
                    {cleanW > 0 ? (
                      <rect
                        x={((attW + failW) * 240) / 100}
                        y="1"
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
                      <span className="rounded-full bg-amber-brand px-1.5 py-0.5 text-[11px] font-semibold leading-none text-[#171914]">
                        {lane.attentionPrs}
                      </span>
                    ) : null}
                    {lane.fixedFindings > 0 ? (
                      <span className="text-ok">{lane.fixedFindings} fixed</span>
                    ) : null}
                  </span>
                </button>
              );
            })
          )}
        </div>
      ) : null}
    </section>
  );
}

function ReviewRow({
  row,
  onOpen,
  onPrefetchDesk,
}: {
  row: OverviewPRRow;
  onOpen: () => void;
  onPrefetchDesk?: () => void;
}): React.ReactElement {
  const meta = verdictMeta(row);
  const isCli = row.source === "cli" || row.pullNumber === 0;
  return (
    <li>
      <button
        type="button"
        onClick={onOpen}
        onMouseEnter={onPrefetchDesk}
        onFocus={onPrefetchDesk}
        className="group flex w-full cursor-pointer items-center justify-between gap-4 px-4 py-3 text-left transition-colors duration-150 hover:bg-surface-hover max-sm:flex-col max-sm:items-start max-sm:gap-2"
      >
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2 text-[12px] text-ink-subtle">
            <span className={cn("size-2 shrink-0 rounded-full", meta.dot)} aria-hidden="true" />
            <span className="font-mono font-medium text-ink-muted">{row.fullName}</span>
            {isCli ? (
              <span className="inline-flex items-center gap-1 rounded border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">
                <Terminal className="size-3" /> CLI
              </span>
            ) : (
              <span className="font-mono tabular-nums">#{row.pullNumber}</span>
            )}
            {row.stack ? (
              <span className="inline-flex items-center gap-1 rounded border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">
                <Layers className="size-3" /> Stack {row.stack.index}/{row.stack.total}
              </span>
            ) : null}
            {row.riskLevel ? (
              <span className="rounded border border-line px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-ink-subtle">
                Risk L{row.riskLevel}
              </span>
            ) : null}
            {typeof row.linesChanged === "number" && row.linesChanged > 0 ? (
              <span className="font-mono text-[11px] tabular-nums text-ink-subtle">
                {row.linesChanged} lines
              </span>
            ) : null}
          </div>
          <p className="mt-1 truncate text-[14px] font-medium text-ink group-hover:underline group-hover:underline-offset-2">
            {row.title}
          </p>
          {row.author ? (
            <p className="mt-0.5 text-[12px] text-ink-subtle">@{row.author}</p>
          ) : null}
        </div>

        <div className="flex shrink-0 items-center gap-2.5 text-[12px] tabular-nums max-sm:w-full max-sm:justify-between">
          <div className="flex items-center gap-1.5">
            {row.openFindings > 0 ? (
              <span className="rounded-full border border-amber-border bg-amber-soft px-2 py-0.5 font-medium text-amber-ink">
                {row.openFindings} open
              </span>
            ) : null}
            {row.fixedFindings > 0 ? (
              <span className="rounded-full border border-ok-border bg-ok-soft px-2 py-0.5 font-medium text-ok">
                {row.fixedFindings} fixed
              </span>
            ) : null}
          </div>
          <div className="flex items-center gap-3">
            <span className={cn("min-w-[66px] text-right", meta.tone)}>{meta.label}</span>
            <span className="min-w-[56px] text-right text-ink-subtle">{formatRelativeTime(row.updatedAt)}</span>
          </div>
        </div>
      </button>
    </li>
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
  const [sourceTab, setSourceTab] = useState<SourceTab>(localMode ? "cli" : "prs");
  const [searchScope, setSearchScope] = useState<SearchScope>("title");
  const [query, setQuery] = useState("");
  const [authorFilter, setAuthorFilter] = useState("");
  const [suggestionFilter, setSuggestionFilter] = useState<SuggestionFilter>("all");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [copiedId, setCopiedId] = useState<string>("");

  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);

  const { prRows, cliRows } = useMemo(() => {
    const all = overview?.prs ?? [];
    const prs: OverviewPRRow[] = [];
    const cli: OverviewPRRow[] = [...(overview?.cliRuns ?? [])];
    const cliSeen = new Set(cli.map((r) => r.snapshotId));

    for (const row of all) {
      if (row.source === "cli" || row.pullNumber === 0) {
        if (!cliSeen.has(row.snapshotId)) {
          cli.push(row);
          cliSeen.add(row.snapshotId);
        }
      } else {
        prs.push(row);
      }
    }
    return { prRows: prs, cliRows: cli };
  }, [overview?.prs, overview?.cliRuns]);

  const authors = useMemo(() => {
    const set = new Set<string>();
    for (const r of [...prRows, ...cliRows]) {
      if (r.author && r.author.trim()) set.add(r.author.trim());
    }
    return [...set].sort();
  }, [prRows, cliRows]);

  const activeRows = sourceTab === "prs" ? prRows : cliRows;

  const filteredRows = useMemo(() => {
    const q = query.trim().toLowerCase();
    return activeRows.filter((row) => {
      if (statusFilter === "attention" && row.verdict !== "needs_attention") return false;
      if (statusFilter === "clean" && row.verdict !== "clean") return false;
      if (statusFilter === "incomplete" && row.state !== "incomplete") return false;
      if (statusFilter === "failed" && row.state !== "failed") return false;

      if (authorFilter && (row.author ?? "") !== authorFilter) return false;

      if (suggestionFilter === "has_open" && row.openFindings <= 0) return false;
      if (suggestionFilter === "fixed" && row.fixedFindings <= 0) return false;
      if (suggestionFilter === "clean" && (row.openFindings > 0 || row.verdict !== "clean")) return false;

      if (q) {
        if (searchScope === "number") {
          const clean = q.replace(/^#/, "");
          if (!String(row.pullNumber).includes(clean)) return false;
        } else if (searchScope === "author") {
          if (!(row.author ?? "").toLowerCase().includes(q.replace(/^@/, ""))) return false;
        } else {
          const hay = `${row.fullName} #${row.pullNumber} ${row.title}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
      }
      return true;
    });
  }, [activeRows, authorFilter, query, searchScope, statusFilter, suggestionFilter]);

  const reviewedTodayCount = useMemo(() => {
    if (typeof overview?.reviewedTodayCount === "number") return overview.reviewedTodayCount;
    return [...prRows, ...cliRows].filter((r) => r.reviewedToday || isSameDay(r.updatedAt)).length;
  }, [cliRows, overview?.reviewedTodayCount, prRows]);

  const skippedCount = useMemo(() => {
    if (typeof overview?.skippedCount === "number") return overview.skippedCount;
    return [...prRows, ...cliRows].filter((r) => Boolean(r.skipped)).length;
  }, [cliRows, overview?.skippedCount, prRows]);

  const needsAttentionCount = useMemo(() => {
    if (typeof overview?.needsAttentionCount === "number") return overview.needsAttentionCount;
    return [...prRows, ...cliRows].filter((r) => r.verdict === "needs_attention").length;
  }, [cliRows, overview?.needsAttentionCount, prRows]);

  const hasFilters = Boolean(query.trim() || authorFilter || projectFilter || suggestionFilter !== "all" || statusFilter !== "all");

  function clearFilters() {
    setQuery("");
    setAuthorFilter("");
    setSuggestionFilter("all");
    setStatusFilter("all");
    if (projectFilter) onProjectFilterChange("");
  }

  async function copySnippet(id: string, cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedId(id);
      onNotify(`Copied: ${cmd}`, "ok");
      window.setTimeout(() => setCopiedId((cur) => (cur === id ? "" : cur)), 1600);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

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
        <PageHead title="Action desk">
          Manual triage queue and patch tester. Switch to Watch for calm reading.
        </PageHead>

        <UnderlineTabs
          label="Action desk view"
          value={actTab}
          onChange={(v) => onActTabChange(v)}
          options={[
            { value: "queue", label: "Triage queue", testId: "act-tab-queue" },
            ...(canReview ? [{ value: "patch" as const, label: "Try a patch", testId: "act-tab-patch" }] : []),
          ]}
        />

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

  // WATCH mode: calm Reviews feed split into Pull requests and CLI.
  return (
    <div className="flex flex-col gap-4" data-testid="overview-page" data-lens="watch">
      <PageHead
        title="Reviews"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex flex-wrap items-center gap-1.5 text-[12px] tabular-nums" aria-label="Today summary">
              <span className="inline-flex items-center gap-1.5 rounded-full border border-line bg-surface px-2.5 py-1 text-ink-muted">
                <span>Reviewed today</span>
                <strong className="font-mono font-semibold text-ink">{reviewedTodayCount}</strong>
              </span>
              <span className="inline-flex items-center gap-1.5 rounded-full border border-line bg-surface px-2.5 py-1 text-ink-muted">
                <span>Skipped</span>
                <strong className="font-mono font-semibold text-ink">{skippedCount}</strong>
              </span>
              <span
                className={cn(
                  "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1",
                  needsAttentionCount > 0
                    ? "border-amber-border bg-amber-soft text-amber-ink"
                    : "border-line bg-surface text-ink-muted",
                )}
              >
                <span>Needs attention</span>
                <strong className="font-mono font-semibold">{needsAttentionCount}</strong>
              </span>
            </div>
            <Button variant="outline" size="sm" onClick={onRefresh} disabled={loading} data-testid="overview-refresh">
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
            </Button>
          </div>
        }
      >
        Pull request and CLI reviews across {activeRepos.length || overview?.lanes.length || 0} connected project{(activeRepos.length || overview?.lanes.length || 0) === 1 ? "" : "s"}.
      </PageHead>

      <UnderlineTabs
        label="Review source"
        value={sourceTab}
        onChange={setSourceTab}
        options={[
          { value: "prs", label: "Pull requests", count: prRows.length, testId: "reviews-tab-prs" },
          { value: "cli", label: "CLI", count: cliRows.length, testId: "reviews-tab-cli" },
        ]}
      />

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {/* Dismissible disconnect notices */}
      {(overview?.disconnectedRepos ?? []).map((repo) => (
        <div
          key={repo.repositoryId}
          data-testid={`disconnect-notice-${repo.fullName}`}
          className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-warn-border bg-warn-soft px-4 py-2 text-[13px] text-warn"
        >
          <span className="flex items-center gap-2">
            <AlertTriangle className="size-4 shrink-0" />
            <span>
              <strong>{repo.fullName}</strong> is no longer connected
              {repo.lastError ? ` (${repo.lastError})` : ""}. History stays under Settings -&gt; Repositories.
            </span>
          </span>
          <div className="flex items-center gap-1.5">
            <Button variant="outline" size="sm" className="h-7 text-xs" onClick={() => onOpenSettings("repositories")}>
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
          className="panel-interactive flex w-full cursor-pointer items-center justify-between gap-3 rounded-[12px] border border-line bg-surface px-4 py-2 text-left text-[13px] text-ink"
        >
          <span>
            <strong>{overview?.noisyRuleAlerts}</strong> rule{overview?.noisyRuleAlerts === 1 ? " is" : "s are"} generating low-action findings. Review under Settings -&gt; Review &amp; rules.
          </span>
          <ChevronRight className="size-4 shrink-0 text-ink-subtle" />
        </button>
      ) : null}

      {sourceTab === "cli" && localCaptureControls ? (
        <div className="flex flex-wrap items-center gap-2">{localCaptureControls}</div>
      ) : null}

      {/* Unified Filter Bar */}
      <div
        data-testid="overview-filter-bar"
        className="flex flex-wrap items-center gap-2"
      >
        <div className="flex min-w-[260px] flex-1 items-center rounded-lg border border-line-strong bg-surface pr-1 focus-within:border-ink sm:max-w-[460px]">
          <Search className="ml-2.5 size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={
              searchScope === "number"
                ? "Search by PR number..."
                : searchScope === "author"
                  ? "Search by author..."
                  : "Search by title or repository..."
            }
            className="h-9 flex-1 border-0 bg-transparent px-2 text-[13px] shadow-none focus-visible:outline-none"
            aria-label="Search reviews"
            data-testid="overview-search"
          />
          <div className="hidden items-center gap-0.5 rounded-md bg-surface-inset p-0.5 sm:flex" role="group" aria-label="Search field">
            {(["title", "number", "author"] as SearchScope[]).map((sc) => (
              <button
                key={sc}
                type="button"
                aria-pressed={searchScope === sc}
                onClick={() => setSearchScope(sc)}
                className={cn(
                  "cursor-pointer rounded px-1.5 py-0.5 text-[11px] font-medium capitalize transition-colors",
                  searchScope === sc
                    ? "bg-surface text-ink shadow-[0_0_0_1px_var(--line)]"
                    : "text-ink-subtle hover:text-ink",
                )}
              >
                {sc}
              </button>
            ))}
          </div>
        </div>

        <SelectField
          aria-label="Filter by repository"
          data-testid="overview-project-filter"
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

        <SelectField
          aria-label="Filter by author"
          value={authorFilter}
          onChange={(e) => setAuthorFilter(e.target.value)}
          className="h-9 text-[12.5px]"
        >
          <option value="">All authors</option>
          {authors.map((a) => (
            <option key={a} value={a}>
              @{a}
            </option>
          ))}
        </SelectField>

        <SelectField
          aria-label="Filter by suggestions"
          value={suggestionFilter}
          onChange={(e) => setSuggestionFilter(e.target.value as SuggestionFilter)}
          className="h-9 text-[12.5px]"
        >
          <option value="all">All suggestions</option>
          <option value="has_open">Has open</option>
          <option value="fixed">Has fixed</option>
          <option value="clean">Clean only</option>
        </SelectField>

        <SelectField
          aria-label="Filter by status"
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
          className="h-9 text-[12.5px]"
        >
          <option value="all">All statuses</option>
          <option value="attention">Needs attention</option>
          <option value="clean">Clean</option>
          <option value="incomplete">Incomplete</option>
          <option value="failed">Failed</option>
        </SelectField>

        {hasFilters ? (
          <Button variant="ghost" size="sm" className="h-9 px-2.5 text-xs" onClick={clearFilters}>
            Clear
          </Button>
        ) : null}
      </div>

      {/* Collapsible compact Project Lanes drawer */}
      {!localMode && sourceTab === "prs" ? (
        <ProjectLanesDrawer
          lanes={overview?.lanes ?? []}
          quietLanes={overview?.quietLanes ?? 0}
          projectFilter={projectFilter}
          onPickProject={onProjectFilterChange}
          openFindings={overview?.openFindings ?? 0}
          fixedFindings={overview?.fixedFindings ?? 0}
          completionRate={overview?.health?.completionRate}
          monthSpendUsd={overview?.monthSpendUsd ?? 0}
          monthBudgetUsd={overview?.monthBudgetUsd}
          onOpenStats={(t) => onOpenStats(t ?? "summary")}
        />
      ) : null}

      {loading && !overview ? (
        <div className="flex flex-col gap-2">
          <Skeleton className="h-16 w-full" />
          <Skeleton className="h-16 w-full" />
          <Skeleton className="h-16 w-full" />
        </div>
      ) : sourceTab === "prs" ? (
        <section className="panel overflow-hidden" aria-label="Pull request reviews" data-testid="overview-pr-list">
          {filteredRows.length === 0 ? (
            <EmptyState
              title={hasFilters ? "No pull requests match your filters" : "No pull requests reviewed yet"}
              action={
                hasFilters ? (
                  <Button variant="outline" size="sm" onClick={clearFilters}>
                    Clear filters
                  </Button>
                ) : (
                  <div className="flex flex-wrap gap-2">
                    <Button size="sm" onClick={() => onOpenSettings("repositories")}>
                      <GitPullRequest className="size-3.5" /> Connect repository
                    </Button>
                    <Button variant="outline" size="sm" onClick={() => setSourceTab("cli")}>
                      <Terminal className="size-3.5" /> Try CLI locally
                    </Button>
                  </div>
                )
              }
            >
              {hasFilters
                ? "Try clearing the search query or switching repository/status filters."
                : "Connect a GitHub, GitLab, Forgejo, Bitbucket, or Azure DevOps repository to review pull requests automatically."}
            </EmptyState>
          ) : (
            <ul className="divide-y divide-line">
              {filteredRows.map((row) => (
                <ReviewRow
                  key={`${row.repositoryId}-${row.snapshotId}`}
                  row={row}
                  onOpen={() => onOpenSnapshot(row.snapshotId, row.fullName)}
                  onPrefetchDesk={onPrefetchDesk}
                />
              ))}
            </ul>
          )}
        </section>
      ) : (
        <section className="panel overflow-hidden" aria-label="CLI reviews" data-testid="overview-cli-list">
          {filteredRows.length === 0 ? (
            <div className="p-6 sm:p-8">
              <div className="mx-auto flex max-w-2xl flex-col gap-5">
                <div className="flex flex-col items-center gap-2 text-center">
                  <span className="inline-flex size-10 items-center justify-center rounded-xl border border-line bg-surface-inset text-ink">
                    <Terminal className="size-5" />
                  </span>
                  <h2 className="text-[16px] font-semibold text-ink">
                    {hasFilters ? "No CLI reviews match your filters" : "Review locally from your terminal"}
                  </h2>
                  <p className="max-w-[54ch] text-[13px] text-ink-muted">
                    DiffOtter runs all 44 deterministic analyzers completely offline with zero outbound calls. Push local snapshots straight into this workspace with <span className="font-mono">diffotter</span>.
                  </p>
                </div>

                {hasFilters ? (
                  <div className="flex justify-center">
                    <Button variant="outline" size="sm" onClick={clearFilters}>
                      Clear filters
                    </Button>
                  </div>
                ) : (
                  <div className="grid gap-2">
                    {CLI_SNIPPETS.map((sn) => (
                      <div
                        key={sn.id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-line bg-surface-inset/70 px-3.5 py-2.5"
                      >
                        <div className="min-w-0">
                          <p className="text-[12px] text-ink-subtle">{sn.label}</p>
                          <code className="block truncate font-mono text-[12.5px] text-ink">{sn.cmd}</code>
                        </div>
                        <Button
                          variant="outline"
                          size="sm"
                          className="h-7 shrink-0 text-xs"
                          onClick={() => void copySnippet(sn.id, sn.cmd)}
                        >
                          {copiedId === sn.id ? (
                            <>
                              <Check className="size-3.5 text-ok" /> Copied
                            </>
                          ) : (
                            <>
                              <Copy className="size-3.5" /> Copy
                            </>
                          )}
                        </Button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          ) : (
            <ul className="divide-y divide-line">
              {filteredRows.map((row) => (
                <ReviewRow
                  key={`${row.repositoryId}-${row.snapshotId}`}
                  row={{ ...row, source: "cli" }}
                  onOpen={() => onOpenSnapshot(row.snapshotId, row.fullName)}
                  onPrefetchDesk={onPrefetchDesk}
                />
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}
