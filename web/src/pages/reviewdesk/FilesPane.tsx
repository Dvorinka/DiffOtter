import React, { useMemo, type Dispatch, type SetStateAction } from "react";
import { ChevronDown, ChevronRight, Search, X } from "lucide-react";
import type { DiffFile, Finding, SnapshotDiff } from "@/api/client";
import { PatchGlyph } from "@/components/Current";
import { Churn } from "@/components/StatusBadges";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";
import { bySeverity, isDecided, plural } from "@/lib/verdict";

export interface FilesPaneProps {
  diff: SnapshotDiff;
  currentFileObj: DiffFile | null;
  unchangedPrior: Set<string>;
  changedSince: Set<string>;
  onCarryOverUnchanged: () => void | Promise<void>;
  subsystemFilter: string;
  onClearSubsystemFilter: () => void;
  reviewedMap: Map<string, boolean>;
  findingsByFile: Map<string, Finding[]>;
  skipped: Map<string, string>;
  onSelectFile: (path: string) => void;
  canReview: boolean;
  triageActive?: boolean;
  onToggleFileReviewed: (path: string) => void | Promise<void>;
  onMarkFolderReviewed: (files: DiffFile[], dir: string) => void | Promise<void>;
  fileQuery: string;
  onFileQueryChange: (value: string) => void;
  hideReviewed: boolean;
  onHideReviewedChange: (value: boolean) => void;
  collapsedDirs: Set<string>;
  onCollapsedDirsChange: Dispatch<SetStateAction<Set<string>>>;
}

export function FilesPane({
  diff,
  currentFileObj,
  unchangedPrior,
  changedSince,
  onCarryOverUnchanged,
  subsystemFilter,
  onClearSubsystemFilter,
  reviewedMap,
  findingsByFile,
  skipped,
  onSelectFile,
  canReview,
  triageActive = true,
  onToggleFileReviewed,
  onMarkFolderReviewed,
  fileQuery,
  onFileQueryChange,
  hideReviewed,
  onHideReviewedChange,
  collapsedDirs,
  onCollapsedDirsChange,
}: FilesPaneProps): React.ReactElement {
  const groupedFiles = useMemo(() => {
    const q = fileQuery.trim().toLowerCase();
    const groups = new Map<string, DiffFile[]>();
    for (const f of diff.files) {
      if (hideReviewed && !f.binary && reviewedMap.get(f.path)) continue;
      if (q && !f.path.toLowerCase().includes(q)) continue;
      const parts = f.path.split("/");
      const subName = parts.length <= 1 ? "root" : parts.length === 2 ? (parts[0] ?? "root") : `${parts[0]}/${parts[1]}`;
      if (subsystemFilter && subName !== subsystemFilter) continue;
      const slash = f.path.lastIndexOf("/");
      const key = slash >= 0 ? f.path.slice(0, slash) : "Top level";
      const arr = groups.get(key) ?? [];
      arr.push(f);
      groups.set(key, arr);
    }
    // Patch order, the same order the river runs in.
    return Array.from(groups.entries());
  }, [diff, fileQuery, hideReviewed, reviewedMap, subsystemFilter]);

  function toggleDir(dir: string) {
    onCollapsedDirsChange((prev) => {
      const next = new Set(prev);
      if (next.has(dir)) next.delete(dir);
      else next.add(dir);
      return next;
    });
  }

  return (
    <>
      <div className="flex flex-col gap-2 border-b border-line p-3">
        <div className="relative">
          <Search className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-subtle" />
          <Input
            value={fileQuery}
            onChange={(e) => onFileQueryChange(e.target.value)}
            placeholder="Filter files"
            aria-label="Filter files"
            className="h-8 pl-8 pr-8 text-[13px]"
            data-testid="file-filter-input"
          />
          {fileQuery ? (
            <button
              type="button"
              aria-label="Clear file filter"
              data-testid="file-filter-clear"
              onClick={() => onFileQueryChange("")}
              className="absolute right-1.5 top-1/2 -translate-y-1/2 cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
            >
              <X className="size-3.5" />
            </button>
          ) : null}
        </div>
        {triageActive ? (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="flex cursor-pointer select-none items-center gap-2 text-[13px] text-ink-muted">
              <Checkbox
                checked={hideReviewed}
                onCheckedChange={onHideReviewedChange}
                aria-label="Hide read files"
              />
              Only unread
            </label>
            {unchangedPrior.size > 0 ? (
              <button
                type="button"
                data-testid="carry-over-reviewed-btn"
                onClick={() => void onCarryOverUnchanged()}
                className="cursor-pointer rounded-md px-1.5 py-0.5 text-[11px] font-medium text-ok hover:bg-surface-hover"
              >
                Carry over {unchangedPrior.size} unchanged
              </button>
            ) : null}
          </div>
        ) : null}
        {subsystemFilter ? (
          <button
            type="button"
            onClick={onClearSubsystemFilter}
            className="flex cursor-pointer items-center justify-between gap-2 rounded-md bg-surface-inset px-2 py-1 text-left text-[13px] text-ink"
          >
            <span className="truncate">In {subsystemFilter}</span>
            <X className="size-3.5 shrink-0 text-ink-subtle" aria-label="Clear" />
          </button>
        ) : null}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {diff.files.length === 0 ? (
          <p className="px-2 py-3 text-[13px] text-ink-muted">No files were captured.</p>
        ) : groupedFiles.length === 0 ? (
          <p className="px-2 py-3 text-[13px] text-ink-muted">
            {hideReviewed && !fileQuery ? "Every file is read." : "No file matches."}
          </p>
        ) : (
          groupedFiles.map(([dir, files]) => {
            const dirCollapsed = collapsedDirs.has(dir);
            const dirUnread = files.filter((f) => !f.binary && !reviewedMap.get(f.path)).length;
            return (
              <div key={dir} className="pb-1">
                <div className="flex items-center gap-1 pr-1">
                  <button
                    type="button"
                    aria-expanded={!dirCollapsed}
                    onClick={() => toggleDir(dir)}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 px-1.5 py-1 text-left text-xs text-ink-subtle hover:text-ink"
                  >
                    {dirCollapsed ? <ChevronRight className="size-3.5 shrink-0" /> : <ChevronDown className="size-3.5 shrink-0" />}
                    <span className="truncate">{dir}</span>
                  </button>
                  {triageActive && canReview && dirUnread > 0 ? (
                    <button
                      type="button"
                      data-testid={`mark-folder-read-${dir}`}
                      onClick={() => void onMarkFolderReviewed(files, dir)}
                      className="shrink-0 cursor-pointer rounded px-1.5 py-0.5 text-[11px] font-medium text-ink-subtle hover:bg-surface-hover hover:text-ink"
                    >
                      Mark read
                    </button>
                  ) : null}
                </div>
                {dirCollapsed
                  ? null
                  : files.map((file) => {
                      const isActive = currentFileObj?.path === file.path;
                      const live = (findingsByFile.get(file.path) ?? []).filter((f) => !isDecided(f)).sort(bySeverity);
                      const reviewed = Boolean(reviewedMap.get(file.path));
                      const unchecked = file.binary || skipped.has(file.path);
                      return (
                        <div
                          key={file.path}
                          className={cn(
                            "flex items-center gap-2.5 rounded-lg px-2 py-1.5",
                            isActive ? "bg-surface-hover shadow-[inset_2px_0_0_var(--ink)]" : "hover:bg-surface-hover",
                          )}
                        >
                          {file.binary ? (
                            <span className="hatched size-3.5 shrink-0 rounded-[3px]" role="img" aria-label="Not checked" />
                          ) : triageActive ? (
                            <Checkbox
                              checked={reviewed}
                              onCheckedChange={() => void onToggleFileReviewed(file.path)}
                              aria-label={`${file.path} is read`}
                              data-testid={`file-reviewed-${file.path}`}
                            />
                          ) : null}
                          <button
                            type="button"
                            data-testid={`file-select-${file.path}`}
                            onClick={() => onSelectFile(file.path)}
                            aria-current={isActive ? "true" : undefined}
                            className="flex min-w-0 flex-1 cursor-pointer flex-col text-left"
                          >
                            <span className="flex items-center gap-1.5">
                              <span
                                className={cn(
                                  "truncate text-[13px] font-medium",
                                  reviewed ? "text-ink-subtle" : "text-ink",
                                  file.status === "deleted" && "line-through",
                                )}
                              >
                                {file.path.split("/").pop()}
                              </span>
                              {changedSince.has(file.path) ? (
                                <span className="size-1.5 shrink-0 rounded-full bg-amber-brand" role="img" aria-label="Changed since you last read it" />
                              ) : unchangedPrior.has(file.path) && !reviewed ? (
                                <span className="shrink-0 text-[11px] text-ok" role="img" aria-label="Reviewed on an earlier commit with identical diff">
                                  Same
                                </span>
                              ) : null}
                            </span>
                            <span className="text-xs text-ink-subtle">
                              {unchecked ? (
                                "Not checked"
                              ) : (
                                <Churn added={file.added} deleted={file.deleted} />
                              )}
                            </span>
                          </button>
                          {live[0] ? (
                            <span className={cn("patch", `patch-${live[0].severity}`)} role="img" aria-label={plural(live.length, "finding")}>
                              <PatchGlyph />
                              {live.length > 1 ? live.length : null}
                            </span>
                          ) : null}
                        </div>
                      );
                    })}
              </div>
            );
          })
        )}
      </div>
    </>
  );
}
