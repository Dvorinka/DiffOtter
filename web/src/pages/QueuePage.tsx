import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, ChevronUp, Clock, RefreshCw, ShieldAlert, ShieldQuestion } from "lucide-react";
import {
  api,
  type QueueItem,
  type Repository,
  type WorkspaceQueueResponse,
} from "@/api/client";
import { EmptyState, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

const STATE_META: Record<string, { name: string; className: string }> = {
  ready: { name: "Ready", className: "bg-[var(--ok)] text-[var(--surface)]" },
  attention: { name: "Attention", className: "bg-[var(--amber-brand)] text-[#171914]" },
  blocked: { name: "Blocked", className: "bg-[var(--danger)] text-[var(--surface)]" },
  unknown: { name: "Unknown", className: "bg-[var(--seg-done)] text-[var(--ink)]" },
};

const RISK_NAMES: Record<number, string> = {
  1: "Minimal",
  2: "Low",
  3: "Moderate",
  4: "High",
  5: "Critical",
};

const AUTHOR_ASSOC_NAMES: Record<string, string> = {
  first_time: "First-time author",
  returning: "Returning author",
  unknown: "Author unknown",
};

interface QueuePageProps {
  workspace: string;
  repositories: Repository[];
  canReview: boolean;
  headingLevel?: 1 | 2;
  onOpenSnapshot: (snapshotId: string, repoFullName: string) => void;
  onPrefetchDesk?: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}

export function QueuePage({ workspace, repositories, canReview, headingLevel = 1, onOpenSnapshot, onPrefetchDesk, onNotify }: QueuePageProps): React.ReactElement {
  const [queue, setQueue] = useState<WorkspaceQueueResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [filterState, setFilterState] = useState("");
  const [filterRisk, setFilterRisk] = useState("");
  const [filterRepo, setFilterRepo] = useState("");
  const [filterAuthor, setFilterAuthor] = useState("");
  const [appliedView, setAppliedView] = useState("");
  const [viewName, setViewName] = useState("");
  const [viewBusy, setViewBusy] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [selected, setSelected] = useState(0);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const load = useCallback(
    async (opts?: { state?: string; minRiskLevel?: number; repository?: string; authorAssociation?: string; view?: string }) => {
      setLoading(true);
      setError(null);
      try {
        const res = await api.getWorkspaceQueue(workspace, {
          state: opts?.state,
          minRiskLevel: opts?.minRiskLevel,
          repository: opts?.repository,
          authorAssociation: opts?.authorAssociation,
          view: opts?.view,
        });
        setQueue(res);
        setSelected(0);
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to load the queue");
      } finally {
        setLoading(false);
      }
    },
    [workspace],
  );

  useEffect(() => {
    setFilterState("");
    setFilterRisk("");
    setFilterRepo("");
    setFilterAuthor("");
    setAppliedView("");
    void load();
  }, [load]);

  const applyFilters = useCallback(() => {
    setAppliedView("");
    void load({
      state: filterState || undefined,
      minRiskLevel: filterRisk ? Number(filterRisk) : undefined,
      repository: filterRepo || undefined,
      authorAssociation: filterAuthor || undefined,
    });
  }, [load, filterState, filterRisk, filterRepo, filterAuthor]);

  const clearFilters = useCallback(() => {
    setFilterState("");
    setFilterRisk("");
    setFilterRepo("");
    setFilterAuthor("");
    setAppliedView("");
    void load();
  }, [load]);

  const applyView = useCallback(
    (viewId: string) => {
      setAppliedView(viewId);
      if (!viewId) {
        void load();
        return;
      }
      void load({ view: viewId });
    },
    [load],
  );

  const saveView = useCallback(async () => {
    const name = viewName.trim();
    if (!name) {
      onNotify("Enter a name for the saved view.", "error");
      return;
    }
    setViewBusy(true);
    try {
      const filters: Record<string, string | number> = {};
      if (filterState) filters.state = filterState;
      if (filterRisk) filters.minRiskLevel = Number(filterRisk);
      if (filterRepo) filters.repository = filterRepo;
      if (filterAuthor) filters.authorAssociation = filterAuthor;
      await api.createQueueView(workspace, { name, filters });
      setViewName("");
      onNotify(`Saved view "${name}".`, "ok");
      await load({
        state: filterState || undefined,
        minRiskLevel: filterRisk ? Number(filterRisk) : undefined,
        repository: filterRepo || undefined,
        authorAssociation: filterAuthor || undefined,
      });
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save the view", "error");
    } finally {
      setViewBusy(false);
    }
  }, [viewName, filterState, filterRisk, filterRepo, filterAuthor, workspace, onNotify, load]);

  const deleteView = useCallback(async () => {
    if (!appliedView) return;
    const view = queue?.savedViews.find((v) => v.id === appliedView);
    if (!view) return;
    if (!confirmDelete) {
      setConfirmDelete(true);
      return;
    }
    setConfirmDelete(false);
    setViewBusy(true);
    try {
      await api.deleteQueueView(workspace, appliedView);
      setAppliedView("");
      onNotify(`Deleted view "${view.name}".`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to delete the view", "error");
    } finally {
      setViewBusy(false);
    }
  }, [appliedView, confirmDelete, queue, workspace, onNotify, load]);

  const items = useMemo(() => queue?.items ?? [], [queue]);

  // Keyboard navigation: j/k and arrows move focus between items; Enter on a
  // focused item opens the Review Desk (handled by the item itself).
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      const typing = target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT");
      if (typing || target?.closest?.('button[aria-haspopup="listbox"], [data-select-popover]') || items.length === 0) return;
      if (e.key === "j" || e.key === "ArrowDown") {
        e.preventDefault();
        setSelected((prev) => {
          const next = Math.min(items.length - 1, prev + 1);
          itemRefs.current[next]?.focus();
          return next;
        });
      } else if (e.key === "k" || e.key === "ArrowUp") {
        e.preventDefault();
        setSelected((prev) => {
          const next = Math.max(0, prev - 1);
          itemRefs.current[next]?.focus();
          return next;
        });
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [items]);

  if (loading && !queue) {
    return (
      <div className="flex flex-col gap-6" data-testid="queue-loading" role="status" aria-label="Loading triage queue">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-32 w-full rounded-[14px]" />
        <Skeleton className="h-64 w-full rounded-[14px]" />
      </div>
    );
  }

  if (error || !queue) {
    return (
      <div data-testid="queue-error">
        <Alert variant="danger">
          <p className="font-semibold">The triage queue did not load</p>
          <p className="text-[13px] text-ink-muted">{error}</p>
          <div className="pt-2">
            <Button size="sm" variant="outline" onClick={() => void load()} data-testid="queue-retry">
              Try again
            </Button>
          </div>
        </Alert>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-6" data-testid="queue-page">
      <PageHead
        level={headingLevel}
        title="Triage queue"
        actions={
          <Button variant="outline" onClick={() => void load()} data-testid="queue-refresh">
            <RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
            Refresh
          </Button>
        }
      >
        Workspace {queue.workspace}. Ranked by deterministic review risk and readiness.{" "}
        <span data-testid="queue-readonly-note">
          Read-only: DiffOtter never auto-merges, auto-approves or auto-assigns, and never ranks individual developers.
        </span>
      </PageHead>

      {/* Filters */}
      <section className="panel flex flex-col gap-4 p-4 sm:p-5" data-testid="queue-filters">
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            applyFilters();
          }}
        >
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            State
            <SelectField
              aria-label="Filter by state"
              data-testid="queue-filter-state"
              value={filterState}
              onChange={(e) => setFilterState(e.target.value)}
              className="w-36"
            >
              <option value="">Any state</option>
              <option value="ready">Ready</option>
              <option value="attention">Attention</option>
              <option value="blocked">Blocked</option>
              <option value="unknown">Unknown</option>
            </SelectField>
          </label>
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            Min risk
            <SelectField
              aria-label="Filter by minimum risk level"
              data-testid="queue-filter-risk"
              value={filterRisk}
              onChange={(e) => setFilterRisk(e.target.value)}
              className="w-36"
            >
              <option value="">Any risk</option>
              {[1, 2, 3, 4, 5].map((l) => (
                <option key={l} value={String(l)}>
                  Level {l} {RISK_NAMES[l]}
                </option>
              ))}
            </SelectField>
          </label>
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            Repository
            <SelectField
              aria-label="Filter by repository"
              data-testid="queue-filter-repo"
              value={filterRepo}
              onChange={(e) => setFilterRepo(e.target.value)}
              className="w-44"
            >
              <option value="">All repositories</option>
              {repositories.map((r) => (
                <option key={r.id} value={r.fullName}>
                  {r.fullName}
                </option>
              ))}
            </SelectField>
          </label>
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            Author association
            <SelectField
              aria-label="Filter by author association"
              data-testid="queue-filter-author"
              value={filterAuthor}
              onChange={(e) => setFilterAuthor(e.target.value)}
              className="w-44"
            >
              <option value="">Any association</option>
              <option value="first_time">First-time author</option>
              <option value="returning">Returning author</option>
              <option value="unknown">Author unknown</option>
            </SelectField>
          </label>
          <Button type="submit" variant="outline" size="sm" data-testid="queue-apply-filters">
            Apply filters
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={clearFilters} data-testid="queue-clear-filters">
            Clear
          </Button>
        </form>
        <p className="text-[13px] text-ink-muted" data-testid="queue-age-reference">
          {queue.ageReference
            ? `Age reference ${queue.ageReference} (${queue.ageReferenceSource === "as_of" ? "explicit asOf" : "latest recorded activity"}; never wall-clock).`
            : "No recorded timestamps in scope; ages are unknown."}{" "}
          {queue.truncated ? "Queue capped at 200 pull requests. " : ""}
          {queue.inputTruncated ? "Oldest facts outside the bounded input window were excluded. " : ""}
          Showing {queue.total} {queue.total === 1 ? "pull request" : "pull requests"}.
        </p>
      </section>

      {/* Saved views */}
      <section className="panel flex flex-col gap-3 p-4 sm:p-5" data-testid="queue-views">
        <PanelHead title="Saved views" hint="Workspace-wide filter presets. Saving and deleting need review capability." />
        <div className="flex flex-wrap items-end gap-3">
          <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
            View
            <SelectField
              aria-label="Saved view"
              data-testid="queue-view-select"
              value={appliedView}
              onChange={(e) => applyView(e.target.value)}
              className="w-52"
            >
              <option value="">No saved view</option>
              {queue.savedViews.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name}
                </option>
              ))}
            </SelectField>
          </label>
          {canReview ? (
            <>
              <label className="flex flex-col gap-1 text-[13px] font-medium text-ink">
                New view name
                <Input
                  aria-label="New saved view name"
                  data-testid="queue-view-name"
                  value={viewName}
                  onChange={(e) => setViewName(e.target.value)}
                  placeholder="e.g. High risk blocked"
                  className="w-52"
                  maxLength={80}
                />
              </label>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={viewBusy}
                onClick={() => void saveView()}
                data-testid="queue-view-save"
              >
                Save current filters
              </Button>
              <Button
                type="button"
                variant={confirmDelete ? "destructive" : "ghost"}
                size="sm"
                disabled={viewBusy || !appliedView}
                onClick={() => void deleteView()}
                onBlur={() => setConfirmDelete(false)}
                data-testid="queue-view-delete"
              >
                {confirmDelete ? "Confirm delete" : "Delete selected view"}
              </Button>
            </>
          ) : null}
        </div>
      </section>

      {/* Empty state */}
      {queue.isEmpty ? (
        <section className="panel p-6" data-testid="queue-empty">
          <EmptyState title="No pull requests match">
            No stored pull request matches the current filters in this workspace. This is an explicit empty
            state, not an all-clear. Clear the filters or capture a review to populate the queue.
          </EmptyState>
        </section>
      ) : null}

      {/* Ranked items */}
      {!queue.isEmpty ? (
        <section className="panel" data-testid="queue-list" aria-label="Ranked pull requests">
          <PanelHead
            title="Ranked pull requests"
            hint="j/k or arrow keys move, Enter opens the Review Desk. Each item explains why it ranks here."
          />
          <ul className="flex flex-col divide-y divide-line">
            {items.map((item, idx) => (
              <QueueItemRow
                key={item.snapshotId}
                item={item}
                selected={idx === selected}
                expanded={Boolean(expanded[item.snapshotId])}
                itemRef={(el) => {
                  itemRefs.current[idx] = el;
                }}
                onSelect={() => setSelected(idx)}
                onToggleWhy={() =>
                  setExpanded((prev) => ({ ...prev, [item.snapshotId]: !prev[item.snapshotId] }))
                }
                onOpen={() => onOpenSnapshot(item.snapshotId, item.repository)}
                onPrefetch={onPrefetchDesk}
              />
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  );
}

interface QueueItemRowProps {
  item: QueueItem;
  selected: boolean;
  expanded: boolean;
  itemRef: (el: HTMLButtonElement | null) => void;
  onSelect: () => void;
  onToggleWhy: () => void;
  onOpen: () => void;
  onPrefetch?: () => void;
}

function QueueItemRow({ item, selected, expanded, itemRef, onSelect, onToggleWhy, onOpen, onPrefetch }: QueueItemRowProps): React.ReactElement {
  const stateMeta = STATE_META[item.state] ?? STATE_META.unknown!;
  const StateIcon =
    item.state === "ready" ? CheckCircle2 : item.state === "blocked" ? ShieldAlert : item.state === "attention" ? AlertTriangle : ShieldQuestion;
  return (
    <li>
      <div
        data-testid="queue-item"
        data-rank={item.rank}
        data-snapshot-id={item.snapshotId}
        data-state={item.state}
        onClick={onSelect}
        onMouseEnter={onPrefetch}
        className={cn(
          "flex flex-col gap-2 px-4 py-3 sm:px-5",
          selected ? "bg-surface-hover" : "hover:bg-surface-hover",
        )}
      >
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span
            className="flex size-7 shrink-0 items-center justify-center rounded-full bg-ink text-[13px] font-semibold tabular-nums text-surface"
            data-testid="queue-rank"
          >
            {item.rank}
          </span>
          <button
            type="button"
            ref={itemRef}
            tabIndex={selected ? 0 : -1}
            aria-label={`Open rank ${item.rank}: ${item.repository} pull request ${item.pullRequestNumber} ${item.title} in the Review Desk`}
            data-testid="queue-item-open"
            onFocus={() => {
              onSelect();
              onPrefetch?.();
            }}
            onClick={(e) => {
              e.stopPropagation();
              onOpen();
            }}
            className="min-w-0 flex-1 cursor-pointer truncate rounded-md text-left text-sm font-semibold text-ink outline-none focus-visible:ring-2 focus-visible:ring-ink"
          >
            <span data-testid="queue-item-title">
              {item.repository} #{item.pullRequestNumber} {item.title}
            </span>
          </button>
          <span
            className={cn("inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium", stateMeta.className)}
            data-testid="queue-item-state"
          >
            <StateIcon className="size-3" aria-hidden="true" />
            {stateMeta.name}
          </span>
          <span
            className="inline-flex items-center rounded-full border border-line-strong px-2.5 py-0.5 text-xs font-medium text-ink"
            data-testid="queue-item-risk"
            aria-label={`Merge risk level ${item.riskLevel} (${item.riskSource})`}
          >
            Risk {item.riskLevel} {item.riskLevelName}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 pl-10 text-[12.5px] text-ink-muted">
          <span data-testid="queue-item-score">Score {item.priorityScore}</span>
          {item.checks.error > 0 ? (
            <span className="font-medium text-[var(--danger)]" data-testid="queue-item-checks-error">
              {item.checks.error} failing {item.checks.error === 1 ? "check" : "checks"}
            </span>
          ) : null}
          {item.checks.errorIgnored > 0 ? (
            <span data-testid="queue-item-checks-ignored">{item.checks.errorIgnored} ignored</span>
          ) : null}
          {item.checks.warning > 0 ? (
            <span
              className="rounded-full bg-[var(--amber-brand)] px-1.5 py-0.5 text-[11px] font-medium text-[#171914]"
              data-testid="queue-item-checks-warning"
            >
              {item.checks.warning} warning
            </span>
          ) : null}
          {item.checks.unknown > 0 ? (
            <span data-testid="queue-item-checks-unknown">{item.checks.unknown} unknown</span>
          ) : null}
          <span data-testid="queue-item-coverage">Coverage {item.coverageState}</span>
          {item.staleHead ? (
            <span className="font-medium text-[var(--danger)]" data-testid="queue-item-stale">
              Stale head
            </span>
          ) : null}
          <span className="inline-flex items-center gap-1" data-testid="queue-item-age">
            <Clock className="size-3" aria-hidden="true" />
            {item.ageBucket}
          </span>
          <span data-testid="queue-item-author-assoc">{AUTHOR_ASSOC_NAMES[item.authorAssociation] ?? item.authorAssociation}</span>
          <button
            type="button"
            data-testid="queue-why-toggle"
            aria-expanded={expanded}
            onClick={(e) => {
              e.stopPropagation();
              onToggleWhy();
            }}
            className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-0.5 font-medium text-ink underline-offset-2 hover:underline"
          >
            Why this rank
            {expanded ? <ChevronUp className="size-3.5" aria-hidden="true" /> : <ChevronDown className="size-3.5" aria-hidden="true" />}
          </button>
          <button
            type="button"
            data-testid="queue-open-desk"
            onClick={(e) => {
              e.stopPropagation();
              onOpen();
            }}
            className="cursor-pointer rounded-md px-2 py-0.5 font-medium text-ink underline-offset-2 hover:underline"
          >
            Open in Review Desk
          </button>
        </div>
        {expanded ? (
          <div className="pl-10" data-testid="queue-why-list">
            <ul className="flex flex-col gap-1 rounded-[10px] border border-line bg-surface p-3">
              {item.reasons.map((r) => (
                <li key={r.code} className="flex items-baseline gap-2 text-[12.5px]" data-testid="queue-why-reason">
                  <span className="shrink-0 rounded bg-surface-hover px-1.5 py-0.5 font-mono text-[11px] text-ink" data-testid="queue-why-code">
                    {r.code}
                  </span>
                  <span className="min-w-0 flex-1 text-ink-muted" data-testid="queue-why-detail">
                    {r.detail}
                  </span>
                  <span className="shrink-0 tabular-nums text-ink" data-testid="queue-why-weight">
                    +{r.weight}
                  </span>
                </li>
              ))}
              {(item.riskReasons ?? []).length > 0 ? (
                <li className="pt-1 text-[12px] text-ink-subtle" data-testid="queue-risk-reasons">
                  Stored risk reasons: {(item.riskReasons ?? []).join("; ")}
                </li>
              ) : null}
            </ul>
          </div>
        ) : null}
      </div>
    </li>
  );
}
