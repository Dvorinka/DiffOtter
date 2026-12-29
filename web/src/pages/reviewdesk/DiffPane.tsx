import React, { useRef } from "react";
import { ChevronRight } from "lucide-react";
import type { DiffFile, Finding, ReviewNote, Run, SnapshotDiff } from "@/api/client";
import { DiffViewer } from "@/components/DiffViewer";
import type { DiffMode, ReviewAnchor, TriageDisposition } from "@/components/diff/model";
import { EmptyState } from "@/components/Page";
import { Churn } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import { asSentence } from "@/lib/utils";
import type { CreateNoteInput } from "./helpers";

export interface DiffPaneProps {
  sectionRef: React.RefObject<HTMLElement | null>;
  diff: SnapshotDiff;
  currentFileObj: DiffFile | null;
  activeRun: Run | null;
  navSlide: string;
  fileAt: number;
  openFile: (path: string) => void;
  localMode: boolean;
  localCaptureMode?: "working_tree" | "staged" | "base";
  onSwitchLocalMode?: (mode: "working_tree" | "staged" | "base") => void;
  findings: Finding[];
  notes: ReviewNote[];
  diffMode: DiffMode;
  onModeChange: (mode: DiffMode) => void;
  highlightedAnchor: ReviewAnchor | null;
  selectedFindingId: string | null;
  onSelectFinding: (id: string) => void;
  reviewed: boolean;
  changedSince: boolean;
  canReview: boolean;
  nextUnread: DiffFile | undefined;
  isRead: boolean;
  onReadAndAdvance: (path: string) => void | Promise<void>;
  onToggleReviewed?: () => void;
  onQuickDisposition?: (id: string, disposition: TriageDisposition) => Promise<void>;
  onCreateNote?: (input: CreateNoteInput) => Promise<void>;
  onToggleNoteResolved?: (noteId: string, resolved: boolean) => Promise<void>;
  editorUrl: string | null;
}

export function DiffPane({
  sectionRef,
  diff,
  currentFileObj,
  activeRun,
  navSlide,
  fileAt,
  openFile,
  localMode,
  localCaptureMode,
  onSwitchLocalMode,
  findings,
  notes,
  diffMode,
  onModeChange,
  highlightedAnchor,
  selectedFindingId,
  onSelectFinding,
  reviewed,
  changedSince,
  canReview,
  nextUnread,
  isRead,
  onReadAndAdvance,
  onToggleReviewed,
  onQuickDisposition,
  onCreateNote,
  onToggleNoteResolved,
  editorUrl,
}: DiffPaneProps): React.ReactElement {
  const swipe = useRef<{ x: number; y: number } | null>(null);

  return (
    <section
      ref={sectionRef}
      aria-label="Diff"
      className="min-w-0 scroll-mt-[112px]"
      onTouchStart={(e) => {
        const t = e.touches[0];
        // Leave sideways drags to code that scrolls sideways.
        const scrolls = (e.target as HTMLElement).closest("pre");
        swipe.current = t && !(scrolls && scrolls.scrollWidth > scrolls.clientWidth) ? { x: t.clientX, y: t.clientY } : null;
      }}
      onTouchEnd={(e) => {
        const from = swipe.current;
        const t = e.changedTouches[0];
        swipe.current = null;
        if (!from || !t) return;
        const dx = t.clientX - from.x;
        if (Math.abs(dx) < 72 || Math.abs(dx) < 2 * Math.abs(t.clientY - from.y)) return;
        const to = diff.files[fileAt + (dx < 0 ? 1 : -1)];
        if (to) openFile(to.path);
      }}
    >
      {!diff.complete ? (
        <div className="panel flex flex-col items-center gap-3 px-6 py-14 text-center" data-testid="diff-unavailable">
          <span className="hatched block h-4 w-40 rounded-[5px]" aria-hidden="true" />
          <h2 className="text-base font-semibold text-ink">
            {activeRun?.state === "pending" ? "The patch is still being fetched" : "There is no full patch to read"}
          </h2>
          <p className="max-w-[52ch] text-sm text-ink-muted">
            {activeRun?.state === "pending"
              ? "It opens here once the capture is complete. Where it is now:"
              : "DiffOtter never treats a partial capture as a clean review. Here is what stopped it:"}
          </p>
          {diff.incompleteReasons?.map((reason) => (
            <p key={reason} className="max-w-[60ch] text-sm font-medium text-ink">{asSentence(reason)}</p>
          ))}
        </div>
      ) : currentFileObj ? (
        <div key={currentFileObj.path} className={navSlide}>
          <DiffViewer
            key={currentFileObj.path}
            file={currentFileObj}
            findings={findings}
            notes={notes}
            mode={diffMode}
            onModeChange={onModeChange}
            highlightedAnchor={highlightedAnchor}
            selectedFindingId={selectedFindingId}
            reviewed={reviewed}
            changedSince={changedSince}
            readOnly={!canReview}
            stickyHeaderClass="lg:sticky lg:top-[105px] lg:z-10"
            onToggleReviewed={onToggleReviewed}
            onSelectFinding={onSelectFinding}
            onQuickDisposition={onQuickDisposition}
            onCreateNote={onCreateNote}
            onToggleNoteResolved={onToggleNoteResolved}
            editorUrl={editorUrl}
            footer={
              nextUnread ? (
                <button
                  type="button"
                  data-testid="desk-next-file"
                  onClick={() =>
                    canReview && !isRead && !currentFileObj.binary
                      ? void onReadAndAdvance(currentFileObj.path)
                      : openFile(nextUnread.path)
                  }
                  className="hidden w-full cursor-pointer items-center justify-between gap-4 px-4 py-3 text-left transition-colors hover:bg-surface-hover lg:flex"
                >
                  <span className="min-w-0">
                    <span className="block text-[13.5px] font-semibold text-ink">
                      {canReview && !isRead && !currentFileObj.binary
                        ? "Mark read and continue"
                        : "Next unread"}
                    </span>
                    <span className="block truncate font-mono text-[12.5px] text-ink-subtle">
                      {nextUnread.path}
                    </span>
                  </span>
                  <span className="flex shrink-0 items-center gap-3">
                    <Churn added={nextUnread.added} deleted={nextUnread.deleted} className="text-[13px]" />
                    <ChevronRight className="size-4 text-ink-subtle" />
                  </span>
                </button>
              ) : undefined
            }
          />
        </div>
      ) : localMode && localCaptureMode ? (
        <div className="panel px-6 py-10" data-testid="local-clean-switcher">
          <div className="mx-auto flex max-w-[58ch] flex-col items-center gap-3 text-center">
            <h2 className="text-base font-semibold text-ink">
              {localCaptureMode === "staged"
                ? "Nothing staged yet"
                : localCaptureMode === "base"
                  ? "No changes against the base branch"
                  : "Clean working tree"}
            </h2>
            <p className="text-sm text-ink-muted">
              {localCaptureMode === "staged"
                ? "The index has no changes to review. Check the working tree, or compare the branch with its base."
                : localCaptureMode === "base"
                  ? "This branch matches the base capture. Check the working tree or staged changes."
                  : "Nothing changed in the working tree. Check staged changes, or compare this branch with its base."}
            </p>
            <div className="flex flex-wrap justify-center gap-2">
              {localCaptureMode !== "staged" ? (
                <Button
                  size="sm"
                  data-testid="local-clean-switch-staged"
                  onClick={() => onSwitchLocalMode?.("staged")}
                >
                  Check staged changes
                </Button>
              ) : null}
              {localCaptureMode !== "base" ? (
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="local-clean-switch-base"
                  onClick={() => onSwitchLocalMode?.("base")}
                >
                  Compare with base
                </Button>
              ) : null}
              {localCaptureMode !== "working_tree" ? (
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="local-clean-switch-working"
                  onClick={() => onSwitchLocalMode?.("working_tree")}
                >
                  Working tree
                </Button>
              ) : null}
            </div>
          </div>
        </div>
      ) : (
        <div className="panel">
          {activeRun?.state === "failed" ? (
            <EmptyState title="No patch to show">The run failed and stored no files.</EmptyState>
          ) : (
            <EmptyState title="Nothing changed">The capture is complete and has no files in it.</EmptyState>
          )}
        </div>
      )}
    </section>
  );
}
