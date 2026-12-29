import React from "react";
import {
  ArrowLeft,
  ChevronDown,
  ClipboardCopy,
  Ellipsis,
  ExternalLink,
  Info,
  Maximize2,
  Minimize2,
  RotateCw,
} from "lucide-react";
import type { PullRequestRevision, Run } from "@/api/client";
import { Button } from "@/components/ui/button";
import { DropdownMenu } from "@/components/ui/dropdown-menu";
import { Alert, SelectField } from "@/components/ui/primitives";
import { Tooltip } from "@/components/ui/tooltip";
import { cn, shortSha } from "@/lib/utils";
import { plural, type VerdictLine } from "@/lib/verdict";

export interface DeskHeaderProps {
  narrow: boolean;
  revisionMeta: PullRequestRevision | undefined;
  localMode: boolean;
  title: string;
  snapshotId: string;
  siblingRevisions: PullRequestRevision[];
  onSelectSnapshot: (snapshotId: string) => void;
  onBack: () => void;
  diffHead: string;
  line: VerdictLine;
  detailsOpen: boolean;
  onToggleDetails: () => void;
  focusMode: boolean;
  onToggleFocusMode: () => void;
  askOpen: boolean;
  onOpenAsk: () => void;
  activeRun: Run | null;
  canReview: boolean;
  canPreviewPublish: boolean;
  rerunning: boolean;
  onRerun: (mode?: "full" | "quick_checks") => void | Promise<void>;
  onCopyForAgent?: () => void;
  workMode?: "overview" | "triage";
  openCount: number;
  onOpenPreview: () => void;
  onOpenDeck: () => void;
  onOpenAboutSheet: () => void;
}

export function DeskHeader({
  narrow,
  revisionMeta,
  localMode,
  title,
  snapshotId,
  siblingRevisions,
  onSelectSnapshot,
  onBack,
  diffHead,
  line,
  detailsOpen,
  onToggleDetails,
  focusMode,
  onToggleFocusMode,
  askOpen,
  onOpenAsk,
  activeRun,
  canReview,
  canPreviewPublish,
  rerunning,
  onRerun,
  onCopyForAgent,
  workMode = "overview",
  openCount,
  onOpenPreview,
  onOpenDeck,
  onOpenAboutSheet,
}: DeskHeaderProps): React.ReactElement {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="flex w-full min-w-0 flex-1 flex-col gap-2 lg:w-auto">
        <div className="flex items-start gap-2">
          <Tooltip content="Back to overview" side="bottom">
            <Button
              variant="ghost"
              size="icon"
              className="-ml-2 mt-0.5 size-9 shrink-0"
              onClick={onBack}
              data-testid="desk-back-btn"
              aria-label="Back to overview"
            >
              <ArrowLeft className="size-5" />
            </Button>
          </Tooltip>
          <h1 className="min-w-0 flex-1 text-[24px] font-semibold leading-tight tracking-[-0.02em] text-ink line-clamp-2 max-sm:text-[19px]">
            {!localMode && revisionMeta ? `#${revisionMeta.pullRequestNumber} ` : ""}
            {title}
          </h1>
          <Button
            variant="ghost"
            size="icon"
            className="-mr-2 shrink-0 lg:hidden"
            data-testid="desk-more-btn"
            aria-label="About this patch, run again, downloads"
            onClick={onOpenAboutSheet}
          >
            <Ellipsis className="size-5" />
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[13px] text-ink-subtle">
          {revisionMeta?.prAuthor && !localMode ? (
            <span className="hidden sm:inline">@{revisionMeta.prAuthor}</span>
          ) : null}
          {revisionMeta?.headRef && !localMode ? (
            <span className="hidden font-mono text-[12.5px] md:inline">
              {revisionMeta.headRef}{revisionMeta.baseRef ? ` -> ${revisionMeta.baseRef}` : ""}
            </span>
          ) : null}
          {revisionMeta?.prUrl ? (
            <a
              href={revisionMeta.prUrl}
              target="_blank"
              rel="noreferrer"
              aria-label="Open pull request on GitHub"
              className="hidden items-center text-ink-subtle hover:text-ink sm:inline-flex"
            >
              <ExternalLink className="size-4" />
            </a>
          ) : null}
          {siblingRevisions.length > 1 ? (
            <SelectField
              aria-label="Commit"
              value={snapshotId}
              onChange={(e) => onSelectSnapshot(e.target.value)}
              wrapperClassName="max-sm:w-[120px] max-sm:shrink-0"
              className="h-8 truncate font-mono text-[12.5px]"
            >
              {siblingRevisions.map((r, i) => (
                <option key={r.snapshotId} value={r.snapshotId}>
                  {shortSha(r.head).slice(0, 8)}
                  {i === 0 && !narrow ? " (latest)" : ""}
                </option>
              ))}
            </SelectField>
          ) : (
            <span className="font-mono text-[12.5px] text-ink-subtle">{shortSha(diffHead).slice(0, 8)}</span>
          )}
        </div>
        <p
          className="max-w-[82ch] text-[15.5px] leading-relaxed text-ink-muted max-sm:text-[18px] max-sm:leading-snug max-sm:tracking-[-0.01em]"
          data-testid="desk-verdict"
        >
          <strong className="font-semibold text-ink">{line.headline}</strong> {line.detail}
        </p>
      </div>

      <div className="hidden flex-wrap items-center gap-1.5 lg:flex">
        <Button
          variant="ghost"
          size="sm"
          data-testid="desk-details-toggle"
          aria-expanded={detailsOpen}
          onClick={onToggleDetails}
        >
          <Info className="hidden size-4 sm:block" />
          Details
        </Button>
        <Tooltip content="Only the river and the diff (f)" side="bottom">
          <Button
            variant="ghost"
            size="sm"
            className="hidden lg:inline-flex"
            data-testid="focus-mode-btn"
            aria-pressed={focusMode}
            onClick={onToggleFocusMode}
          >
            {focusMode ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
            {focusMode ? "Leave focus" : "Focus"}
          </Button>
        </Tooltip>
        <Tooltip content="Ask a grounded question about this exact reviewed commit">
          <Button
            variant="outline"
            size="sm"
            data-testid="ask-open-btn"
            aria-haspopup="dialog"
            aria-expanded={askOpen}
            disabled={!activeRun}
            onClick={onOpenAsk}
          >
            Ask
          </Button>
        </Tooltip>
        {onCopyForAgent && openCount > 0 ? (
          <Tooltip content="Copy all open findings for your coding agent">
            <Button variant="outline" size="sm" data-testid="copy-for-agent-btn" onClick={onCopyForAgent}>
              <ClipboardCopy className="size-3.5" />
              Copy for agent
            </Button>
          </Tooltip>
        ) : null}
        {canReview ? (
          <>
            <div className="inline-flex items-center">
              <Button
                variant={canPreviewPublish || activeRun?.state === "pending" ? "outline" : "default"}
                size="sm"
                data-testid="rerun-btn"
                disabled={rerunning}
                onClick={() => void onRerun("full")}
                className="rounded-r-none"
              >
                <RotateCw className={cn("size-3.5", rerunning && "animate-spin")} />
                {rerunning ? "Starting" : "Review again"}
              </Button>
              <DropdownMenu
                trigger={
                  <Button
                    variant={canPreviewPublish || activeRun?.state === "pending" ? "outline" : "default"}
                    size="sm"
                    disabled={rerunning}
                    aria-label="More review actions"
                    className="rounded-l-none border-l-0 px-1.5"
                  >
                    <ChevronDown className="size-3.5" />
                  </Button>
                }
                items={[
                  {
                    label: "Review again (full AI + checks)",
                    onSelect: () => void onRerun("full"),
                    testId: "rerun-full-item",
                  },
                  {
                    label: "Repeat quick checks only",
                    onSelect: () => void onRerun("quick_checks"),
                    testId: "rerun-quick-item",
                  },
                ]}
              />
            </div>
            <Button
              variant={canPreviewPublish && openCount === 0 ? "default" : "outline"}
              size="sm"
              data-testid="publish-preview-btn"
              onClick={onOpenPreview}
            >
              Preview comment
            </Button>
            {openCount > 0 && workMode === "triage" ? (
              <Tooltip content="One finding at a time (t)">
                <Button size="sm" data-testid="desk-decide-btn" onClick={onOpenDeck}>
                  Decide {plural(openCount, "finding")}
                </Button>
              </Tooltip>
            ) : null}
          </>
        ) : (
          <span className="text-[13px] text-ink-subtle" data-testid="read-only-badge">Read-only access</span>
        )}
      </div>
    </div>
  );
}

export interface HistoricalAlertProps {
  isHistorical: boolean;
  latestSibling: PullRequestRevision | undefined;
  onSelectSnapshot: (snapshotId: string) => void;
}

export function HistoricalAlert({
  isHistorical,
  latestSibling,
  onSelectSnapshot,
}: HistoricalAlertProps): React.ReactElement | null {
  if (!isHistorical || !latestSibling) return null;
  return (
    <Alert variant="amber" className="mt-3 hidden flex-row flex-wrap items-center justify-between gap-2 py-2 lg:flex">
      <span className="text-[13px]">This is an older commit. A newer one is ready to read.</span>
      <Button size="sm" onClick={() => onSelectSnapshot(latestSibling.snapshotId)}>
        Go to latest
      </Button>
    </Alert>
  );
}
