import React from "react";
import { Check, Copy, ExternalLink } from "lucide-react";
import type { PublishIntent } from "@/api/client";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  SheetContent,
} from "@/components/ui/dialog";
import { Alert, Textarea } from "@/components/ui/primitives";
import { safeLinkHref } from "@/lib/publishMarkdown";
import {
  derivePublishGates,
  describeCommitContext,
  describeHeadFreshness,
  describeIntentState,
  inspectPreviewBody,
  shortHead,
  type GateTone,
} from "@/lib/publishPreview";
import { cn, shortSha } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import { publishIntentLabel } from "./helpers";
import { PublishMarkdown } from "./PublishMarkdown";

export interface PublishPreviewSheetProps {
  previewOpen: boolean;
  onPreviewOpenChange: (open: boolean) => void;
  diffHead: string;
  publishGloballyEnabled: boolean;
  repoPublishEnabled: boolean;
  autoPublishMode?: string;
  canWriteChecks: boolean;
  canWritePRs: boolean;
  canPreviewPublish: boolean;
  previewPolicyJSON: string;
  onPreviewPolicyJSONChange: (value: string) => void;
  canReview: boolean;
  canOperate: boolean;
  previewLoading: boolean;
  publishingMode: string | null;
  publishIntents: PublishIntent[];
  copiedKey: string | null;
  onCopyText: (key: string, text: string) => void | Promise<void>;
  onGeneratePreview: () => void | Promise<void>;
  onPublishLive: (mode: "advisory_check" | "review_comment") => void | Promise<void>;
  /** Real revision and run facts already loaded by the Review Desk. */
  previousHead?: string;
  latestHead?: string;
  snapshotComplete?: boolean;
  activeRunState?: string;
  runIncompleteReasons?: string[];
  snapshotIncompleteReasons?: string[];
}

function gateTextTone(tone: GateTone): string {
  return tone === "ok" ? "text-ok" : tone === "blocked" ? "text-ink" : "text-ink-muted";
}

function gateDotTone(tone: GateTone): string {
  return tone === "ok" ? "bg-ok" : tone === "blocked" ? "border border-danger bg-transparent" : "bg-line-strong";
}

function RiverBranchMotif(): React.ReactElement {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 220 64"
      preserveAspectRatio="xMaxYMid slice"
      className="pointer-events-none absolute right-0 top-0 hidden h-full w-44 text-line-strong sm:block"
      fill="none"
    >
      <g stroke="currentColor" strokeWidth="1" opacity="0.7">
        <path d="M-4 55 C 40 55 58 30 92 22 S 162 18 224 8" />
        <path d="M-4 61 C 44 60 66 38 100 30 S 170 27 224 16" />
        <path d="M-4 49 C 36 49 52 22 84 14 S 158 9 224 2" />
      </g>
      <path d="M54 52 C 92 50 100 18 132 22 S 176 50 224 20" stroke="currentColor" strokeWidth="1.4" />
      <g stroke="currentColor" strokeWidth="1.4">
        <circle cx="88" cy="38" r="2.8" fill="var(--surface-inset)" />
        <circle cx="132" cy="22" r="2.8" fill="var(--surface-inset)" />
        <circle cx="188" cy="34" r="2.8" fill="var(--surface-inset)" />
      </g>
    </svg>
  );
}

function publishModeLabel(mode: string): string {
  switch (mode) {
    case "preview":
      return "Preview";
    case "advisory_check":
      return "Check";
    case "review_comment":
      return "Review comment";
    case "fix_pr":
      return "Fix PR";
    default:
      return mode;
  }
}

interface PublishIntentCardProps {
  pi: PublishIntent;
  index: number;
  reviewedHead: string;
  previousHead?: string;
  copiedKey: string | null;
  onCopyText: (key: string, text: string) => void | Promise<void>;
  canPreviewPublish: boolean;
}

function PublishIntentCard({
  pi,
  index,
  reviewedHead,
  previousHead,
  copiedKey,
  onCopyText,
  canPreviewPublish,
}: PublishIntentCardProps): React.ReactElement {
  const [view, setView] = React.useState<"read" | "source">("read");
  const freshness = describeHeadFreshness({ previewHead: pi.headSha, reviewedHead, previousHead });
  const notice = describeIntentState(pi.state);
  const bodyCheck = inspectPreviewBody(pi.summaryBody);
  const copied = copiedKey === `pi-${pi.id}`;
  const externalHref = pi.externalUrl ? safeLinkHref(pi.externalUrl) : null;
  const stale = freshness.status === "stale";

  return (
    <article
      data-testid={`publish-intent-${pi.id}`}
      data-publish-state={pi.state}
      data-freshness={freshness.status}
      className="min-w-0 rounded-[12px] border border-line bg-surface"
    >
      <header className="flex flex-wrap items-start justify-between gap-x-2 gap-y-2 border-b border-line px-3.5 py-2.5">
        <div className="flex min-w-0 items-start gap-2">
          <img src="/brand/diffotter-mark.svg" alt="" className="mt-0.5 size-6 shrink-0 dark:hidden" />
          <img src="/brand/diffotter-mark-dark.svg" alt="" className="mt-0.5 hidden size-6 shrink-0 dark:block" />
          <div className="min-w-0">
            <h3 className="m-0 text-[13.5px] font-semibold leading-snug text-ink">
              {publishIntentLabel(pi.state, index === 0)}{" "}
              <span className="font-normal text-ink-subtle">
                with {plural(pi.inlineCount, "line comment")}
              </span>
            </h3>
            <p className="m-0 mt-0.5 text-[11.5px] leading-snug text-ink-subtle">
              {publishModeLabel(pi.mode)} for commit{" "}
              <span className="font-mono text-ink-muted" title={pi.headSha}>
                {shortHead(pi.headSha)}
              </span>
              {pi.actor ? ` by ${pi.actor}` : ""}
              {pi.actor ? ` (${pi.verified ? "verified" : "unverified"})` : ""}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <div
            role="group"
            aria-label="Preview view"
            className="inline-flex rounded-[8px] border border-line bg-surface-inset p-0.5"
          >
            <button
              type="button"
              data-testid={`publish-intent-view-read-${pi.id}`}
              aria-pressed={view === "read"}
              onClick={() => setView("read")}
              className={cn(
                "min-h-8 cursor-pointer rounded-md px-2 text-[12px] font-medium transition-colors max-sm:min-h-10",
                view === "read" ? "bg-surface text-ink shadow-[inset_0_0_0_1px_var(--line)]" : "text-ink-subtle hover:text-ink",
              )}
            >
              Reading view
            </button>
            <button
              type="button"
              data-testid={`publish-intent-view-source-${pi.id}`}
              aria-pressed={view === "source"}
              onClick={() => setView("source")}
              className={cn(
                "min-h-8 cursor-pointer rounded-md px-2 text-[12px] font-medium transition-colors max-sm:min-h-10",
                view === "source" ? "bg-surface text-ink shadow-[inset_0_0_0_1px_var(--line)]" : "text-ink-subtle hover:text-ink",
              )}
            >
              Exact source
            </button>
          </div>
          <Button
            variant="ghost"
            size="sm"
            data-testid={`publish-intent-copy-${pi.id}`}
            aria-label="Copy exact markdown"
            onClick={() => void onCopyText(`pi-${pi.id}`, pi.summaryBody)}
          >
            {copied ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
            {copied ? "Copied" : "Copy"}
          </Button>
        </div>
      </header>

      <div className="flex min-w-0 flex-col gap-2.5 px-3.5 py-3">
        {stale || freshness.status === "unknown" ? (
          <Alert
            variant="amber"
            data-testid={`publish-intent-freshness-${pi.id}`}
            data-freshness={freshness.status}
            className="p-2.5"
          >
            <p className="text-[12.5px] font-medium text-ink">{freshness.label}</p>
            <p className="text-[12px] text-ink-muted">{freshness.detail}</p>
          </Alert>
        ) : (
          <p
            data-testid={`publish-intent-freshness-${pi.id}`}
            data-freshness={freshness.status}
            className={cn("m-0 text-[12px]", canPreviewPublish ? "text-ink-subtle" : "text-ink-muted")}
          >
            <span className={cn("font-medium", canPreviewPublish ? "text-ok" : "text-ink")}>{freshness.label}.</span>{" "}
            {freshness.detail}
          </p>
        )}

        {bodyCheck.warnings.map((warning) => (
          <Alert
            key={warning}
            variant={bodyCheck.canRender ? "amber" : "danger"}
            data-testid={`publish-intent-body-warning-${pi.id}`}
            className="p-2.5"
          >
            <p className="text-[12.5px]">{warning}</p>
          </Alert>
        ))}

        {notice.tone === "warn" || notice.tone === "danger" || notice.tone === "ok" ? (
          <Alert
            variant={notice.tone === "ok" ? "ok" : notice.tone === "danger" ? "danger" : "amber"}
            data-testid={`publish-intent-state-${pi.id}`}
            className="p-2.5"
          >
            <p className="text-[12.5px]">{notice.text}</p>
          </Alert>
        ) : (
          <p className="m-0 text-[12px] text-ink-subtle" data-testid={`publish-intent-state-${pi.id}`}>
            {notice.text}
          </p>
        )}

        {pi.lastError ? (
          <p className="m-0 text-xs font-medium text-ink-muted" role="status">
            {pi.lastError}
          </p>
        ) : null}

        <div hidden={view !== "read"} className="min-w-0">
          {bodyCheck.canRender ? (
            <PublishMarkdown source={pi.summaryBody} testId={`publish-intent-rendered-${pi.id}`} />
          ) : (
            <p className="m-0 text-[13px] text-ink-muted" data-testid={`publish-intent-rendered-${pi.id}`}>
              This preview has no body to render.
            </p>
          )}
        </div>

        <div hidden={view !== "source"} className="min-w-0">
          <p className="m-0 pb-2 text-xs text-ink-muted" data-testid={`publish-intent-exact-label-${pi.id}`}>
            Exact markdown as it would be posted, shown unmodified:
          </p>
          <pre
            data-testid={`publish-intent-body-${pi.id}`}
            className="m-0 whitespace-pre-wrap break-words rounded-[10px] border border-line bg-surface-inset p-3.5 font-mono text-xs leading-relaxed text-ink [overflow-wrap:anywhere]"
          >
            {pi.summaryBody}
          </pre>
        </div>

        {externalHref ? (
          <a
            href={externalHref}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-xs text-ink-muted underline underline-offset-4 hover:text-ink"
          >
            View on GitHub <ExternalLink className="size-3" />
          </a>
        ) : null}
      </div>
    </article>
  );
}

export function PublishPreviewSheet({
  previewOpen,
  onPreviewOpenChange,
  diffHead,
  publishGloballyEnabled,
  repoPublishEnabled,
  autoPublishMode,
  canWriteChecks,
  canWritePRs,
  canPreviewPublish,
  previewPolicyJSON,
  onPreviewPolicyJSONChange,
  canReview,
  canOperate,
  previewLoading,
  publishingMode,
  publishIntents,
  copiedKey,
  onCopyText,
  onGeneratePreview,
  onPublishLive,
  previousHead,
  latestHead,
  snapshotComplete,
  activeRunState,
  runIncompleteReasons,
  snapshotIncompleteReasons,
}: PublishPreviewSheetProps): React.ReactElement {
  const commit = describeCommitContext({ reviewedHead: diffHead, previousHead, latestHead });
  const gates = derivePublishGates({
    publishGloballyEnabled,
    repoPublishEnabled,
    autoPublishMode,
    canWriteChecks,
    canWritePRs,
    canPreviewPublish,
    canReview,
    canOperate,
    previewLoading,
    publishingMode,
    snapshotComplete,
    activeRunState,
    runIncompleteReasons,
    snapshotIncompleteReasons,
  });
  const latestIntent = publishIntents[0];
  const latestFreshness = latestIntent
    ? describeHeadFreshness({ previewHead: latestIntent.headSha, reviewedHead: diffHead, previousHead })
    : null;
  const reviewGate = gates.gates.find((gate) => gate.key === "record");
  const pendingPublication = Boolean(publishingMode);

  return (
    <Dialog open={previewOpen} onOpenChange={onPreviewOpenChange}>
      <SheetContent
        side="right"
        data-testid="publish-preview-sheet"
        className="gap-0 p-0 sm:w-[min(94vw,46rem)]"
      >
        <div className="flex min-w-0 flex-col gap-4 px-4 pb-6 pt-6 sm:px-6">
          <DialogHeader className="pb-0">
            <div className="flex items-center gap-2.5">
              <img src="/brand/diffotter-mark.svg" alt="" className="size-8 shrink-0 dark:hidden" />
              <img src="/brand/diffotter-mark-dark.svg" alt="" className="hidden size-8 shrink-0 dark:block" />
              <DialogTitle>Preview the GitHub comment</DialogTitle>
            </div>
            <DialogDescription className="text-sm">
              See exactly what DiffOtter would say on commit{" "}
              <span className="font-mono text-xs" title={diffHead}>
                {shortSha(diffHead).slice(0, 8)}
              </span>
              . Read the GitHub-style view or switch to the exact Markdown source; copying always
              uses the untouched source.
              {publishGloballyEnabled
                ? " Live publishing is enabled globally; repository opt-in and write scopes are still enforced."
                : " Shadow mode is on, so nothing is posted and publishing stays disabled."}
            </DialogDescription>
          </DialogHeader>

          <section
            aria-label="Review commit"
            data-testid="publish-preview-commit"
            data-historical={commit.isHistorical ? "true" : "false"}
            className="relative overflow-hidden rounded-[10px] border border-line bg-surface-inset p-3"
          >
            <RiverBranchMotif />
            <div className="relative z-10 flex min-w-0 flex-col gap-1.5">
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <h3 className="m-0 text-[12.5px] font-semibold text-ink">Review commit</h3>
                <span
                  data-testid="publish-preview-latest-state"
                  className={cn(
                    "text-[12px] font-medium",
                    commit.isHistorical ? "text-ink" : "text-ink-muted",
                  )}
                >
                  {commit.latestHead && !commit.isHistorical
                    ? "Latest stored head"
                    : commit.isHistorical
                      ? "Older commit"
                      : "No newer head recorded"}
                </span>
              </div>
              <dl className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-[12.5px]">
                <dt className="text-ink-subtle">Previous head</dt>
                <dd className="m-0 min-w-0 font-mono text-ink-muted [overflow-wrap:anywhere]" title={previousHead} data-testid="publish-preview-previous-head">
                  {previousHead ? shortHead(previousHead) : "None recorded"}
                </dd>
                <dt className="text-ink-subtle">Current head</dt>
                <dd className="m-0 min-w-0 font-mono text-ink [overflow-wrap:anywhere]" title={diffHead} data-testid="publish-preview-current-head">
                  {shortHead(diffHead)}
                </dd>
              </dl>
              {commit.isHistorical ? (
                <Alert variant="amber" data-testid="publish-preview-older-commit" className="mt-1 p-2.5">
                  <p className="text-[12.5px]">{commit.latestSummary} Previews and publishing here stay tied to the reviewed commit.</p>
                </Alert>
              ) : (
                <p className="m-0 text-[12px] text-ink-subtle" data-testid="publish-preview-commit-note">
                  {commit.hasPrevious
                    ? `${commit.previousSummary} The previous and current heads differ; verify the preview matches the commit you want reviewed.`
                    : commit.previousHead
                      ? commit.previousSummary
                      : "No earlier commit is recorded for this pull request."}
                </p>
              )}
            </div>
          </section>

          {latestIntent && latestFreshness ? (
            latestFreshness.status === "current" ? (
              <p
                data-testid="publish-preview-freshness"
                data-freshness={latestFreshness.status}
                className="m-0 text-[12.5px] text-ink-muted"
              >
                <span className={cn("font-medium", canPreviewPublish ? "text-ok" : "text-ink")}>
                  {latestFreshness.label}.
                </span>{" "}
                {latestFreshness.detail}
              </p>
            ) : (
              <Alert
                variant="amber"
                data-testid="publish-preview-freshness"
                data-freshness={latestFreshness.status}
                className="p-3"
              >
                <p className="text-[13px] font-medium">{latestFreshness.label}</p>
                <p className="text-[12.5px] text-ink-muted">{latestFreshness.detail}</p>
              </Alert>
            )
          ) : (
            <p className="m-0 text-[12.5px] text-ink-muted" data-testid="publish-preview-no-preview">
              {canPreviewPublish
                ? "No preview has been written for this run yet. Write a preview to compare the rendered GitHub view with the exact Markdown source."
                : "No preview can be written for this snapshot until the capture is complete and a review run has completed."}
            </p>
          )}

          <section
            aria-label="Publishing gates"
            data-testid="publish-gates"
            className="rounded-[10px] border border-line bg-surface-inset p-3"
          >
            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
              <h3 className="m-0 text-[13px] font-semibold text-ink">Publishing gates</h3>
              <span
                data-testid="publish-gates-status"
                data-tone={gates.statusTone}
                className={cn(
                  "text-[12px] font-medium",
                  gates.statusTone === "neutral" ? "text-ink-muted" : "text-ink",
                )}
              >
                {gates.statusLabel}
              </span>
            </div>
            <dl className="m-0 mt-2 grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] gap-x-4 gap-y-1 text-xs">
              {gates.gates.map((gate) => (
                <React.Fragment key={gate.key}>
                  <dt className="m-0 text-ink-subtle">{gate.label}</dt>
                  <dd
                    className={cn("m-0 flex min-w-0 items-center gap-1.5 font-medium", gateTextTone(gate.tone))}
                    data-testid={`publish-gate-${gate.key}`}
                    title={gate.detail}
                  >
                    <span className={cn("size-1.5 shrink-0 rounded-full", gateDotTone(gate.tone))} aria-hidden="true" />
                    <span className="[overflow-wrap:anywhere]">{gate.value}</span>
                  </dd>
                </React.Fragment>
              ))}
            </dl>
            {gates.blockers.length > 0 ? (
              <ul
                className="m-0 mt-2 flex list-disc flex-col gap-0.5 pl-4 text-[12px] text-ink-muted"
                data-testid="publish-gate-blockers"
              >
                {gates.blockers.map((blocker) => (
                  <li key={blocker} className="[overflow-wrap:anywhere]">{blocker}</li>
                ))}
              </ul>
            ) : (
              <p className="m-0 mt-2 text-[12px] text-ink-muted" data-testid="publish-gate-no-blockers">
                No gate blocks the available publishing action. Live publish still uses the existing
                explicit button action and confirms the exact reviewed head.
              </p>
            )}
          </section>

          {canPreviewPublish ? null : (
            <Alert variant="amber" data-testid="preview-incomplete-alert">
              <p className="text-[13px]">A preview needs a complete capture and a completed run. This snapshot does not have both.</p>
              {reviewGate?.detail ? <p className="text-[12px] text-ink-muted">{reviewGate.detail}</p> : null}
            </Alert>
          )}

          <div className="flex flex-col gap-2">
            <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
              <Button
                data-testid="generate-preview-btn"
                disabled={!gates.canWritePreview}
                onClick={() => void onGeneratePreview()}
                className="w-full sm:w-auto"
              >
                {previewLoading ? "Writing" : publishIntents.length > 0 ? "Write a new preview" : "Write a preview"}
              </Button>
              <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
                <Button
                  variant="outline"
                  data-testid="publish-check-btn"
                  disabled={!gates.canPublishCheck}
                  title={
                    gates.canPublishCheck
                      ? `Publish the check for head ${shortHead(diffHead)} through the existing confirmed flow`
                      : "Blocked by the publishing gates above"
                  }
                  onClick={() => void onPublishLive("advisory_check")}
                >
                  {publishingMode === "advisory_check" ? "Publishing" : "Publish check"}
                </Button>
                <Button
                  variant="outline"
                  data-testid="publish-review-btn"
                  disabled={!gates.canPublishReview}
                  title={
                    gates.canPublishReview
                      ? `Publish the review for head ${shortHead(diffHead)} through the existing confirmed flow`
                      : "Blocked by the publishing gates above"
                  }
                  onClick={() => void onPublishLive("review_comment")}
                >
                  {publishingMode === "review_comment" ? "Publishing" : "Publish review"}
                </Button>
              </div>
            </div>
            <p className="m-0 text-[12px] text-ink-muted" data-testid="publish-action-note">
              Writing a preview never posts. The live publish buttons keep the existing authenticated
              flow and confirm commit <span className="font-mono">{shortHead(diffHead)}</span> when clicked.
              {pendingPublication ? " A publication request is currently in progress." : ""}
            </p>
          </div>

          <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
            Output policy JSON (optional)
            <Textarea
              data-testid="preview-policy-json"
              aria-label="Output policy JSON"
              value={previewPolicyJSON}
              onChange={(e) => onPreviewPolicyJSONChange(e.target.value)}
              placeholder='{"schemaVersion":1,"output":{"sections":{"summary":true}}}'
              className="min-h-20 font-mono text-[12px] font-normal leading-relaxed"
              spellCheck={false}
            />
          </label>

          {publishIntents.length === 0 ? (
            canPreviewPublish ? (
              <p className="text-sm text-ink-muted" data-testid="publish-intent-empty">
                No previews for this run yet. Write a preview to see the rendered reading view and
                exact Markdown source.
              </p>
            ) : null
          ) : (
            <div className="flex flex-col gap-3">
              {publishIntents.map((pi, i) => (
                <PublishIntentCard
                  key={pi.id}
                  pi={pi}
                  index={i}
                  reviewedHead={diffHead}
                  previousHead={previousHead}
                  copiedKey={copiedKey}
                  onCopyText={onCopyText}
                  canPreviewPublish={canPreviewPublish}
                />
              ))}
            </div>
          )}
        </div>
      </SheetContent>
    </Dialog>
  );
}
