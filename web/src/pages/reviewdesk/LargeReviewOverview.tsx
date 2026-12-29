import React, { useMemo } from "react";
import { Check, ChevronLeft, ChevronRight } from "lucide-react";
import type { DiffFile, Finding, SnapshotDiff } from "@/api/client";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import {
  buildReviewChunks,
  chunkIndexForPath,
  chunkStartFile,
  formatCount,
  nextUnreadInOrder,
  reviewProgress,
  totalChangedLines,
  type ReviewFileInfo,
} from "./reviewFiles";

export interface LargeReviewOverviewProps {
  diff: SnapshotDiff;
  files: ReviewFileInfo[];
  findings: Finding[];
  reviewedMap: Map<string, boolean>;
  skipped: Map<string, string>;
  changedSince: Set<string>;
  currentFileObj: DiffFile | null;
  isRead: boolean;
  canReview: boolean;
  onSelectFile: (path: string) => void;
  onReadAndAdvance: (path: string) => void | Promise<void>;
  localStatePersisted: boolean;
  localStatePersistError?: string;
}

export function LargeReviewOverview({
  diff,
  files,
  findings,
  reviewedMap,
  changedSince,
  currentFileObj,
  isRead,
  canReview,
  onSelectFile,
  onReadAndAdvance,
  localStatePersisted,
  localStatePersistError,
}: LargeReviewOverviewProps): React.ReactElement {
  const orderedFiles = useMemo(() => files.map((info) => info.file), [files]);
  const progress = useMemo(() => reviewProgress(diff.files, reviewedMap), [diff.files, reviewedMap]);
  const chunks = useMemo(() => buildReviewChunks(orderedFiles, reviewedMap), [orderedFiles, reviewedMap]);
  const currentChunkIndex = chunkIndexForPath(chunks, currentFileObj?.path);
  const currentChunk = chunks[currentChunkIndex];
  const nextUnread =
    nextUnreadInOrder(orderedFiles, reviewedMap, currentFileObj?.path) ??
    nextUnreadInOrder(diff.files, reviewedMap, currentFileObj?.path);
  const codeCount = files.filter((info) => info.category === "code").length;
  const testCount = files.filter((info) => info.category === "tests").length;
  const lowSignalCount = files.filter((info) => info.lowSignal).length;
  const changed = totalChangedLines(diff.files);
  const added = diff.files.reduce((sum, file) => sum + file.added, 0);
  const deleted = diff.files.reduce((sum, file) => sum + file.deleted, 0);
  const openFindings = findings.filter((f) => (f.disposition ?? "open") === "open").length;
  const changedSinceCount = changedSince.size;

  const currentIsUnreadFile = Boolean(
    currentFileObj && canReview && !currentFileObj.binary && !isRead,
  );

  function openChunk(index: number) {
    const chunk = chunks[index];
    if (!chunk) return;
    const file = chunkStartFile(chunk, reviewedMap);
    if (file) onSelectFile(file.path);
  }

  return (
    <section
      className="panel mb-3 flex flex-col gap-3 px-4 py-3.5 sm:px-5"
      aria-label="Large review overview"
      data-testid="large-review-overview"
    >
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <span
              className="text-[21px] font-semibold leading-tight tracking-[-0.01em] text-ink"
              data-testid="review-file-count"
            >
              {formatCount(diff.files.length)} files
            </span>
            <span
              className="text-[15px] font-medium text-ink-muted"
              data-testid="review-line-count"
            >
              {formatCount(changed)} changed lines
            </span>
            <span className="text-[13px] tabular-nums text-ink-subtle" data-testid="review-churn">
              <span className="text-add-ink">+{formatCount(added)}</span>{" "}
              <span className="text-del-ink">-{formatCount(deleted)}</span>
            </span>
          </div>
          <p className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12.5px] leading-normal text-ink-subtle">
            <span>
              Large review: {plural(codeCount, "code file")}, {plural(testCount, "test file")}.
              {lowSignalCount > 0
                ? ` ${plural(lowSignalCount, "low-signal file")} collapsed in the file list.`
                : ""}
            </span>
            {openFindings > 0 ? (
              <span className="font-medium text-amber-ink">{plural(openFindings, "open finding")}</span>
            ) : null}
            {changedSinceCount > 0 ? (
              <span>
                {plural(changedSinceCount, "file")} changed since you read it
              </span>
            ) : null}
            {localStatePersisted ? (
              <span className="text-ok" data-testid="local-state-saved">
                Local state saved
              </span>
            ) : null}
            {localStatePersistError ? (
              <span className="text-danger" data-testid="local-state-error" role="status">
                Local state not saved: {localStatePersistError}
              </span>
            ) : null}
          </p>
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {currentIsUnreadFile && currentFileObj ? (
            <Button
              size="sm"
              data-testid="large-review-mark-next"
              onClick={() => void onReadAndAdvance(currentFileObj.path)}
            >
              <Check className="size-4" />
              Mark read and continue
            </Button>
          ) : nextUnread ? (
            <Button
              size="sm"
              data-testid="large-review-next-unread"
              onClick={() => onSelectFile(nextUnread.path)}
            >
              Next unread
              <ChevronRight className="size-4" />
            </Button>
          ) : (
            <span className="inline-flex items-center gap-1.5 text-[13px] font-medium text-ok">
              <Check className="size-4" />
              Every file is read
            </span>
          )}
        </div>
      </div>

      <div className="flex flex-col gap-1.5">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5">
          <p className="text-[13px] text-ink-muted" data-testid="file-review-progress">
            <strong className="font-semibold tabular-nums text-ink">{progress.reviewedFiles}</strong> of{" "}
            {progress.textFiles} files read
          </p>
          <p className="text-[12.5px] tabular-nums text-ink-subtle">
            {progress.percent}% of changed lines read
          </p>
        </div>
        <div
          role="progressbar"
          aria-label="Review progress"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={progress.percent}
          aria-valuetext={`${progress.reviewedFiles} of ${progress.textFiles} files read, ${progress.percent}% of changed lines`}
          data-testid="review-progress-bar"
          className="relative h-2.5 w-full overflow-hidden rounded-full border border-line bg-surface-inset"
        >
          <div
            className="review-progress-fill h-full rounded-full bg-[var(--seg-done)]"
            style={{ width: `${progress.percent}%` }}
          />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-[12.5px] text-ink-subtle">
          <span className="tabular-nums" data-testid="large-review-chunk-status">
            {currentChunk ? (
              <>
                Chunk {currentChunk.index + 1} of {chunks.length}, files {currentChunk.from}–{currentChunk.to},{" "}
                {formatCount(currentChunk.changedLines)} changed lines
              </>
            ) : (
              `${plural(chunks.length, "chunk")}`
            )}
          </span>
          {nextUnread ? (
            <span className="hidden min-w-0 max-w-[46ch] truncate md:inline" data-testid="review-next-unread-label">
              Next unread: <span className="font-mono text-[12px] text-ink-muted">{nextUnread.path}</span>
            </span>
          ) : null}
          <span className="flex items-center gap-1.5">
            <Button
              variant="outline"
              size="sm"
              data-testid="review-prev-chunk"
              className="h-7 px-2.5 text-[12px]"
              disabled={currentChunkIndex <= 0}
              onClick={() => openChunk(currentChunkIndex - 1)}
            >
              <ChevronLeft className="size-3.5" />
              Previous chunk
            </Button>
            <Button
              variant="outline"
              size="sm"
              data-testid="review-next-chunk"
              className="h-7 px-2.5 text-[12px]"
              disabled={currentChunkIndex >= chunks.length - 1}
              onClick={() => openChunk(currentChunkIndex + 1)}
            >
              Next chunk
              <ChevronRight className="size-3.5" />
            </Button>
          </span>
        </div>
      </div>

      <div
        className="flex items-stretch gap-1.5 overflow-x-auto pb-0.5"
        role="group"
        aria-label="Review chunks"
        data-testid="large-review-chunk-rail"
      >
        {chunks.map((chunk) => {
          const active = chunk.index === currentChunkIndex;
          const complete = chunk.files.every((file) => file.binary || reviewedMap.get(file.path));
          const pct = chunk.changedLines > 0 ? Math.round((chunk.readLines / chunk.changedLines) * 100) : complete ? 100 : 0;
          return (
            <button
              key={chunk.index}
              type="button"
              data-testid={`review-chunk-${chunk.index}`}
              aria-current={active ? "step" : undefined}
              aria-label={`Chunk ${chunk.index + 1}, files ${chunk.from} to ${chunk.to}, ${chunk.readFiles} of ${chunk.files.length} files read, ${formatCount(chunk.changedLines)} changed lines`}
              onClick={() => openChunk(chunk.index)}
              className={cn(
                "flex min-w-[108px] flex-1 shrink-0 cursor-pointer flex-col gap-1 rounded-lg border px-2.5 py-1.5 text-left transition-colors duration-150",
                active
                  ? "border-ink bg-surface-hover"
                  : "border-line bg-surface hover:border-line-strong hover:bg-surface-hover",
              )}
            >
              <span className="flex items-center justify-between gap-2 whitespace-nowrap text-[12px] font-medium text-ink">
                <span>Chunk {chunk.index + 1}</span>
                <span className="text-[11px] font-normal tabular-nums text-ink-subtle">
                  {chunk.from}–{chunk.to}
                </span>
              </span>
              <span className="h-1.5 overflow-hidden rounded-full bg-surface-inset">
                <span
                  className={cn("block h-full rounded-full", complete ? "bg-[var(--seg-done)]" : "bg-ink-subtle")}
                  style={{ width: `${pct}%` }}
                />
              </span>
              <span className="flex items-center justify-between gap-2 whitespace-nowrap text-[11px] tabular-nums text-ink-subtle">
                <span>
                  {chunk.readFiles}/{chunk.files.length} read
                </span>
                <span>{formatCount(chunk.changedLines)}</span>
              </span>
            </button>
          );
        })}
      </div>
    </section>
  );
}
