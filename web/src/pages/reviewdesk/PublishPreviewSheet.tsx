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
import { shortSha } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import { publishIntentLabel } from "./helpers";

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
}: PublishPreviewSheetProps): React.ReactElement {
  return (
    <Dialog open={previewOpen} onOpenChange={onPreviewOpenChange}>
      <SheetContent side="right" data-testid="publish-preview-sheet" className="gap-5">
        <DialogHeader className="pb-0">
          <DialogTitle>Preview the GitHub comment</DialogTitle>
          <DialogDescription className="text-sm">
            See exactly what DiffOtter would say on commit <span className="font-mono text-xs">{shortSha(diffHead).slice(0, 8)}</span>.
            {publishGloballyEnabled
              ? " Live publishing is enabled globally; repository opt-in and write scopes are still enforced."
              : " Shadow mode is on, so nothing is posted and publishing stays disabled."}
          </DialogDescription>
        </DialogHeader>

        <dl className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-[10px] border border-line bg-surface-inset p-3 text-xs">
          <dt className="text-ink-subtle">Global guard</dt>
          <dd className={publishGloballyEnabled ? "font-medium text-ok" : "text-ink-muted"}>
            {publishGloballyEnabled ? "Opted in" : "Shadow (blocked)"}
          </dd>
          <dt className="text-ink-subtle">Repository opt-in</dt>
          <dd className={repoPublishEnabled ? "font-medium text-ok" : "text-ink-muted"}>
            {repoPublishEnabled ? "Enabled" : "Disabled"}
          </dd>
          {autoPublishMode ? (
            <>
              <dt className="text-ink-subtle">Auto-publish</dt>
              <dd className="font-mono text-ink-muted">{autoPublishMode}</dd>
            </>
          ) : null}
          <dt className="text-ink-subtle">Checks / PR scope</dt>
          <dd className="text-ink-muted">
            {canWriteChecks ? "checks:write" : "checks:read"} / {canWritePRs ? "pr:write" : "pr:read"}
          </dd>
          <dt className="text-ink-subtle">Snapshot ready</dt>
          <dd className={canPreviewPublish ? "font-medium text-ok" : "text-danger"}>
            {canPreviewPublish ? "Complete & matched" : "Incomplete"}
          </dd>
        </dl>

        {canPreviewPublish ? null : (
          <Alert variant="amber">
            <p className="text-[13px]">A preview needs a complete capture and a completed run. This snapshot does not have both.</p>
          </Alert>
        )}
        <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
          Output policy JSON (optional)
          <Textarea
            data-testid="preview-policy-json"
            aria-label="Output policy JSON"
            value={previewPolicyJSON}
            onChange={(e) => onPreviewPolicyJSONChange(e.target.value)}
            placeholder='{"schemaVersion":1,"output":{"sections":{"summary":true}}}'
            className="min-h-24 font-mono text-[12px] font-normal leading-relaxed"
            spellCheck={false}
          />
        </label>
        <div className="flex flex-wrap gap-2">
          <Button
            data-testid="generate-preview-btn"
            disabled={!canReview || !canPreviewPublish || previewLoading}
            onClick={() => void onGeneratePreview()}
          >
            {previewLoading ? "Writing" : publishIntents.length > 0 ? "Write a new preview" : "Write a preview"}
          </Button>
          <Button
            variant="outline"
            data-testid="publish-check-btn"
            disabled={!canOperate || !publishGloballyEnabled || !repoPublishEnabled || !canPreviewPublish || !canWriteChecks || Boolean(publishingMode)}
            onClick={() => void onPublishLive("advisory_check")}
          >
            {publishingMode === "advisory_check" ? "Publishing" : "Publish check"}
          </Button>
          <Button
            variant="outline"
            data-testid="publish-review-btn"
            disabled={!canOperate || !publishGloballyEnabled || !repoPublishEnabled || !canPreviewPublish || !canWritePRs || Boolean(publishingMode)}
            onClick={() => void onPublishLive("review_comment")}
          >
            {publishingMode === "review_comment" ? "Publishing" : "Publish review"}
          </Button>
        </div>

        {publishIntents.length === 0 ? (
          canPreviewPublish ? <p className="text-sm text-ink-muted">No previews for this run yet.</p> : null
        ) : (
          publishIntents.map((pi, i) => (
            <article key={pi.id} data-testid={`publish-intent-${pi.id}`} data-publish-state={pi.state} className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold text-ink">
                  {publishIntentLabel(pi.state, i === 0)}{" "}
                  <span className="font-normal text-ink-subtle">
                    with {plural(pi.inlineCount, "line comment")}
                  </span>
                </h3>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => void onCopyText(`pi-${pi.id}`, pi.summaryBody)}
                >
                  {copiedKey === `pi-${pi.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                  {copiedKey === `pi-${pi.id}` ? "Copied" : "Copy"}
                </Button>
              </div>
              {pi.lastError ? (
                <p className="m-0 text-xs font-medium text-ink-muted" role="status">
                  {pi.lastError}
                </p>
              ) : null}
              <p className="m-0 text-xs text-ink-muted" data-testid={`publish-intent-exact-label-${pi.id}`}>
                Exact markdown as it would be posted, shown unmodified:
              </p>
              <pre
                data-testid={`publish-intent-body-${pi.id}`}
                className="m-0 whitespace-pre-wrap break-words rounded-[10px] border border-line bg-surface-inset p-3.5 font-mono text-xs leading-relaxed text-ink"
              >
                {pi.summaryBody}
              </pre>
              {pi.externalUrl ? (
                <a
                  href={pi.externalUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 text-xs text-ink-muted underline underline-offset-4 hover:text-ink"
                >
                  View on GitHub <ExternalLink className="size-3" />
                </a>
              ) : null}
            </article>
          ))
        )}
      </SheetContent>
    </Dialog>
  );
}
