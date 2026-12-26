import React from "react";
import { RotateCw } from "lucide-react";
import type { DiffFile, Finding, Run, SnapshotDiff, SnapshotSummaryResponse } from "@/api/client";
import { RiverBank } from "@/components/Current";
import { Churn, RiskMeter } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  SheetContent,
} from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { plural, type VerdictLine } from "@/lib/verdict";

export type DeskSheetName = "files" | "evidence" | "about";

export interface DeskSheetProps {
  sheet: DeskSheetName | null;
  onSheetChange: (sheet: DeskSheetName | null) => void;
  diff: SnapshotDiff;
  findings: Finding[];
  reviewedMap: Map<string, boolean>;
  skipped: Map<string, string>;
  changedSince: Set<string>;
  currentFileObj: DiffFile | null;
  onSelectFile: (path: string) => void;
  canReview: boolean;
  onToggleFileReviewed: (path: string) => void | Promise<void>;
  reviewedCount: number;
  textFilesCount: number;
  title: string;
  summary: SnapshotSummaryResponse | null;
  unreadLines: number;
  line: VerdictLine;
  activeRun: Run | null;
  rerunning: boolean;
  onRerun: () => void | Promise<void>;
  onOpenPreview: () => void;
  onOpenAsk: () => void;
  evidencePane: React.ReactNode;
  walkthroughTabs: React.ReactNode;
  walkthroughPane: React.ReactNode;
  detailsPane: React.ReactNode;
}

export function DeskSheet({
  sheet,
  onSheetChange,
  diff,
  findings,
  reviewedMap,
  skipped,
  changedSince,
  currentFileObj,
  onSelectFile,
  canReview,
  onToggleFileReviewed,
  reviewedCount,
  textFilesCount,
  title,
  summary,
  unreadLines,
  line,
  activeRun,
  rerunning,
  onRerun,
  onOpenPreview,
  onOpenAsk,
  evidencePane,
  walkthroughTabs,
  walkthroughPane,
  detailsPane,
}: DeskSheetProps): React.ReactElement {
  return (
    <Dialog open={sheet !== null} onOpenChange={(o) => (o ? undefined : onSheetChange(null))}>
      <SheetContent side="right" className="gap-0 p-0" data-testid={sheet ? `desk-sheet-${sheet}` : undefined}>
        {sheet === "files" ? (
          <>
            <DialogHeader className="border-b border-line px-4 pb-3 pt-6">
              <DialogTitle>Files</DialogTitle>
              <DialogDescription>
                {reviewedCount} of {textFilesCount} read. Taller means more lines changed.
              </DialogDescription>
            </DialogHeader>
            <RiverBank
              files={diff.files}
              findings={findings}
              reviewed={reviewedMap}
              skipped={skipped}
              changedSince={changedSince}
              selectedPath={currentFileObj?.path}
              onSelectFile={onSelectFile}
              onToggleRead={canReview ? (path) => void onToggleFileReviewed(path) : undefined}
            />
          </>
        ) : sheet === "evidence" ? (
          <>
            <DialogHeader className="px-4 pb-0 pt-6">
              <DialogTitle>Findings and run</DialogTitle>
              <DialogDescription className="sr-only">Every finding, a guided walk, and facts about the run</DialogDescription>
            </DialogHeader>
            {evidencePane}
          </>
        ) : sheet === "about" ? (
          <>
            <DialogHeader className="border-b border-line px-4 pb-3 pt-6">
              <DialogTitle>{title}</DialogTitle>
              <DialogDescription>
                {summary && diff.files.length > 0
                  ? `${plural(summary.codeFilesChanged, "code file")}, ${plural(summary.testFilesChanged, "test file")}${unreadLines > 0 ? `, ${plural(unreadLines, "changed line")} to read` : ""}`
                  : line.headline}
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-5 overflow-y-auto p-4">
              <div className="grid grid-cols-2 gap-2">
                {canReview ? (
                  <>
                    <Button variant="outline" disabled={rerunning} onClick={() => void onRerun()}>
                      <RotateCw className={cn("size-4", rerunning && "animate-spin")} />
                      {rerunning ? "Starting" : "Run again"}
                    </Button>
                    <Button
                      variant="outline"
                      onClick={() => {
                        onSheetChange(null);
                        onOpenPreview();
                      }}
                    >
                      Preview comment
                    </Button>
                  </>
                ) : null}
                <Button
                  variant="outline"
                  className="col-span-2"
                  data-testid="about-ask-btn"
                  disabled={!activeRun}
                  onClick={() => {
                    onSheetChange(null);
                    onOpenAsk();
                  }}
                >
                  Ask about this review
                </Button>
                <Button variant="outline" className={canReview ? "col-span-2" : "col-span-2"} data-testid="about-evidence" onClick={() => onSheetChange("evidence")}>
                  All findings and run facts
                </Button>
              </div>
              {summary && diff.files.length > 0 ? (
                <section className="flex flex-col gap-3">
                  <div className="flex items-center justify-between gap-3">
                    <RiskMeter score={summary.riskScore} level={summary.riskLevel} />
                    <Churn added={summary.totalAdded} deleted={summary.totalDeleted} className="text-[13px]" />
                  </div>
                  {walkthroughTabs}
                  {walkthroughPane}
                </section>
              ) : null}
              <section className="flex flex-col gap-4 border-t border-line pt-4">{detailsPane}</section>
            </div>
          </>
        ) : null}
      </SheetContent>
    </Dialog>
  );
}
