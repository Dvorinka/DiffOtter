import React, { useMemo, useState } from "react";
import {
  Check,
  ChevronRight,
  Copy,
  FolderGit2,
  GitBranch,
  Plug,
  Plus,
  RefreshCw,
  Search,
  Terminal,
} from "lucide-react";
import type { Installation, OverviewPayload, Repository, ServerMeta } from "@/api/client";
import { EmptyState, PanelHead, PageHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Input, Skeleton } from "@/components/ui/primitives";
import { cn, formatRelativeTime } from "@/lib/utils";

interface WorktreesPageProps {
  meta: ServerMeta | null;
  overview: OverviewPayload | null;
  repositories: Repository[];
  allRepositories: Repository[];
  installations: Installation[];
  localScope: "working_tree" | "staged" | "base";
  localRoot?: string;
  localAutoRefresh?: boolean;
  refreshingLocal?: boolean;
  loading?: boolean;
  onLocalScopeChange?: (mode: "working_tree" | "staged" | "base") => void;
  onRefreshLocal?: () => void;
  onToggleLocalAutoRefresh?: () => void;
  onOpenRepo: (fullName: string) => void;
  onOpenSnapshot: (snapshotId: string, fullName: string) => void;
  onOpenSettings: (section?: string) => void;
  onRefresh: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}

const LOCAL_SCOPES: Array<{ key: "working_tree" | "staged" | "base"; label: string }> = [
  { key: "working_tree", label: "Working tree" },
  { key: "staged", label: "Staged" },
  { key: "base", label: "Base" },
];

const WORKTREE_COMMANDS = [
  { id: "ui", label: "Open DiffOtter in local mode", cmd: "diffotter ui --local" },
  { id: "staged", label: "Review staged changes", cmd: "diffotter review --staged --compact" },
  { id: "base", label: "Compare a branch to main", cmd: "diffotter review --base main" },
];

function CommandRow({
  cmd,
  label,
  copied,
  onCopy,
}: {
  cmd: string;
  label: string;
  copied: boolean;
  onCopy: () => void;
}): React.ReactElement {
  return (
    <div className="flex items-center justify-between gap-3 border-t border-line px-3 py-2.5 first:border-t-0">
      <div className="min-w-0">
        <p className="text-[11.5px] text-ink-subtle">{label}</p>
        <code className="mt-0.5 block break-all font-mono text-[11.5px] leading-relaxed text-ink">{cmd}</code>
      </div>
      <Button variant="outline" size="sm" className="h-7 shrink-0 px-2 text-xs" onClick={onCopy} aria-label={`Copy command: ${cmd}`}>
        {copied ? (
          <>
            <Check className="size-3.5 text-ok" aria-hidden="true" /> Copied
          </>
        ) : (
          <>
            <Copy className="size-3.5" aria-hidden="true" /> Copy
          </>
        )}
      </Button>
    </div>
  );
}

export function WorktreesPage({
  meta,
  overview,
  repositories,
  allRepositories,
  installations,
  localScope,
  localRoot,
  localAutoRefresh = false,
  refreshingLocal = false,
  loading = false,
  onLocalScopeChange,
  onRefreshLocal,
  onToggleLocalAutoRefresh,
  onOpenRepo,
  onOpenSnapshot,
  onOpenSettings,
  onRefresh,
  onNotify,
}: WorktreesPageProps): React.ReactElement {
  const [query, setQuery] = useState("");
  const [copied, setCopied] = useState("");
  const isLocal = meta?.mode === "local";

  const laneByRepo = useMemo(() => {
    const map = new Map<string, OverviewPayload["lanes"][number]>();
    for (const lane of overview?.lanes ?? []) map.set(lane.fullName, lane);
    return map;
  }, [overview?.lanes]);

  const installsById = useMemo(() => {
    const map = new Map<number, Installation>();
    for (const inst of installations) map.set(inst.id, inst);
    return map;
  }, [installations]);

  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);
  const sortedRepos = useMemo(() => {
    const q = query.trim().toLowerCase();
    const all = [...allRepositories].sort((a, b) => {
      const aActive = a.accessState === "active" ? 0 : 1;
      const bActive = b.accessState === "active" ? 0 : 1;
      if (aActive !== bActive) return aActive - bActive;
      return (b.lastSuccessAt ?? "").localeCompare(a.lastSuccessAt ?? "");
    });
    if (!q) return all;
    return all.filter((r) => r.fullName.toLowerCase().includes(q));
  }, [allRepositories, query]);

  const cliRuns = overview?.cliRuns ?? [];

  async function copyText(id: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(id);
      onNotify(`Copied: ${text}`, "ok");
      window.setTimeout(() => setCopied((cur) => (cur === id ? "" : cur)), 1600);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="worktrees-page">
      <PageHead
        title="Worktrees"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" className="h-9" onClick={onRefresh} disabled={loading}>
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
            </Button>
            <Button size="sm" className="h-9" onClick={() => onOpenSettings("repositories")}>
              <Plus className="size-3.5" /> Connect repository
            </Button>
          </div>
        }
      >
        Local checkouts and connected repositories that feed DiffOtter reviews.
      </PageHead>

      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_336px]">
        <div className="flex min-w-0 flex-col gap-4">
          <section className="panel overflow-hidden" aria-label="Local worktree" data-testid="worktrees-local">
            <PanelHead
              title="Local worktree"
              hint="Review the checkout on this machine without opening a pull request or sending code anywhere."
            >
              <span className={cn("stamp", isLocal ? "stamp-ok" : "stamp-muted")}>
                {isLocal ? "Local mode" : "Server mode"}
              </span>
            </PanelHead>
            <div className="flex flex-col gap-4 p-4">
              {isLocal ? (
                <>
                  <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-surface-inset px-3 py-2.5">
                    <span className="flex min-w-0 items-center gap-2">
                      <FolderGit2 className="size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
                      <span className="min-w-0">
                        <span className="block text-[11.5px] text-ink-subtle">Current worktree</span>
                        <span className="block truncate font-mono text-[12px] text-ink">
                          {localRoot || "Local checkout"}
                        </span>
                      </span>
                    </span>
                    {localRoot ? (
                      <Button
                        variant="outline"
                        size="sm"
                        className="h-7 shrink-0 px-2 text-xs"
                        onClick={() => void copyText("root", localRoot)}
                      >
                        {copied === "root" ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                        {copied === "root" ? "Copied" : "Copy path"}
                      </Button>
                    ) : null}
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-2" data-testid="worktrees-local-scope">
                      <span className="text-[12.5px] font-medium text-ink">Capture scope</span>
                      {onLocalScopeChange ? (
                        <Segmented
                          label="What to capture"
                          value={localScope}
                          onChange={onLocalScopeChange}
                          options={LOCAL_SCOPES.map((scope) => ({
                            value: scope.key,
                            label: scope.label,
                            testId: `worktrees-scope-${scope.key}`,
                          }))}
                        />
                      ) : null}
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      {onToggleLocalAutoRefresh ? (
                        <Button
                          size="sm"
                          variant="outline"
                          className="h-8 text-xs"
                          aria-pressed={localAutoRefresh}
                          onClick={onToggleLocalAutoRefresh}
                        >
                          <RefreshCw className="size-3.5" />
                          {localAutoRefresh ? "Auto-refresh on" : "Auto-refresh off"}
                        </Button>
                      ) : null}
                      {onRefreshLocal ? (
                        <Button size="sm" className="h-8 text-xs" disabled={refreshingLocal} onClick={onRefreshLocal}>
                          <RefreshCw className={cn("size-3.5", refreshingLocal && "animate-spin")} />
                          {refreshingLocal ? "Capturing" : "Capture again"}
                        </Button>
                      ) : null}
                    </div>
                  </div>
                  <p className="text-[12.5px] leading-relaxed text-ink-muted">
                    Working tree captures uncommitted edits, Staged reads the index, and Base compares the branch to its
                    merge base. Snapshots stay in this worktree and open in the Review Desk.
                  </p>
                </>
              ) : (
                <>
                  <p className="max-w-[78ch] text-[13px] leading-relaxed text-ink-muted">
                    DiffOtter runs all 44 deterministic analyzers offline. Capture a local worktree from its directory and
                    review it in the browser, or start the local desk straight from the checkout.
                  </p>
                  <div className="overflow-hidden rounded-lg border border-line">
                    {WORKTREE_COMMANDS.map((row) => (
                      <CommandRow
                        key={row.id}
                        cmd={row.cmd}
                        label={row.label}
                        copied={copied === row.id}
                        onCopy={() => void copyText(row.id, row.cmd)}
                      />
                    ))}
                  </div>
                </>
              )}
            </div>
          </section>

          <section className="panel overflow-hidden" aria-label="Connected repositories" data-testid="worktrees-connections">
            <PanelHead
              title="Connected repositories"
              hint={`${activeRepos.length} active of ${allRepositories.length} known repositories across ${Math.max(1, installations.length)} forge connection${installations.length === 1 ? "" : "s"}.`}
            >
              <div className="flex flex-wrap items-center gap-2">
                <div className="relative w-48 max-sm:w-full">
                  <Search className="pointer-events-none absolute left-2.5 top-2 size-3.5 text-ink-subtle" aria-hidden="true" />
                  <Input
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder="Filter repositories"
                    aria-label="Filter repositories"
                    className="h-8 pl-8 text-[12.5px]"
                  />
                </div>
                <Button variant="outline" size="sm" className="h-8" onClick={() => onOpenSettings("repositories")}>
                  Manage
                </Button>
              </div>
            </PanelHead>

            {loading && allRepositories.length === 0 ? (
              <div className="flex flex-col gap-2 p-4">
                <Skeleton className="h-14 w-full" />
                <Skeleton className="h-14 w-full" />
              </div>
            ) : sortedRepos.length === 0 ? (
              <EmptyState
                title={query ? "No repositories match that filter" : "No repositories connected yet"}
                action={
                  query ? (
                    <Button variant="outline" size="sm" onClick={() => setQuery("")}>
                      Clear filter
                    </Button>
                  ) : (
                    <Button size="sm" onClick={() => onOpenSettings("repositories")}>
                      <Plus className="size-3.5" /> Connect repository
                    </Button>
                  )
                }
              >
                {query
                  ? "Try a different repository name."
                  : "Connect GitHub, GitLab, Forgejo, Bitbucket, or Azure DevOps to review pull requests, or use a local worktree from the terminal."}
              </EmptyState>
            ) : (
              <ul className="divide-y divide-line">
                {sortedRepos.map((repo) => {
                  const lane = laneByRepo.get(repo.fullName);
                  const active = repo.accessState === "active";
                  const inst = installsById.get(repo.installationId);
                  return (
                    <li
                      key={repo.id}
                      className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-surface-hover"
                    >
                      <div className="flex min-w-0 flex-1 items-start gap-3">
                        <span
                          className={cn(
                            "mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg border",
                            active
                              ? "border-line bg-surface-inset text-ink"
                              : "border-line bg-surface-inset text-ink-subtle",
                          )}
                        >
                          <FolderGit2 className="size-4" aria-hidden="true" />
                        </span>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                            <span className="truncate font-mono text-[12.5px] font-medium text-ink">{repo.fullName}</span>
                            <span className={cn("stamp", active ? "stamp-ok" : "stamp-muted")}>
                              {active ? "Active" : repo.accessState === "inactive" ? "Disconnected" : "Unknown"}
                            </span>
                          </div>
                          <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11.5px] text-ink-subtle">
                            {inst ? <span>via {inst.accountLogin}</span> : null}
                            {repo.lastSuccessAt ? (
                              <>
                                {inst ? <span aria-hidden="true">/</span> : null}
                                <span>Last review {formatRelativeTime(repo.lastSuccessAt)}</span>
                              </>
                            ) : (
                              <>
                                {inst ? <span aria-hidden="true">/</span> : null}
                                <span>No reviews yet</span>
                              </>
                            )}
                            {lane && lane.openPrs > 0 ? (
                              <>
                                <span aria-hidden="true">/</span>
                                <span className="text-ink-muted">
                                  {lane.openPrs} PR{lane.openPrs === 1 ? "" : "s"}
                                  {lane.attentionPrs > 0 ? (
                                    <span className="ml-1 text-amber-ink">
                                      ({lane.attentionPrs} need{lane.attentionPrs === 1 ? "s" : ""} attention)
                                    </span>
                                  ) : null}
                                </span>
                              </>
                            ) : null}
                          </p>
                          {repo.lastError ? (
                            <p className="mt-1 text-[11.5px] text-danger">{repo.lastError}</p>
                          ) : null}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        {active ? (
                          <Button variant="outline" size="sm" className="h-8" onClick={() => onOpenRepo(repo.fullName)}>
                            Reviews <ChevronRight className="size-3.5" aria-hidden="true" />
                          </Button>
                        ) : null}
                        <Button variant="ghost" size="sm" className="h-8" onClick={() => onOpenSettings("repositories")}>
                          Manage
                        </Button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          {cliRuns.length > 0 ? (
            <section className="panel overflow-hidden" aria-label="Recent CLI captures">
              <PanelHead
                title="Recent CLI captures"
                hint="Snapshots pushed from local worktrees with the diffotter CLI."
              />
              <ul className="divide-y divide-line">
                {cliRuns.slice(0, 5).map((run) => (
                  <li key={run.snapshotId}>
                    <button
                      type="button"
                      onClick={() => onOpenSnapshot(run.snapshotId, run.fullName)}
                      className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-surface-hover"
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <Terminal className="size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
                        <span className="min-w-0">
                          <span className="block truncate text-[13px] font-medium text-ink">{run.title}</span>
                          <span className="block truncate font-mono text-[11px] text-ink-subtle">
                            {run.fullName} / {run.snapshotId}
                          </span>
                        </span>
                      </span>
                      <span className="flex shrink-0 items-center gap-2">
                        <span className="text-[11.5px] text-ink-subtle">{formatRelativeTime(run.updatedAt)}</span>
                        <ChevronRight className="size-3.5 text-ink-subtle" aria-hidden="true" />
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
        </div>

        <aside className="flex min-w-0 flex-col gap-4 lg:sticky lg:top-[68px]">
          <section className="panel overflow-hidden" aria-label="Forge connections">
            <PanelHead title="Forge connections" hint="Where pull requests are discovered." />
            {installations.length === 0 ? (
              <div className="flex flex-col gap-3 p-4">
                <p className="text-[12.5px] leading-relaxed text-ink-muted">
                  No forge connection is configured yet. Connect a GitHub App, GitLab token, or another forge so
                  repositories appear here automatically.
                </p>
                <Button variant="outline" size="sm" className="self-start" onClick={() => onOpenSettings("repositories")}>
                  <Plug className="size-3.5" /> Add connection
                </Button>
              </div>
            ) : (
              <ul className="divide-y divide-line">
                {installations.map((inst) => {
                  const active = inst.accessState === "active";
                  const repoCount = repositories.filter((r) => r.installationId === inst.id).length;
                  return (
                    <li key={inst.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
                      <div className="min-w-0">
                        <p className="truncate text-[13px] font-medium text-ink">{inst.accountLogin}</p>
                        <p className="text-[11.5px] text-ink-subtle">
                          {inst.accountType} / {inst.repositorySelection === "all" ? "all repositories" : "selected repositories"}
                          {repoCount > 0 ? ` / ${repoCount} active` : ""}
                        </p>
                      </div>
                      <span className={cn("stamp shrink-0", active ? "stamp-ok" : "stamp-muted")}>{inst.accessState}</span>
                    </li>
                  );
                })}
              </ul>
            )}
            <div className="border-t border-line px-4 py-2.5">
              <button
                type="button"
                onClick={() => onOpenSettings("repositories")}
                className="inline-flex cursor-pointer items-center gap-1 text-[12px] font-medium text-ink underline-offset-2 hover:underline"
              >
                Manage repositories <ChevronRight className="size-3.5" aria-hidden="true" />
              </button>
            </div>
          </section>

          <section className="panel overflow-hidden" aria-label="How worktrees connect">
            <PanelHead title="How worktrees connect" />
            <ul className="flex flex-col gap-3 p-4 text-[12.5px]">
              <li className="flex items-start gap-2.5">
                <GitBranch className="mt-0.5 size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
                <span>
                  <strong className="block font-medium text-ink">Local worktree</strong>
                  <span className="text-ink-muted">Review uncommitted, staged, or branch diffs straight from a checkout.</span>
                </span>
              </li>
              <li className="flex items-start gap-2.5">
                <Plug className="mt-0.5 size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
                <span>
                  <strong className="block font-medium text-ink">Forge connection</strong>
                  <span className="text-ink-muted">GitHub, GitLab, Forgejo, Bitbucket, or Azure DevOps pull requests.</span>
                </span>
              </li>
              <li className="flex items-start gap-2.5">
                <Terminal className="mt-0.5 size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
                <span>
                  <strong className="block font-medium text-ink">CLI capture</strong>
                  <span className="text-ink-muted">
                    <code className="font-mono text-[11.5px]">diffotter review</code> writes a snapshot you can open here.
                  </span>
                </span>
              </li>
            </ul>
            <div className="border-t border-line px-4 py-2.5">
              <button
                type="button"
                onClick={() => onOpenSettings("integrations")}
                className="inline-flex cursor-pointer items-center gap-1 text-[12px] font-medium text-ink underline-offset-2 hover:underline"
              >
                Issue trackers and agents <ChevronRight className="size-3.5" aria-hidden="true" />
              </button>
            </div>
          </section>
        </aside>
      </div>
    </div>
  );
}
