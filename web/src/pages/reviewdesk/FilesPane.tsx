import React, { useEffect, useMemo, useRef, type Dispatch, type SetStateAction } from "react";
import { ArrowUpDown, Check, ChevronDown, ChevronRight, Search, X } from "lucide-react";
import type { DiffFile } from "@/api/client";
import { PatchGlyph } from "@/components/Current";
import { Checkbox } from "@/components/ui/checkbox";
import { Input, SelectField } from "@/components/ui/primitives";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import {
  filterReviewFiles,
  groupReviewFiles,
  type FileCategoryFilter,
  type FileSortMode,
  type ReviewFileInfo,
} from "./reviewFiles";

export interface FilesPaneProps {
  files: ReviewFileInfo[];
  totalFiles: number;
  currentFileObj: DiffFile | null;
  unchangedPrior: Set<string>;
  changedSince: Set<string>;
  onCarryOverUnchanged: () => void | Promise<void>;
  subsystemFilter: string;
  onClearSubsystemFilter: () => void;
  reviewedMap: Map<string, boolean>;
  skipped: Map<string, string>;
  onSelectFile: (path: string) => void;
  canReview: boolean;
  onToggleFileReviewed: (path: string) => void | Promise<void>;
  onMarkFolderReviewed: (files: DiffFile[], dir: string) => void | Promise<void>;
  fileQuery: string;
  onFileQueryChange: (value: string) => void;
  hideReviewed: boolean;
  onHideReviewedChange: (value: boolean) => void;
  categoryFilter: FileCategoryFilter;
  onCategoryFilterChange: (value: FileCategoryFilter) => void;
  showLowSignal: boolean;
  onShowLowSignalChange: (value: boolean) => void;
  sortMode: FileSortMode;
  onSortModeChange: (mode: FileSortMode) => void;
  collapsedDirs: Set<string>;
  onCollapsedDirsChange: Dispatch<SetStateAction<Set<string>>>;
}

function FileRow({
  info,
  active,
  reviewed,
  canReview,
  changedSince,
  unchangedPrior,
  skipped,
  onSelectFile,
  onToggleFileReviewed,
}: {
  info: ReviewFileInfo;
  active: boolean;
  reviewed: boolean;
  canReview: boolean;
  changedSince: boolean;
  unchangedPrior: boolean;
  skipped: boolean;
  onSelectFile: (path: string) => void;
  onToggleFileReviewed: (path: string) => void | Promise<void>;
}): React.ReactElement {
  const { file, name, directory, openFindings } = info;
  const unchecked = file.binary || skipped;
  return (
    <div
      className="file-row flex w-full items-center gap-2 px-2.5 py-2"
      data-active={active ? "true" : undefined}
      data-testid={`file-row-${file.path}`}
    >
      {file.binary ? (
        <span className="hatched ml-0.5 size-4 shrink-0 rounded-[4px]" role="img" aria-label="Not checked" />
      ) : canReview ? (
        <Checkbox
          checked={reviewed}
          onCheckedChange={() => void onToggleFileReviewed(file.path)}
          aria-label={`${file.path} is read`}
          data-testid={`file-reviewed-${file.path}`}
          className="ml-0.5 size-[17px]"
        />
      ) : (
        <span
          className={cn(
            "ml-0.5 inline-flex size-[17px] shrink-0 items-center justify-center rounded-[5px] border",
            reviewed ? "border-ink bg-ink text-surface" : "border-line-strong",
          )}
          aria-label={reviewed ? "Read" : "Not read"}
        >
          {reviewed ? <Check className="size-3" aria-hidden="true" /> : null}
        </span>
      )}
      <Tooltip
        content={<span className="break-all font-mono">{file.path}</span>}
        side="right"
        portal
        className="min-w-0 flex-1"
      >
        <button
          type="button"
          data-testid={`file-select-${file.path}`}
          aria-current={active ? "true" : undefined}
          onClick={() => onSelectFile(file.path)}
          className="file-row-btn flex w-full min-w-0 cursor-pointer flex-col gap-0.5 rounded-md px-1 py-0.5 text-left"
        >
        <span className="flex w-full min-w-0 items-center gap-2">
          <span
            className={cn(
              "min-w-0 flex-1 truncate text-[13.5px] font-medium leading-snug",
              reviewed ? "text-ink-subtle" : "text-ink",
              file.status === "deleted" && "line-through",
            )}
          >
            {name}
          </span>
          {changedSince ? (
            <span
              className="size-1.5 shrink-0 rounded-full bg-amber-brand"
              role="img"
              aria-label="Changed since you last read it"
            />
          ) : unchangedPrior && !reviewed ? (
            <span
              className="shrink-0 text-[11.5px] font-medium text-ok"
              role="img"
              aria-label="Reviewed on an earlier commit with identical diff"
            >
              Same
            </span>
          ) : null}
          {openFindings.length > 0 ? (
            <span
              className={cn("patch shrink-0", `patch-${openFindings[0]?.severity}`)}
              role="img"
              aria-label={plural(openFindings.length, "finding")}
            >
              <PatchGlyph />
              {openFindings.length > 1 ? openFindings.length : null}
            </span>
          ) : null}
        </span>
        <span className="flex w-full min-w-0 items-center justify-between gap-2">
          <span className="min-w-0 flex-1 truncate text-[12px] leading-snug text-ink-subtle">
            {unchecked ? "Not checked" : directory}
          </span>
          {unchecked ? null : (
            <span className="flex shrink-0 items-center gap-2 text-[12px] leading-none tabular-nums">
              <span className="inline-block min-w-[3.4ch] text-right text-add-ink">+{file.added}</span>
              <span className="inline-block min-w-[3ch] text-right text-del-ink">-{file.deleted}</span>
            </span>
          )}
        </span>
        </button>
      </Tooltip>
    </div>
  );
}

export function FilesPane({
  files,
  totalFiles,
  currentFileObj,
  unchangedPrior,
  changedSince,
  onCarryOverUnchanged,
  subsystemFilter,
  onClearSubsystemFilter,
  reviewedMap,
  skipped,
  onSelectFile,
  canReview,
  onToggleFileReviewed,
  onMarkFolderReviewed,
  fileQuery,
  onFileQueryChange,
  hideReviewed,
  onHideReviewedChange,
  categoryFilter,
  onCategoryFilterChange,
  showLowSignal,
  onShowLowSignalChange,
  sortMode,
  onSortModeChange,
  collapsedDirs,
  onCollapsedDirsChange,
}: FilesPaneProps): React.ReactElement {
  const counts = useMemo(() => {
    const c = {
      important: 0,
      risky: 0,
      code: 0,
      tests: 0,
      docs: 0,
      config: 0,
      lock: 0,
      generated: 0,
      other: 0,
      lowSignal: 0,
    };
    for (const info of files) {
      if (!info.lowSignal) c.important += 1;
      if (info.openFindings.length > 0) c.risky += 1;
      if (info.lowSignal) c.lowSignal += 1;
      c[info.category] += 1;
    }
    return c;
  }, [files]);

  const filtered = useMemo(
    () =>
      filterReviewFiles(files, {
        query: fileQuery,
        categoryFilter,
        hideReviewed,
        showLowSignal,
        reviewedMap,
        currentPath: currentFileObj?.path,
      }),
    [files, fileQuery, categoryFilter, hideReviewed, showLowSignal, reviewedMap, currentFileObj?.path],
  );

  const grouped = useMemo(() => groupReviewFiles(filtered, reviewedMap), [filtered, reviewedMap]);
  const listRef = useRef<HTMLDivElement>(null);

  // Keep the selected file visible when chunk navigation or next-unread jumps.
  useEffect(() => {
    const path = currentFileObj?.path;
    const container = listRef.current;
    if (!path || !container) return;
    const row = Array.from(container.querySelectorAll<HTMLElement>('[data-testid^="file-row-"]')).find(
      (el) => el.dataset.testid === `file-row-${path}`,
    );
    if (!row) return;
    const rowRect = row.getBoundingClientRect();
    const listRect = container.getBoundingClientRect();
    if (rowRect.top < listRect.top) {
      container.scrollTop -= listRect.top - rowRect.top + 4;
    } else if (rowRect.bottom > listRect.bottom) {
      container.scrollTop += rowRect.bottom - listRect.bottom + 4;
    }
  }, [currentFileObj?.path, filtered.length]);

  const lowSignalHidden =
    !showLowSignal && !fileQuery.trim() && (categoryFilter === "all" || categoryFilter === "important")
      ? Math.max(0, counts.lowSignal - filtered.filter((info) => info.lowSignal).length)
      : 0;
  const filtersNarrow = fileQuery.trim() !== "" || categoryFilter !== "all" || hideReviewed;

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
      <div className="flex flex-col gap-2.5 border-b border-line px-3 py-3">
        <div className="relative">
          <Search className="absolute left-3 top-1/2 size-4 -translate-y-1/2 text-ink-subtle" />
          <Input
            value={fileQuery}
            onChange={(e) => onFileQueryChange(e.target.value)}
            placeholder="Search files or paths"
            aria-label="Search files"
            className="h-9 pl-9 pr-8 text-[13.5px]"
            data-testid="file-filter-input"
          />
          {fileQuery ? (
            <button
              type="button"
              aria-label="Clear file search"
              data-testid="file-filter-clear"
              onClick={() => onFileQueryChange("")}
              className="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
            >
              <X className="size-4" />
            </button>
          ) : null}
        </div>

        <div className="flex items-center gap-2">
          <SelectField
            aria-label="Filter files by risk, impact or change type"
            data-testid="file-type-filter"
            value={categoryFilter}
            onChange={(e) => onCategoryFilterChange(e.target.value as FileCategoryFilter)}
            wrapperClassName="min-w-0 flex-1"
            className="h-8 w-full truncate text-[12.5px]"
          >
            <option value="all">All changes ({totalFiles})</option>
            <option value="important">Code &amp; config ({counts.important})</option>
            <option value="risky">With findings ({counts.risky})</option>
            <option value="code">Code ({counts.code})</option>
            <option value="tests">Tests ({counts.tests})</option>
            <option value="docs">Docs ({counts.docs})</option>
            <option value="config">Config ({counts.config})</option>
            <option value="lock">Lockfiles ({counts.lock})</option>
            <option value="generated">Generated ({counts.generated})</option>
          </SelectField>
          <Tooltip content="Show findings, code and large changes first" side="bottom" portal className="shrink-0">
            <button
              type="button"
              data-testid="file-sort-impact"
              aria-pressed={sortMode === "impact"}
              onClick={() => onSortModeChange(sortMode === "impact" ? "patch" : "impact")}
              className={cn(
                "inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 text-[12px] font-medium transition-colors duration-150",
                sortMode === "impact"
                  ? "border-ink bg-ink text-surface"
                  : "border-line-strong bg-surface text-ink-muted hover:bg-surface-hover hover:text-ink",
              )}
            >
              <ArrowUpDown className="size-3.5" />
              {sortMode === "impact" ? "Important first" : "Patch order"}
            </button>
          </Tooltip>
        </div>

        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[12.5px] text-ink-muted">
          <label className="flex cursor-pointer select-none items-center gap-2">
            <Checkbox
              checked={hideReviewed}
              onCheckedChange={onHideReviewedChange}
              aria-label="Hide read files"
              data-testid="file-hide-read"
              className="size-[16px]"
            />
            Hide read
          </label>
          <Tooltip content="Docs, tests, lockfiles and generated files" side="bottom" portal>
            <button
              type="button"
              data-testid="file-low-signal-toggle"
              aria-pressed={showLowSignal}
              onClick={() => onShowLowSignalChange(!showLowSignal)}
              className="cursor-pointer rounded px-1 py-0.5 text-[12.5px] font-medium text-ink-subtle underline-offset-2 hover:bg-surface-hover hover:text-ink hover:underline"
            >
              {showLowSignal ? "Collapse low-signal" : "Show low-signal"} ({counts.lowSignal})
            </button>
          </Tooltip>
          {canReview && unchangedPrior.size > 0 ? (
            <button
              type="button"
              data-testid="carry-over-reviewed-btn"
              onClick={() => void onCarryOverUnchanged()}
              className="cursor-pointer rounded px-1 py-0.5 text-[12.5px] font-medium text-ok hover:bg-surface-hover"
            >
              Carry over {unchangedPrior.size} unchanged
            </button>
          ) : null}
        </div>

        {filtersNarrow ? (
          <p className="text-[12px] tabular-nums text-ink-subtle" data-testid="file-filter-summary">
            Showing {filtered.length} of {totalFiles} files
          </p>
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

      <div ref={listRef} className="min-h-0 flex-1 overflow-y-auto" data-testid="file-list">
        {totalFiles === 0 ? (
          <p className="px-3 py-4 text-[13.5px] text-ink-muted">No files were captured.</p>
        ) : filtered.length === 0 ? (
          <div className="flex flex-col items-start gap-2 px-3 py-4 text-[13.5px] text-ink-muted">
            <p>
              {hideReviewed && !fileQuery.trim()
                ? "Every file is read."
                : "No file matches the active filters."}
            </p>
            {hideReviewed ? (
              <button
                type="button"
                onClick={() => onHideReviewedChange(false)}
                className="cursor-pointer text-[12.5px] font-medium text-ink underline-offset-2 hover:underline"
              >
                Show read files
              </button>
            ) : null}
          </div>
        ) : (
          grouped.map((group) => {
            const dirCollapsed = collapsedDirs.has(group.directory);
            const label = group.directory === "Root" ? "Root" : group.directory;
            return (
              <section key={group.directory} aria-label={`${label}, ${plural(group.files.length, "file")}`}>
                <div className="flex items-center gap-1 border-t border-line px-2 pr-2 first:border-t-0">
                  <Tooltip content={<span className="break-all font-mono">{label}</span>} side="right" portal className="min-w-0 flex-1">
                    <button
                      type="button"
                      aria-expanded={!dirCollapsed}
                      onClick={() => toggleDir(group.directory)}
                      className="flex w-full min-w-0 cursor-pointer items-center gap-1.5 px-1.5 py-2 text-left text-[12.5px] font-medium text-ink-subtle hover:text-ink"
                    >
                      {dirCollapsed ? (
                        <ChevronRight className="size-3.5 shrink-0" />
                      ) : (
                        <ChevronDown className="size-3.5 shrink-0" />
                      )}
                      <span className="truncate">{label}</span>
                      <span className="ml-0.5 shrink-0 text-[11.5px] font-normal tabular-nums text-ink-subtle">
                        {group.files.length}
                      </span>
                    </button>
                  </Tooltip>
                  {canReview && group.unread > 0 ? (
                    <button
                      type="button"
                      data-testid={`mark-folder-read-${group.directory}`}
                      onClick={() => void onMarkFolderReviewed(group.files.map((info) => info.file), group.directory)}
                      className="shrink-0 cursor-pointer rounded px-1.5 py-0.5 text-[11.5px] font-medium text-ink-subtle hover:bg-surface-hover hover:text-ink"
                    >
                      Mark read
                    </button>
                  ) : null}
                </div>
                {dirCollapsed
                  ? null
                  : group.files.map((info) => {
                      const file = info.file;
                      const active = currentFileObj?.path === file.path;
                      const reviewed = Boolean(reviewedMap.get(file.path));
                      return (
                        <FileRow
                          key={file.path}
                          info={info}
                          active={active}
                          reviewed={reviewed}
                          canReview={canReview}
                          changedSince={changedSince.has(file.path)}
                          unchangedPrior={unchangedPrior.has(file.path)}
                          skipped={skipped.has(file.path)}
                          onSelectFile={onSelectFile}
                          onToggleFileReviewed={onToggleFileReviewed}
                        />
                      );
                    })}
              </section>
            );
          })
        )}
        {lowSignalHidden > 0 ? (
          <div className="border-t border-line px-3 py-3 text-[12px] text-ink-subtle">
            <p>
              {lowSignalHidden} docs, tests, lockfiles and generated files are collapsed.
            </p>
            <button
              type="button"
              onClick={() => onShowLowSignalChange(true)}
              className="mt-1 cursor-pointer font-medium text-ink underline-offset-2 hover:underline"
            >
              Show low-signal files
            </button>
          </div>
        ) : null}
      </div>
    </>
  );
}
