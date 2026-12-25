import React from "react";
import type { DiffFile, Finding, Run, SnapshotDiff } from "@/api/client";
import { Current, CurrentLegend } from "@/components/Current";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";

export interface RiverSectionProps {
  snapshotId: string;
  diff: SnapshotDiff;
  findings: Finding[];
  reviewedMap: Map<string, boolean>;
  skipped: Map<string, string>;
  changedSince: Set<string>;
  selectedPath?: string;
  selectedFindingId: string | null;
  onSelectFile: (path: string) => void;
  onSelectFinding: (finding: Finding) => void;
  reviewedCount: number;
  textFiles: DiffFile[];
  unread: DiffFile[];
  unreadLines: number;
  localStatePersisted: boolean;
  localStatePersistError?: string;
  riverClear: boolean;
  activeRun: Run | null;
  onPreviewComment: () => void;
  onDownloadPrompt: () => void | Promise<void>;
}

export function RiverSection({
  snapshotId,
  diff,
  findings,
  reviewedMap,
  skipped,
  changedSince,
  selectedPath,
  selectedFindingId,
  onSelectFile,
  onSelectFinding,
  reviewedCount,
  textFiles,
  unread,
  unreadLines,
  localStatePersisted,
  localStatePersistError,
  riverClear,
  activeRun,
  onPreviewComment,
  onDownloadPrompt,
}: RiverSectionProps): React.ReactElement {
  return (
    <>
      {diff.files.length > 0 ? (
        <div className={cn("sticky top-0 z-20 -mx-1.5 bg-canvas px-1.5 pb-2 pt-4 max-sm:-mx-4 max-sm:px-4", riverClear && "river-clear")}>
          <div className="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
            <span className="flex flex-wrap items-baseline gap-x-2 text-[13px] text-ink-subtle">
              <span>
                <span className="font-semibold tabular-nums text-ink" data-testid="file-review-progress">
                  {reviewedCount} of {textFiles.length} read
                </span>
                {unreadLines > 0 ? `, ${plural(unreadLines, "changed line")} to go` : null}
              </span>
              {unread.length > 0 && unreadLines > 0 ? (
                <span className="tabular-nums text-xs text-ink-subtle" data-testid="reading-pace-strip">
                  about {Math.max(1, Math.ceil(unreadLines / 60))} min left ({plural(unread.length, "file")})
                </span>
              ) : null}
              {localStatePersisted ? (
                <span className="text-xs text-ok" data-testid="local-state-saved">
                  Local state saved
                </span>
              ) : null}
              {localStatePersistError ? (
                <span className="text-xs text-danger" data-testid="local-state-error" role="status">
                  Local state not saved: {localStatePersistError}
                </span>
              ) : null}
            </span>
            <div className="hidden sm:block">
              <CurrentLegend
                unread={unread.length > 0}
                read={reviewedCount > 0}
                skipped={skipped.size > 0 || diff.files.some((f) => f.binary)}
                changed={changedSince.size > 0}
              />
            </div>
          </div>
          <Current
            key={snapshotId}
            files={diff.files}
            findings={findings}
            reviewed={reviewedMap}
            skipped={skipped}
            changedSince={changedSince}
            selectedPath={selectedPath}
            selectedFindingId={selectedFindingId}
            onSelectFile={onSelectFile}
            onSelectFinding={onSelectFinding}
          />
        </div>
      ) : null}

      {riverClear ? (
        <div
          data-testid="river-clear-banner"
          className="panel mt-2 flex flex-wrap items-center justify-between gap-2 border-ok/35 px-4 py-2.5 text-sm"
        >
          <p className="text-ink-muted">
            <strong className="font-semibold text-ink">All read and decided.</strong>
            {findings.length > 0 ? ` ${findings.length} ${findings.length === 1 ? "finding" : "findings"} settled.` : ""}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" onClick={onPreviewComment}>
              Preview comment
            </Button>
            {activeRun ? (
              <Button size="sm" variant="outline" onClick={() => void onDownloadPrompt()}>
                Agent prompt
              </Button>
            ) : null}
          </div>
        </div>
      ) : null}
    </>
  );
}
