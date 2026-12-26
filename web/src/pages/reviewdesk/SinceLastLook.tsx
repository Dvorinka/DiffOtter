import React, { useMemo, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import type { SinceFinding, SnapshotSinceResponse } from "@/api/client";
import { Churn, SeverityBadge } from "@/components/StatusBadges";
import { asSentence, shortSha } from "@/lib/utils";
import { plural } from "@/lib/verdict";

export interface SinceLastLookProps {
  since: SnapshotSinceResponse | null;
  onSelectFile: (path: string) => void;
}

const CHANGE_LABEL: Record<string, string> = {
  added: "New file",
  removed: "Removed",
  changed: "Changed",
  unchanged: "Unchanged",
};

function FindingRows({ items, empty }: { items: SinceFinding[]; empty: string }): React.ReactElement {
  if (items.length === 0) return <p className="text-[13px] text-ink-subtle">{empty}</p>;
  return (
    <ul className="flex flex-col divide-y divide-line">
      {items.map((f, i) => {
        const ev = f.evidence[0];
        return (
          <li key={`${f.category}-${i}`} className="flex min-w-0 flex-col gap-0.5 py-1.5">
            <span className="flex items-center gap-2">
              <SeverityBadge severity={f.severity} />
              <span className="truncate text-xs text-ink-subtle">{f.category || "finding"}</span>
              {ev ? (
                <span className="ml-auto truncate font-mono text-[11px] text-ink-subtle" title={ev.path}>
                  {ev.path.split("/").pop()}:{ev.startLine}
                </span>
              ) : null}
            </span>
            <span className="text-[13px] leading-snug text-ink">{f.message}</span>
          </li>
        );
      })}
    </ul>
  );
}

export function SinceLastLook({ since, onSelectFile }: SinceLastLookProps): React.ReactElement | null {
  const [open, setOpen] = useState(false);
  const changedFiles = useMemo(
    () => (since?.files ?? []).filter((f) => f.change !== "unchanged"),
    [since],
  );
  if (!since) return null;
  if (!since.available) {
    return (
      <section className="panel mb-3 px-4 py-2.5" data-testid="since-last-look" data-available="false">
        <p className="text-[13px] text-ink-muted">
          <span className="font-medium text-ink">Since last look:</span> {asSentence(since.reason)}
        </p>
      </section>
    );
  }
  const c = since.counts;
  const fileSummary = [
    c.filesAdded ? `${c.filesAdded} added` : "",
    c.filesChanged ? `${c.filesChanged} changed` : "",
    c.filesRemoved ? `${c.filesRemoved} removed` : "",
  ].filter(Boolean);
  const summary =
    fileSummary.length > 0
      ? `${fileSummary.join(", ")}${c.filesSame ? `, ${c.filesSame} unchanged` : ""}`
      : `No file changes vs ${shortSha(since.previousHead).slice(0, 8)}`;
  const findingsSummary = since.findings.available
    ? `${since.findings.addedCount} new, ${since.findings.removedCount} gone`
    : "findings unavailable";
  return (
    <section
      className="panel mb-3 px-4 py-2.5"
      data-testid="since-last-look"
      data-available="true"
      aria-label="What changed since last look"
    >
      <button
        type="button"
        data-testid="since-last-look-toggle"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full cursor-pointer flex-wrap items-center justify-between gap-x-4 gap-y-1 text-left"
      >
        <span className="flex min-w-0 items-center gap-1.5 text-[13px] text-ink-muted">
          {open ? <ChevronDown className="size-4 shrink-0" /> : <ChevronRight className="size-4 shrink-0" />}
          <span className="font-medium text-ink">Since last look</span>
          <span className="font-mono text-xs text-ink-subtle">{shortSha(since.previousHead).slice(0, 8)}</span>
          <span className="truncate">to {shortSha(since.currentHead).slice(0, 8)}: {summary}, {findingsSummary}</span>
        </span>
        <span className="flex items-center gap-3 text-[13px]">
          <Churn added={c.linesAdded} deleted={c.linesDeleted} />
        </span>
      </button>
      {open ? (
        <div className="mt-3 flex flex-col gap-4 border-t border-line pt-3" data-testid="since-last-look-body">
          <div className="grid gap-4 lg:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-2">
              <h3 className="text-[13px] font-semibold text-ink">Files in this push</h3>
              {changedFiles.length === 0 ? (
                <p className="text-[13px] text-ink-subtle">No file changed since {shortSha(since.previousHead).slice(0, 8)}.</p>
              ) : (
                <ul className="flex max-h-64 flex-col overflow-y-auto rounded-md border border-line bg-surface-inset p-1" data-testid="since-file-list">
                  {changedFiles.map((f) => (
                    <li key={f.path}>
                      <button
                        type="button"
                        data-testid={`since-file-${f.path}`}
                        onClick={() => onSelectFile(f.path)}
                        className="flex w-full cursor-pointer items-center justify-between gap-3 rounded px-2 py-1.5 text-left hover:bg-surface-hover"
                      >
                        <span className="min-w-0">
                          <span className="block truncate font-mono text-[12px] text-ink">{f.path}</span>
                          <span className="text-[11px] text-ink-subtle">
                            {CHANGE_LABEL[f.change] ?? f.change}
                            {f.change === "unchanged" ? "" : ` (${f.addedDelta >= 0 ? "+" : ""}${f.addedDelta} / ${f.deletedDelta >= 0 ? "+" : ""}${f.deletedDelta} lines)`}
                          </span>
                        </span>
                        <Churn added={f.added} deleted={f.deleted} className="shrink-0 text-xs" />
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              {since.filesTruncated ? (
                <p className="text-xs text-ink-subtle">
                  Showing the first {since.files.length} of {plural(since.filesTotal, "file")}; the rest are unchanged or beyond the list cap.
                </p>
              ) : null}
            </div>
            <div className="flex min-w-0 flex-col gap-2">
              <h3 className="text-[13px] font-semibold text-ink">Findings vs last push</h3>
              {!since.findings.available ? (
                <p className="text-[13px] text-ink-subtle">{asSentence(since.findings.reason)}</p>
              ) : (
                <>
                  <div className="max-h-36 overflow-y-auto" data-testid="since-findings-added">
                    <FindingRows items={since.findings.added} empty="No new findings." />
                  </div>
                  {since.findings.removedCount > 0 ? (
                    <div className="max-h-36 overflow-y-auto border-t border-line pt-2" data-testid="since-findings-removed">
                      <p className="pb-1 text-xs font-medium text-ink-subtle">No longer reported</p>
                      <FindingRows items={since.findings.removed} empty="" />
                    </div>
                  ) : null}
                  {since.findings.truncated ? (
                    <p className="text-xs text-ink-subtle">Finding lists are capped at {since.findings.added.length + since.findings.removed.length} entries.</p>
                  ) : null}
                </>
              )}
            </div>
          </div>
        </div>
      ) : null}
    </section>
  );
}
