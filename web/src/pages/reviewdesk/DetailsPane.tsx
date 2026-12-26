import React from "react";
import { Check, Copy, Link2 } from "lucide-react";
import type { DiffFile, Run, SnapshotDiff } from "@/api/client";
import { Button } from "@/components/ui/button";
import { shortSha } from "@/lib/utils";
import { plural } from "@/lib/verdict";

export interface DetailsPaneProps {
  repoFullName: string;
  diff: SnapshotDiff;
  activeRun: Run | null;
  copiedKey: string | null;
  onCopyText: (key: string, text: string) => void | Promise<void>;
  onDownloadExport: (fmt: "sarif" | "markdown" | "json" | "prompt") => void | Promise<void>;
  snapshotId: string;
  selectedFindingId: string | null;
  currentFileObj: DiffFile | null;
}

export function DetailsPane({
  repoFullName,
  diff,
  activeRun,
  copiedKey,
  onCopyText,
  onDownloadExport,
  snapshotId,
  selectedFindingId,
  currentFileObj,
}: DetailsPaneProps): React.ReactElement {
  return (
    <>
      <dl className="flex flex-wrap gap-x-8 gap-y-3 text-[13px]">
        <div>
          <dt className="text-ink-subtle">Repository</dt>
          <dd className="text-ink">{repoFullName}</dd>
        </div>
        <div>
          <dt className="text-ink-subtle">Commits</dt>
          <dd>
            <button
              type="button"
              onClick={() => void onCopyText("sha", `${diff.base}..${diff.head}`)}
              className="inline-flex cursor-pointer items-center gap-1.5 font-mono text-[12.5px] text-ink"
              title="Copy commit range"
            >
              {shortSha(diff.base)}..{shortSha(diff.head)}
              {copiedKey === "sha" ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5 text-ink-subtle" />}
            </button>
          </dd>
        </div>
        <div>
          <dt className="text-ink-subtle">Policy</dt>
          <dd className="break-all text-ink">
            {activeRun?.policySource || "built-in"}{" "}
            <span className="font-mono text-[12.5px] text-ink-subtle">{activeRun?.policyRevision ?? "unknown"}</span>
          </dd>
        </div>
        {activeRun?.coverage ? (
          <div>
            <dt className="text-ink-subtle">Checked</dt>
            <dd className="tabular-nums text-ink">
              {activeRun.coverage.filesAnalyzed} of {plural(activeRun.coverage.filesSeen, "file")}
            </dd>
          </div>
        ) : null}
        <div>
          <dt className="text-ink-subtle">Cost</dt>
          <dd className="text-ink">{activeRun?.usage?.costKnown ? "Known" : "Not known"}</dd>
        </div>
        {activeRun?.support ? (
          <div>
            <dt className="text-ink-subtle">Support</dt>
            <dd className="text-ink" data-testid="details-support">
              {activeRun.support.status}, {activeRun.support.checkedCount} checked (
              {activeRun.support.verifiedCount} verified, {activeRun.support.abstainedCount} abstained) - cost{" "}
              {activeRun.support.costKnown
                ? `$${(activeRun.support.costUsd ?? 0).toFixed(6)}`
                : "Not known"}
            </dd>
          </div>
        ) : null}
      </dl>
      <div className="flex flex-wrap items-center gap-1.5">
        {activeRun ? (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="export-controls">
            <span className="text-[13px] text-ink-subtle">Download</span>
            {(["sarif", "markdown", "json", "prompt"] as const).map((fmt) => (
              <Button
                key={fmt}
                variant="outline"
                size="sm"
                data-testid={`export-${fmt}-btn`}
                onClick={() => void onDownloadExport(fmt)}
              >
                {fmt === "markdown" ? "Markdown" : fmt === "prompt" ? "Agent prompt" : fmt.toUpperCase()}
              </Button>
            ))}
          </div>
        ) : null}
        <Button
          variant="outline"
          size="sm"
          data-testid="copy-cli-btn"
          onClick={() =>
            void onCopyText("cli", `diffotter status ${activeRun?.id ?? "<run-id>"} --api-url ${window.location.origin}`)
          }
        >
          {copiedKey === "cli" ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
          {copiedKey === "cli" ? "Copied" : "Copy command"}
        </Button>
        <Button
          variant="outline"
          size="sm"
          data-testid="copy-link-btn"
          title="A link that opens this patch on the file you are reading"
          onClick={() => {
            const at = selectedFindingId ? { finding: selectedFindingId } : currentFileObj ? { file: currentFileObj.path } : {};
            const query = new URLSearchParams(at as Record<string, string>).toString();
            const url = `${window.location.origin}${window.location.pathname}#/desk/${encodeURIComponent(snapshotId)}`;
            void onCopyText("link", query ? `${url}?${query}` : url);
          }}
        >
          {copiedKey === "link" ? <Check className="size-3.5 text-ok" /> : <Link2 className="size-3.5" />}
          {copiedKey === "link" ? "Copied" : "Copy link"}
        </Button>
      </div>
    </>
  );
}
