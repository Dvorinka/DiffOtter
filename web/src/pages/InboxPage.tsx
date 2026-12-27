import React, { useMemo, useState } from "react";
import { AlignJustify, ExternalLink, Eye, FolderGit2, RefreshCw, Rows3, Search } from "lucide-react";
import {
  api,
  ApiProblemError,
  type DiffFile,
  type Finding,
  type PullRequestRevision,
  type Repository,
  type SnapshotDiff,
  type SnapshotSummaryResponse,
} from "@/api/client";
import type { RouteKey } from "@/components/AppShell";
import { ChangeFlowDiagram } from "@/components/ChangeFlowDiagram";
import { Current, MiniCurrent } from "@/components/Current";
import { EmptyState, PageHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Dialog, DialogDescription, DialogHeader, DialogTitle, SheetContent } from "@/components/ui/dialog";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { Churn, RiskMeter, RunWord, SeverityBadge } from "@/components/StatusBadges";
import { asSentence, cn, formatRelativeTime, shortSha } from "@/lib/utils";
import { bySeverity, describeRun, laneOf, plural, type Lane } from "@/lib/verdict";
import { useEventStream } from "@/lib/useEventStream";

interface InboxPageProps {
  repositories: Repository[];
  projectFilter: string;
  onProjectFilterChange: (fullName: string) => void;
  workspace: string;
  defaultWorkspace: string;
  onResetWorkspace: () => void;
  revisions: PullRequestRevision[];
  loading: boolean;
  error: ApiProblemError | Error | null;
  onRefresh: (silent?: boolean) => void;
  onOpenRevision: (rev: PullRequestRevision, repoFullName: string, target?: { file?: string; finding?: string }) => void;
  onPrefetchDesk?: () => void;
  onNavigate?: (route: RouteKey) => void;
  onOpenSetup?: () => void;
  dark: boolean;
  sampleData: boolean;
  localMode?: boolean;
  localAutoRefresh?: boolean;
}

/** Full detail fetched only for the single open hero row (for exact line positions). */
interface RowDetail {
  diff: SnapshotDiff;
  findings: Finding[];
  read: Set<string>;
}

function ribbonToMiniData(rev: PullRequestRevision): { files: DiffFile[]; findings: Finding[]; read: Set<string> } | null {
  const files = rev.ribbon?.files;
  if (!files || files.length === 0) return null;
  const miniFiles: DiffFile[] = files.map((f) => ({
    path: f.path,
    status: f.status as DiffFile["status"],
    binary: f.binary,
    added: f.added,
    deleted: f.deleted,
    hunks: [],
  }));
  const miniFindings: Finding[] = [];
  const read = new Set<string>();
  for (const f of files) {
    if (f.reviewed) read.add(f.path);
    if (f.findingsCount > 0 && f.worstSeverity) {
      miniFindings.push({
        id: `rib-${rev.snapshotId}-${f.path}`,
        runId: rev.latestRun?.id ?? "",
        severity: f.worstSeverity as Finding["severity"],
        category: "",
        message: "",
        evidence: [{ path: f.path, side: "new", startLine: 1, endLine: 1 }],
        suppressed: false,
        disposition: "open",
        createdAt: "",
      });
    }
  }
  return { files: miniFiles, findings: miniFindings, read };
}

const LANES: Array<{ key: Lane; title: string; hint: string }> = [
  { key: "you", title: "Needs you", hint: "A finding to decide, or a run that could not vouch for the patch." },
  { key: "machine", title: "Waiting on the machine", hint: "Nothing to do until these finish." },
  { key: "settled", title: "Settled", hint: "Clean, replaced by a newer commit, or canceled." },
];

const FILTER_NAMES: Record<string, string> = {
  attention: "needs attention",
  pending: "pending",
  issues: "incomplete",
  clean: "clean",
  history: "history",
};

type StateTab = "all" | "attention" | "pending" | "issues" | "history" | "clean";

interface PeekState {
  rev: PullRequestRevision;
  loading: boolean;
  summary: SnapshotSummaryResponse | null;
  diff: SnapshotDiff | null;
  findings: Finding[];
  read: Set<string>;
}

export function InboxPage({
  repositories,
  projectFilter,
  onProjectFilterChange,
  workspace,
  defaultWorkspace,
  onResetWorkspace,
  revisions,
  loading,
  error,
  onRefresh,
  onOpenRevision,
  onPrefetchDesk,
  onNavigate,
  onOpenSetup,
  dark,
  sampleData,
  localMode = false,
  localAutoRefresh = false,
}: InboxPageProps): React.ReactElement {
  const [tab, setTab] = useState<StateTab>("all");
  const [search, setSearch] = useState("");
  const [completeOnly, setCompleteOnly] = useState<"all" | "complete" | "incomplete">("all");
  const [viewMode, setViewMode] = useState<"cards" | "compact">("cards");
  const [focusedIdx, setFocusedIdx] = useState(0);
  const [peek, setPeek] = useState<PeekState | null>(null);
  const [heroDetail, setHeroDetail] = useState<Record<string, RowDetail>>({});

  const repoNameById = useMemo(() => new Map(repositories.map((r) => [r.id, r.fullName])), [repositories]);
  const repoNameOf = React.useCallback(
    (rev: PullRequestRevision) => {
      const stored = repoNameById.get(rev.repositoryId);
      if (stored) return stored;
      const fromUrl = rev.prUrl?.match(/github\.com\/([^/]+\/[^/]+)\/pull\//)?.[1];
      return fromUrl ? decodeURIComponent(fromUrl) : "";
    },
    [repoNameById],
  );
  const scopedRevisions = useMemo(
    () => (projectFilter ? revisions.filter((rev) => repoNameOf(rev) === projectFilter) : revisions),
    [projectFilter, repoNameOf, revisions],
  );
  const projectCounts = useMemo(() => {
    const countsByProject = new Map<string, number>();
    for (const rev of revisions) {
      const name = repoNameOf(rev);
      if (name) countsByProject.set(name, (countsByProject.get(name) ?? 0) + 1);
    }
    return countsByProject;
  }, [repoNameOf, revisions]);
  const uniqueRepositories = useMemo(() => {
    const seen = new Set<string>();
    return [...repositories]
      .sort((a, b) => Number(b.accessState === "active") - Number(a.accessState === "active"))
      .filter((r) => {
        if (seen.has(r.fullName)) return false;
        seen.add(r.fullName);
        return true;
      });
  }, [repositories]);
  const projectsWithPulls = useMemo(
    () =>
      uniqueRepositories
        .filter((r) => projectCounts.has(r.fullName))
        .sort(
          (a, b) =>
            (projectCounts.get(b.fullName) ?? 0) - (projectCounts.get(a.fullName) ?? 0) ||
            a.fullName.localeCompare(b.fullName),
        ),
    [projectCounts, uniqueRepositories],
  );
  const quietProjects = useMemo(
    () =>
      uniqueRepositories
        .filter((r) => !projectCounts.has(r.fullName) && r.accessState === "active")
        .sort((a, b) => a.fullName.localeCompare(b.fullName)),
    [projectCounts, uniqueRepositories],
  );

  const prKey = React.useCallback(
    (rev: PullRequestRevision) => `${rev.repositoryId}:${rev.pullRequestNumber}`,
    [],
  );
  const latestByPR = useMemo(() => {
    const map = new Map<string, string>();
    const sorted = [...revisions].sort(
      (a, b) => Date.parse(b.createdAt ?? "") - Date.parse(a.createdAt ?? ""),
    );
    for (const rev of sorted) {
      const key = prKey(rev);
      if (!map.has(key)) {
        map.set(key, rev.snapshotId);
      }
    }
    return map;
  }, [prKey, revisions]);

  const counts = useMemo(() => {
    let attention = 0;
    let pending = 0;
    let issues = 0;
    let clean = 0;
    let history = 0;
    for (const rev of scopedRevisions) {
      const st = rev.latestRun?.state;
      const v = rev.latestRun?.verdict;
      if (st === "completed" && v === "needs_attention") attention++;
      else if (st === "completed" && v === "clean") clean++;
      else if (st === "pending") pending++;
      else if (st === "incomplete" || st === "failed") issues++;
      else history++;
    }
    return { attention, pending, issues, clean, history };
  }, [scopedRevisions]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    const order: Lane[] = ["you", "machine", "settled"];
    const kept = scopedRevisions.filter((rev) => {
      const st = rev.latestRun?.state;
      const v = rev.latestRun?.verdict;
      if (tab === "attention" && !(st === "completed" && v === "needs_attention")) return false;
      if (tab === "pending" && st !== "pending") return false;
      if (tab === "issues" && !(st === "incomplete" || st === "failed")) return false;
      if (tab === "history" && !(st === "superseded" || st === "canceled")) return false;
      if (tab === "clean" && !(st === "completed" && v === "clean")) return false;
      if (completeOnly === "complete" && !rev.complete) return false;
      if (completeOnly === "incomplete" && rev.complete) return false;
      if (q) {
        const hay = `${repoNameOf(rev)} #${rev.pullRequestNumber} ${rev.prTitle ?? ""} ${rev.prAuthor ?? ""} ${rev.headRef ?? ""} ${rev.baseRef ?? ""} ${rev.head} ${rev.base} ${st ?? ""} ${v ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
    // Lane order, so j and k move the way the list reads.
    return order.flatMap((lane) => kept.filter((rev) => laneOf(rev) === lane));
  }, [completeOnly, repoNameOf, scopedRevisions, search, tab]);

  // Fetch full line positions only for the single hero row in "Needs you" (no N*3 waterfall).
  const heroRevId = useMemo(
    () => scopedRevisions.find((r) => laneOf(r) === "you" && r.complete)?.snapshotId ?? "",
    [scopedRevisions],
  );
  const heroRunId = useMemo(
    () => scopedRevisions.find((r) => r.snapshotId === heroRevId)?.latestRun?.id ?? "",
    [heroRevId, scopedRevisions],
  );

  React.useEffect(() => {
    if (!heroRevId) return;
    let live = true;
    void Promise.all([
      api.getSnapshotDiff(heroRevId, workspace),
      heroRunId ? api.listFindings(heroRunId, { workspace }).then((r) => r.findings) : [],
      api.listFileReviews(heroRevId, workspace).then((r) => r.fileReviews),
    ])
      .then(([diff, findings, reviews]) => {
        if (!live) return;
        const read = new Set(reviews.filter((r) => r.reviewed).map((r) => r.path));
        setHeroDetail({ [heroRevId]: { diff, findings, read } });
      })
      .catch(() => {
        // Fallback ribbon data from /pulls stays visible.
      });
    return () => {
      live = false;
    };
  }, [heroRevId, heroRunId, workspace]);

  // Live invalidation stream while runs are pending or local auto-refresh is on;
  // exponential backoff fallback owns refresh when SSE is unavailable.
  const hasPendingRevisions = revisions.some((r) => r.latestRun?.state === "pending");
  useEventStream({
    workspace: workspace || defaultWorkspace,
    active: hasPendingRevisions || Boolean(localMode && localAutoRefresh),
    watch: Boolean(localMode && localAutoRefresh),
    onEvent: (event) => {
      if (
        event.type === "snapshot.captured" ||
        event.type === "snapshot.updated" ||
        event.type === "run.updated" ||
        event.type === "finding.disposition.updated" ||
        event.type === "local.checkout.changed"
      ) {
        onRefresh(true);
      }
    },
    onFallback: () => onRefresh(true),
  });

  const openPeek = React.useCallback(async (rev: PullRequestRevision) => {
    setPeek({ rev, loading: true, summary: null, diff: null, findings: [], read: new Set() });
    const [summary, diff, findings, read] = await Promise.all([
      api.getSnapshotSummary(rev.snapshotId, workspace).catch(() => null),
      api.getSnapshotDiff(rev.snapshotId, workspace).catch(() => null),
      rev.latestRun?.id
        ? api.listFindings(rev.latestRun.id, { workspace }).then((r) => r.findings).catch(() => [])
        : [],
      api
        .listFileReviews(rev.snapshotId, workspace)
        .then((r) => new Set(r.fileReviews.filter((f) => f.reviewed).map((f) => f.path)))
        .catch(() => new Set<string>()),
    ]);
    setPeek((cur) =>
      cur?.rev.snapshotId === rev.snapshotId ? { rev, loading: false, summary, diff, findings, read } : cur,
    );
  }, [workspace]);

  React.useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT")) {
        return;
      }
      if (target?.closest?.('button[aria-haspopup="listbox"], [data-select-popover]')) return;
      if (e.key === "j") {
        e.preventDefault();
        setFocusedIdx((prev) => Math.min(filtered.length - 1, prev + 1));
      } else if (e.key === "k") {
        e.preventDefault();
        setFocusedIdx((prev) => Math.max(0, prev - 1));
      } else if (e.key === "Enter" && !peek && filtered[focusedIdx]) {
        const rev = filtered[focusedIdx];
        if (rev) onOpenRevision(rev, repoNameOf(rev));
      } else if (e.key === " " && !peek && filtered[focusedIdx]) {
        e.preventDefault();
        const rev = filtered[focusedIdx];
        if (rev) void openPeek(rev);
      } else if (e.key === "r") {
        onRefresh();
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [filtered, focusedIdx, onOpenRevision, onRefresh, openPeek, peek, repoNameOf]);

  const activeRepo = repositories.find((r) => r.fullName === projectFilter);
  const denied = error instanceof ApiProblemError && error.status === 403;
  const laneCount = (lane: Lane) => scopedRevisions.filter((r) => laneOf(r) === lane).length;
  const compact = viewMode === "compact";
  const nameOf = (rev: PullRequestRevision) =>
    localMode ? rev.prTitle || "Local changes" : rev.prTitle || `Pull request #${rev.pullRequestNumber}`;

  function openFromPeek() {
    if (!peek) return;
    const target = peek.rev;
    setPeek(null);
    onOpenRevision(target, repoNameOf(target));
  }

  function resetFilters() {
    setTab("all");
    setSearch("");
    setCompleteOnly("all");
    if (projectFilter) onProjectFilterChange("");
  }

  function lineFor(rev: PullRequestRevision, detail: RowDetail | undefined) {
    return describeRun({
      state: rev.latestRun?.state,
      verdict: rev.latestRun?.verdict,
      complete: rev.complete,
      reason: rev.incompleteReasons?.[0],
      findings: detail?.findings ?? [],
      unread: detail?.diff.files.filter((f) => !f.binary && !detail.read.has(f.path)).length,
    });
  }

  function renderRow(rev: PullRequestRevision) {
    const idx = filtered.indexOf(rev);
    const detail = heroDetail[rev.snapshotId];
    const ribbonData = ribbonToMiniData(rev);
    const line = lineFor(rev, detail);
    const cov = rev.coverage;
    const older = !localMode && latestByPR.get(prKey(rev)) !== rev.snapshotId;

    // The first thing waiting on you opens up: the whole river, ready to step into anywhere.
    if (idx === 0 && !compact && laneOf(rev) === "you" && detail && detail.diff.files.length > 0) {
      const read = new Map([...detail.read].map((path) => [path, true]));
      return (
        <div
          key={rev.snapshotId}
          role="listitem"
          data-testid={`revision-row-${rev.snapshotId}`}
          onClick={() => onOpenRevision(rev, repoNameOf(rev))}
          onMouseEnter={() => {
            setFocusedIdx(idx);
            onPrefetchDesk?.();
          }}
          className={cn(
            "flex cursor-pointer flex-col gap-3 px-4 pb-4 pt-4 sm:px-5 sm:pt-5",
            idx === focusedIdx && "shadow-[inset_2px_0_0_var(--ink)]",
          )}
        >
          <div className="flex flex-wrap items-start justify-between gap-x-8 gap-y-3">
            <div className="min-w-0 max-w-[66ch]">
              <p className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[13px] text-ink-subtle">
                {repoNameOf(rev) ? (
                  <span className="rounded-md bg-surface-inset px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">
                    {repoNameOf(rev)}
                  </span>
                ) : null}
                <span className="font-medium text-ink-muted">
                  {localMode ? nameOf(rev) : `#${rev.pullRequestNumber} ${rev.prTitle || ""}`.trim()}
                </span>
                {rev.prAuthor ? <span>@{rev.prAuthor}</span> : null}
                {rev.headRef ? (
                  <span className="font-mono text-[11.5px]">
                    {rev.headRef}{rev.baseRef ? ` -> ${rev.baseRef}` : ""}
                  </span>
                ) : null}
                <span className="font-mono text-xs">{shortSha(rev.head).slice(0, 8)}</span>
                <span>{formatRelativeTime(rev.createdAt)}</span>
                {rev.prUrl ? (
                  <a
                    href={rev.prUrl}
                    target="_blank"
                    rel="noreferrer"
                    aria-label="Open on GitHub"
                    onClick={(e) => e.stopPropagation()}
                    className="inline-flex items-center text-ink-subtle hover:text-ink"
                  >
                    <ExternalLink className="size-3.5" />
                  </a>
                ) : null}
              </p>
              <h3 className="mt-0.5 text-[19px] font-semibold leading-snug tracking-[-0.015em] text-ink">{line.headline}</h3>
              <p className="text-sm text-ink-muted">{line.detail}</p>
            </div>
            <div className="flex items-center gap-2 max-sm:order-last max-sm:w-full">
              <Button className="max-sm:flex-1" data-testid="inbox-start-btn">
                {detail.read.size > 0 ? "Carry on reading" : "Start reading"}
              </Button>
              <Button
                variant="outline"
                data-testid={`peek-row-${rev.snapshotId}`}
                aria-label={`Peek at ${nameOf(rev)}`}
                onClick={(e) => {
                  e.stopPropagation();
                  void openPeek(rev);
                }}
              >
                <Eye className="size-4" />
                Peek
              </Button>
            </div>
            <div className="w-full cursor-default" onClick={(e) => e.stopPropagation()}>
              <Current
                leaves
                files={detail.diff.files}
                findings={detail.findings}
                reviewed={read}
                onSelectFile={(file) => onOpenRevision(rev, repoNameOf(rev), { file })}
                onSelectFinding={(f) => onOpenRevision(rev, repoNameOf(rev), { finding: f.id })}
              />
            </div>
          </div>
        </div>
      );
    }

    const rowMini = detail && detail.diff.files.length > 0
      ? { files: detail.diff.files, findings: detail.findings, read: detail.read }
      : ribbonData;

    return (
      <div
        key={rev.snapshotId}
        role="listitem"
        data-testid={`revision-row-${rev.snapshotId}`}
        onClick={() => onOpenRevision(rev, repoNameOf(rev))}
        onMouseEnter={() => {
          setFocusedIdx(idx);
          onPrefetchDesk?.();
        }}
        className={cn(
          "group relative grid cursor-pointer items-center gap-x-6 gap-y-2 px-4 transition-colors duration-100",
          "grid-cols-[minmax(0,1fr)_auto] lg:grid-cols-[minmax(0,260px)_minmax(0,1fr)_minmax(0,220px)_auto]",
          compact ? "py-2" : "py-3.5",
          idx === focusedIdx && "bg-surface-hover shadow-[inset_2px_0_0_var(--ink)]",
        )}
      >
        <div className="min-w-0">
          <div className="flex items-center gap-1.5">
            {repoNameOf(rev) ? (
              <span className="shrink-0 rounded-md bg-surface-inset px-1.5 py-0.5 font-mono text-[10.5px] text-ink-subtle">
                {repoNameOf(rev)}
              </span>
            ) : null}
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onOpenRevision(rev, repoNameOf(rev));
              }}
              className="block max-w-full cursor-pointer truncate text-left text-[15px] font-semibold tracking-[-0.01em] text-ink"
              title={nameOf(rev)}
            >
              {localMode ? nameOf(rev) : `#${rev.pullRequestNumber} ${rev.prTitle || ""}`.trim()}
            </button>
            {rev.prUrl ? (
              <a
                href={rev.prUrl}
                target="_blank"
                rel="noreferrer"
                aria-label="Open on GitHub"
                onClick={(e) => e.stopPropagation()}
                className="shrink-0 text-ink-subtle hover:text-ink"
              >
                <ExternalLink className="size-3.5" />
              </a>
            ) : null}
          </div>
          {compact ? null : (
            <div className="truncate text-xs text-ink-subtle">
              {rev.prAuthor ? `@${rev.prAuthor}, ` : ""}
              <span className="font-mono">{shortSha(rev.head).slice(0, 8)}</span>
              {older ? ", older commit" : ""}, {formatRelativeTime(rev.createdAt)}
            </div>
          )}
        </div>

        <p className={cn("col-span-2 text-sm text-ink-muted lg:col-span-1", compact && "truncate")}>
          <span className="font-medium text-ink">{line.headline}</span> {compact ? null : line.detail}
        </p>

        <div className="col-span-2 min-w-0 lg:col-span-1">
          {rowMini && rowMini.files.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              <MiniCurrent files={rowMini.files} findings={rowMini.findings} reviewed={rowMini.read} />
              {compact ? null : (
                <span className="text-xs text-ink-subtle tabular-nums">
                  {rowMini.read.size} of {plural(rowMini.files.filter((f) => !f.binary).length, "file")} read
                </span>
              )}
            </div>
          ) : cov && cov.filesSeen > 0 ? (
            <span className="text-xs text-ink-subtle tabular-nums">
              {cov.filesAnalyzed} of {plural(cov.filesSeen, "file")} checked
            </span>
          ) : null}
        </div>

        <button
          type="button"
          data-testid={`peek-row-${rev.snapshotId}`}
          aria-label={`Peek at ${nameOf(rev)}`}
          onClick={(e) => {
            e.stopPropagation();
            void openPeek(rev);
          }}
          className="col-start-2 row-start-1 inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[13px] font-medium text-ink-subtle hover:bg-surface hover:text-ink lg:col-start-auto lg:row-start-auto"
        >
          <Eye className="size-4" />
          <span className="max-sm:sr-only">Peek</span>
        </button>
      </div>
    );
  }

  const you = laneCount("you");
  const machine = laneCount("machine");
  const peekLine = peek
    ? describeRun({
        state: peek.rev.latestRun?.state,
        verdict: peek.rev.latestRun?.verdict,
        complete: peek.rev.complete,
        reason: peek.rev.incompleteReasons?.[0],
        findings: peek.findings,
        unread: peek.diff?.files.filter((f) => !f.binary && !peek.read.has(f.path)).length,
      })
    : null;

  return (
    <div className="flex flex-col gap-6" data-testid="inbox-page">
      <PageHead
        title="Overview"
        actions={
          <>
            <Button variant="outline" onClick={() => onRefresh()} data-testid="inbox-refresh-btn" className="max-sm:hidden">
              <RefreshCw className="size-3.5" />
              Refresh
            </Button>
            {localMode && scopedRevisions[0] ? (
              <Button
                onClick={() => {
                  const first = scopedRevisions[0];
                  if (first) onOpenRevision(first, repoNameOf(first));
                }}
              >
                Read local changes
              </Button>
            ) : onNavigate ? (
              <Button variant="outline" onClick={() => onNavigate("workbench")} className="max-sm:hidden">
                Check a patch
              </Button>
            ) : null}
          </>
        }
      >
        {loading || error || revisions.length === 0 ? null : (
          <>
            <strong className="font-semibold text-ink">
              {you === 0 ? "Nothing needs you." : `${you} ${you === 1 ? "snapshot needs" : "snapshots need"} you.`}
            </strong>{" "}
            {machine > 0 ? `${machine} ${machine === 1 ? "is" : "are"} still running.` : "Nothing is running."}
            {" "}
            <span data-testid="overview-scope">
              {projectFilter
                ? `Showing ${projectFilter}.`
                : `${projectsWithPulls.length} ${projectsWithPulls.length === 1 ? "project has" : "projects have"} pull requests; ${uniqueRepositories.length} connected.`}
            </span>
            {sampleData ? <span className="lg:hidden"> This is sample data.</span> : null}
          </>
        )}
      </PageHead>

      {activeRepo?.accessState === "inactive" ? (
        <Alert variant="amber" data-testid="inactive-repo-alert">
          <p className="font-semibold">DiffOtter has lost access to {activeRepo.fullName}</p>
          <p className="text-[13px] text-ink-muted">
            {asSentence(activeRepo.lastError) || "The installation is suspended or removed."} Old snapshots stay readable. New reviews are paused.
          </p>
        </Alert>
      ) : null}

      {denied || revisions.length === 0 ? null : (
        <div className="flex flex-wrap items-center justify-between gap-3 max-sm:gap-2">
          <Segmented
            className="max-sm:-mx-4 max-sm:max-w-none max-sm:rounded-none max-sm:px-4"
            label="Show"
            value={tab}
            onChange={(v) => {
              setTab(v === tab ? "all" : v);
              setFocusedIdx(0);
            }}
            options={(
              [
                ["all", "All", scopedRevisions.length],
                ["attention", "Needs attention", counts.attention],
                ["pending", "Pending", counts.pending],
                ["issues", "Incomplete", counts.issues],
                ["clean", "Clean", counts.clean],
                ["history", "History", counts.history],
              ] as Array<[StateTab, string, number]>
            ).map(([value, label, n]) => ({
              value,
              testId: `spectrum-${value}`,
              label: (
                <>
                  {label} <span className="font-normal tabular-nums text-ink-subtle">{n}</span>
                </>
              ),
            }))}
          />
          <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
            <SelectField
              aria-label="Filter by project"
              data-testid="project-filter"
              searchable
              icon={<FolderGit2 className="size-3.5" />}
              wrapperClassName="w-full sm:w-[230px]"
              value={projectFilter}
              onChange={(e) => {
                onProjectFilterChange(e.target.value);
                setFocusedIdx(0);
              }}
            >
              <option value="">All projects</option>
              {projectsWithPulls.length > 0 ? (
                <optgroup label={`With pull requests (${projectsWithPulls.length})`}>
                  {projectsWithPulls.map((r) => (
                    <option key={r.id} value={r.fullName}>
                      {`${r.fullName} (${projectCounts.get(r.fullName) ?? 0})`}
                    </option>
                  ))}
                </optgroup>
              ) : null}
              {quietProjects.length > 0 ? (
                <optgroup label={`Connected, no pull requests yet (${quietProjects.length})`}>
                  {quietProjects.map((r) => (
                    <option key={r.id} value={r.fullName}>
                      {r.fullName}
                    </option>
                  ))}
                </optgroup>
              ) : null}
            </SelectField>
            <div className="relative min-w-0 flex-1 sm:w-44 sm:flex-none">
              <Search className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-subtle" />
              <Input
                value={search}
                onChange={(e) => {
                  setSearch(e.target.value);
                  setFocusedIdx(0);
                }}
                placeholder="Number or commit"
                aria-label="Filter by pull request number or commit"
                className="h-8 pl-8 text-[13px]"
                data-testid="inbox-search"
              />
            </div>
            <SelectField
              wrapperClassName="max-sm:hidden"
              aria-label="Filter by capture"
              value={completeOnly}
              onChange={(e) => setCompleteOnly(e.target.value as "all" | "complete" | "incomplete")}
            >
              <option value="all">Any capture</option>
              <option value="complete">Complete</option>
              <option value="incomplete">Incomplete</option>
            </SelectField>
            <Segmented
              label="Density"
              value={viewMode}
              onChange={setViewMode}
              options={[
                { value: "cards", ariaLabel: "Card view", label: <Rows3 className="size-4" /> },
                { value: "compact", ariaLabel: "Compact view", testId: "inbox-view-compact", label: <AlignJustify className="size-4" /> },
              ]}
            />
          </div>
        </div>
      )}

      {loading ? (
        <div className="panel flex flex-col gap-5 p-4" data-testid="inbox-loading" aria-label="Loading snapshots">
          {[0, 1, 2].map((i) => (
            <div key={i} className="flex items-center gap-6">
              <Skeleton className="h-9 w-44" />
              <Skeleton className="h-4 flex-1" />
              <Skeleton className="hidden h-2 w-52 md:block" />
            </div>
          ))}
        </div>
      ) : denied ? (
        <div className="panel">
          <EmptyState
            dark={dark}
            testId="inbox-denied"
            title="This workspace cannot read that repository"
            action={
              <Button onClick={onResetWorkspace} data-testid="recover-workspace-btn">
                {workspace === defaultWorkspace ? "Back to your repositories" : `Return to ${defaultWorkspace} workspace`}
              </Button>
            }
          >
            <p>{asSentence(error.detail)}</p>
            <p className="pt-2 text-xs text-ink-subtle">
              Status 403 in workspace {workspace}. <span className="break-all font-mono">{error.instance}</span>
            </p>
          </EmptyState>
        </div>
      ) : error ? (
        <Alert variant="danger">
          <p className="font-semibold">The inbox did not load</p>
          <p className="text-[13px] text-ink-muted">{error.message}</p>
          <div className="pt-2">
            <Button variant="outline" size="sm" onClick={() => onRefresh()}>
              Try again
            </Button>
          </div>
        </Alert>
      ) : filtered.length === 0 ? (
        <div className="panel">
          <EmptyState
            dark={dark}
            testId="inbox-empty"
            title={
              revisions.length === 0
                ? "Nothing to read yet"
                : scopedRevisions.length === 0
                  ? projectFilter
                    ? `No pull requests in ${projectFilter} yet`
                    : "No pull requests yet"
                  : tab === "all"
                    ? "No match"
                    : `No ${FILTER_NAMES[tab]} snapshots`
            }
            action={
              <>
                {revisions.length > 0 || projectFilter ? (
                  <Button variant="outline" onClick={resetFilters}>
                    Show all
                  </Button>
                ) : null}
                {revisions.length === 0 && onNavigate ? (
                  <Button onClick={() => onNavigate("workbench")}>Check a patch</Button>
                ) : null}
                {revisions.length === 0 && !sampleData && !localMode && onOpenSetup ? (
                  <Button variant="outline" onClick={onOpenSetup}>
                    Open Setup
                  </Button>
                ) : null}
              </>
            }
          >
            {revisions.length === 0
              ? "No snapshots yet. They arrive when a pull request opens, or you can check a patch by hand."
              : scopedRevisions.length === 0 && projectFilter
                ? `${projectFilter} is connected but has no snapshots yet. They arrive when a pull request opens, or you can check a patch by hand.`
                : "Clear the filter to see the rest."}
          </EmptyState>
        </div>
      ) : (
        <div data-testid="inbox-list" className="flex flex-col gap-7">
          {LANES.map((lane) => {
            const rows = filtered.filter((r) => laneOf(r) === lane.key);
            if (rows.length === 0) return null;
            return (
              <section key={lane.key} aria-label={lane.title} className="flex flex-col gap-2">
                <div className="flex flex-wrap items-baseline gap-x-3 px-1">
                  <h2 className="text-[15px] font-semibold text-ink">
                    {lane.title} <span className="font-normal tabular-nums text-ink-subtle">{rows.length}</span>
                  </h2>
                  <span className="text-[13px] text-ink-subtle">{lane.hint}</span>
                </div>
                <div role="list" className="panel divide-y divide-line overflow-hidden">
                  {rows.map(renderRow)}
                </div>
              </section>
            );
          })}
        </div>
      )}

      <Dialog open={Boolean(peek)} onOpenChange={(open) => { if (!open) setPeek(null); }}>
        <SheetContent side="right" className="w-[min(94vw,42rem)] p-0" data-testid="inbox-peek-sheet">
          {peek && peekLine ? (
            <>
              <DialogHeader className="gap-1.5 border-b border-line px-5 pb-4 pt-5">
                <DialogTitle>{nameOf(peek.rev)}</DialogTitle>
                <DialogDescription className="pr-6 text-sm">
                  {peek.loading ? (
                    "Loading"
                  ) : (
                    <>
                      <strong className="font-semibold text-ink">{peekLine.headline}</strong> {peekLine.detail}
                    </>
                  )}
                </DialogDescription>
              </DialogHeader>

              <div className="flex flex-1 flex-col gap-6 overflow-y-auto px-5 py-5">
                {peek.loading ? (
                  <>
                    <Skeleton className="h-3 w-full" />
                    <Skeleton className="h-28 w-full" />
                    <Skeleton className="h-52 w-full" />
                  </>
                ) : (
                  <>
                    {peek.diff && peek.diff.files.length > 0 ? (
                      <MiniCurrent files={peek.diff.files} findings={peek.findings} reviewed={peek.read} className="h-3 shrink-0" />
                    ) : null}

                    <section className="flex flex-col gap-2">
                      <h3 className="text-sm font-semibold text-ink">Findings</h3>
                      {peek.findings.length === 0 ? (
                        <p className="text-sm text-ink-muted">
                          {peek.rev.latestRun?.state === "completed" ? "None in this run." : "None yet. The run has not completed."}
                        </p>
                      ) : (
                        <ul className="flex flex-col divide-y divide-line">
                          {[...peek.findings].sort(bySeverity).slice(0, 5).map((f) => (
                            <li key={f.id} className="flex flex-col gap-0.5 py-2.5 first:pt-0">
                              <div className="flex items-center justify-between gap-3">
                                <SeverityBadge severity={f.severity} />
                                <span className="truncate font-mono text-xs text-ink-subtle">
                                  {f.evidence[0]?.path}:{f.evidence[0]?.startLine}
                                </span>
                              </div>
                              <p className="text-sm text-ink">{f.message}</p>
                            </li>
                          ))}
                        </ul>
                      )}
                      {peek.findings.length > 5 ? (
                        <p className="text-[13px] text-ink-subtle">{peek.findings.length - 5} more when you open it.</p>
                      ) : null}
                    </section>

                    {peek.summary ? (
                      <section className="flex flex-col gap-2">
                        <div className="flex flex-wrap items-center justify-between gap-3">
                          <h3 className="text-sm font-semibold text-ink">What changed</h3>
                          <span className="flex items-center gap-4 text-[13px]">
                            <RiskMeter score={peek.summary.riskScore} level={peek.summary.riskLevel} />
                            <Churn added={peek.summary.totalAdded} deleted={peek.summary.totalDeleted} />
                          </span>
                        </div>
                        {peek.summary.walkthrough.map((line, i) => (
                          <p key={i} className="text-sm text-ink-muted">{line}</p>
                        ))}
                      </section>
                    ) : null}

                    {peek.diff && peek.diff.files.length > 0 ? (
                      <ChangeFlowDiagram
                        compact
                        title={nameOf(peek.rev)}
                        baseSha={peek.rev.base}
                        headSha={peek.rev.head}
                        riskLevel={peek.summary?.riskLevel ?? "low"}
                        riskScore={peek.summary?.riskScore ?? 1}
                        files={peek.diff.files}
                        findings={peek.findings}
                        onSelectFile={openFromPeek}
                      />
                    ) : null}
                  </>
                )}
              </div>

              <div className="flex items-center justify-between gap-2 border-t border-line px-5 py-3">
                <RunWord state={peek.rev.latestRun?.state} verdict={peek.rev.latestRun?.verdict} />
                <Button data-testid="peek-open-desk-btn" onClick={openFromPeek}>
                  Open
                </Button>
              </div>
            </>
          ) : null}
        </SheetContent>
      </Dialog>
    </div>
  );
}
