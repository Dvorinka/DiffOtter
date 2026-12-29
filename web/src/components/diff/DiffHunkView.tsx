import React from "react";
import { Check, ChevronDown, ChevronRight, Copy, MessageSquarePlus } from "lucide-react";
import type { DiffFile, DiffHunk } from "@/api/client";
import type { IntralineSpan } from "@/lib/intraline";
import type { SyntaxLang } from "@/lib/syntax";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import { HighlightedCode } from "./HighlightedCode";
import {
  isLineHighlighted,
  type DiffMode,
  type DiffSide,
  type ReviewAnchor,
  type SplitRow,
} from "./model";

export interface DiffHunkViewProps {
  file: DiffFile;
  hunk: DiffHunk;
  hunkIdx: number;
  mode: DiffMode;
  lang: SyntaxLang;
  collapsed: boolean;
  hunkAdds: number;
  hunkDels: number;
  highlightedAnchor: ReviewAnchor | null;
  lowerQuery: string;
  splitRows: SplitRow[];
  unifiedSpans: Map<number, IntralineSpan> | null;
  deferHunkPaint: boolean;
  codeWrapClass: string;
  readOnly: boolean;
  canTapNote: boolean;
  copiedKey: string | null;
  onCopySnippet: (key: string, text: string) => void;
  onSetComposingAt: (at: { side: DiffSide; line: number }) => void;
  onToggleHunk: (idx: number) => void;
  renderAttachments: (side: DiffSide, lineNo: number) => React.ReactNode;
  /** Maximum rendered lines/rows for a large-file preview; unset renders all. */
  lineLimit?: number;
  onShowAllLines?: () => void;
}

interface UnifiedRowsProps {
  filePath: string;
  hunk: DiffHunk;
  hunkIdx: number;
  lang: SyntaxLang;
  highlightedAnchor: ReviewAnchor | null;
  lowerQuery: string;
  unifiedSpans: Map<number, IntralineSpan> | null;
  codeWrapClass: string;
  readOnly: boolean;
  canTapNote: boolean;
  copiedKey: string | null;
  onCopySnippet: (key: string, text: string) => void;
  onSetComposingAt: (at: { side: DiffSide; line: number }) => void;
  renderAttachments: (side: DiffSide, lineNo: number) => React.ReactNode;
  lineLimit?: number;
}

function UnifiedRows({
  filePath,
  hunk,
  hunkIdx,
  lang,
  highlightedAnchor,
  lowerQuery,
  unifiedSpans,
  codeWrapClass,
  readOnly,
  canTapNote,
  copiedKey,
  onCopySnippet,
  onSetComposingAt,
  renderAttachments,
  lineLimit,
}: UnifiedRowsProps): React.ReactElement {
  const Gutter = canTapNote ? "button" : "span";

  return (
    <>
      {(lineLimit === undefined ? hunk.lines : hunk.lines.slice(0, Math.max(0, lineLimit))).map((line, li) => {
        const hl = isLineHighlighted(filePath, line, highlightedAnchor);
        const matchesFind = Boolean(lowerQuery && line.text.toLowerCase().includes(lowerQuery));
        const rowSide: DiffSide = line.kind === "delete" ? "old" : "new";
        const rowLineNo = rowSide === "old" ? (line.oldLine ?? 0) : (line.newLine ?? 0);
        const marker = line.kind === "add" ? "+" : line.kind === "delete" ? "-" : " ";
        const lineKind = line.kind === "add" ? "add" : line.kind === "delete" ? "delete" : "context";
        return (
          <React.Fragment key={`${hunkIdx}-${li}`}>
            <div
              id={rowLineNo > 0 ? `diff-${rowSide}-${rowLineNo}` : undefined}
              data-highlighted={hl ? "true" : undefined}
              data-search-match={matchesFind ? "true" : undefined}
              data-side={rowSide}
              data-line={rowLineNo}
              className={cn(
                "group flex items-stretch w-full min-w-0 scroll-mt-32",
                line.kind === "add" && "bg-add-bg",
                line.kind === "delete" && "bg-del-bg",
                line.kind === "context" && "bg-code-bg",
                matchesFind && "shadow-[inset_3px_0_0_var(--amber-brand)]",
                hl && "diff-line-highlight",
              )}
            >
              <span
                className={cn(
                  "hidden w-12 shrink-0 select-none px-2 text-right text-[12px] text-ink-subtle tabular-nums bg-code-gutter sm:block",
                  line.kind === "delete" && "bg-del-gutter text-del-ink",
                  line.kind === "add" && "bg-add-gutter",
                )}
              >
                {line.oldLine || ""}
              </span>
              <Gutter
                {...(canTapNote && rowLineNo > 0
                  ? {
                      type: "button" as const,
                      "aria-label": `Add note on ${rowSide} line ${rowLineNo}`,
                      onClick: () => onSetComposingAt({ side: rowSide, line: rowLineNo }),
                    }
                  : {})}
                className={cn(
                  "min-h-6 w-11 shrink-0 select-none px-2 text-right align-top text-[12px] text-ink-subtle tabular-nums bg-code-gutter max-sm:flex max-sm:justify-end sm:w-12",
                  line.kind === "add" && "bg-add-gutter text-add-ink",
                  line.kind === "delete" && "bg-del-gutter text-del-ink",
                )}
              >
                {line.newLine || <span className="sm:hidden">{line.oldLine}</span>}
              </Gutter>
              {!readOnly ? (
                <span className="hidden w-12 shrink-0 items-center justify-center gap-0.5 sm:flex">
                  {rowLineNo > 0 ? (
                    <>
                      <button
                        type="button"
                        aria-label={`Copy reference ${filePath}:${rowLineNo}`}
                        onClick={() => onCopySnippet(`ref-${rowSide}-${rowLineNo}`, `${filePath}:L${rowLineNo}`)}
                        className="hidden size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100 sm:inline-flex"
                      >
                        {copiedKey === `ref-${rowSide}-${rowLineNo}` ? (
                          <Check className="size-3.5 text-ok" />
                        ) : (
                          <Copy className="size-3.5" />
                        )}
                      </button>
                      <button
                        type="button"
                        aria-label={`Add note on ${rowSide} line ${rowLineNo}`}
                        data-testid={`add-note-${rowSide}-${rowLineNo}`}
                        onClick={() => onSetComposingAt({ side: rowSide, line: rowLineNo })}
                        className="inline-flex size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100"
                      >
                        <MessageSquarePlus className="size-3.5" />
                      </button>
                    </>
                  ) : null}
                </span>
              ) : (
                <span className="w-2 shrink-0" />
              )}
              <span
                className={cn(
                  "w-5 shrink-0 select-none text-center text-[12.5px]",
                  line.kind === "add" && "text-add-ink font-semibold",
                  line.kind === "delete" && "text-del-ink font-semibold",
                  line.kind === "context" && "text-ink-subtle",
                )}
              >
                {marker}
              </span>
              <pre className={cn("m-0 flex-1 min-w-0 pr-4 text-ink font-mono", codeWrapClass)}>
                <HighlightedCode
                  text={line.text}
                  lang={lang}
                  span={unifiedSpans?.get(li) ?? null}
                  kind={lineKind}
                />
              </pre>
            </div>
            {rowLineNo > 0 ? renderAttachments(rowSide, rowLineNo) : null}
          </React.Fragment>
        );
      })}
    </>
  );
}

interface SplitRowsProps {
  filePath: string;
  hunkIdx: number;
  lang: SyntaxLang;
  splitRows: SplitRow[];
  highlightedAnchor: ReviewAnchor | null;
  lowerQuery: string;
  codeWrapClass: string;
  readOnly: boolean;
  onSetComposingAt: (at: { side: DiffSide; line: number }) => void;
  renderAttachments: (side: DiffSide, lineNo: number) => React.ReactNode;
  lineLimit?: number;
}

function SplitRows({
  filePath,
  hunkIdx,
  lang,
  splitRows,
  highlightedAnchor,
  lowerQuery,
  codeWrapClass,
  readOnly,
  onSetComposingAt,
  renderAttachments,
  lineLimit,
}: SplitRowsProps): React.ReactElement {
  return (
    <>
      {(lineLimit === undefined ? splitRows : splitRows.slice(0, Math.max(0, lineLimit))).map((pair, pi) => {
        const leftHl = pair.left ? isLineHighlighted(filePath, pair.left, highlightedAnchor) : false;
        const rightHl = pair.right ? isLineHighlighted(filePath, pair.right, highlightedAnchor) : false;
        const leftMatch = Boolean(lowerQuery && pair.left && pair.left.text.toLowerCase().includes(lowerQuery));
        const rightMatch = Boolean(lowerQuery && pair.right && pair.right.text.toLowerCase().includes(lowerQuery));
        return (
          <React.Fragment key={`${hunkIdx}-s-${pi}`}>
            <div className="grid grid-cols-2 divide-x divide-line w-full min-w-0">
              <div
                id={pair.left?.kind === "delete" ? `diff-old-${pair.left.oldLine}` : undefined}
                data-highlighted={leftHl ? "true" : undefined}
                data-search-match={leftMatch ? "true" : undefined}
                className={cn(
                  "group flex items-stretch min-w-0 overflow-hidden",
                  pair.left?.kind === "delete"
                    ? "bg-del-bg"
                    : pair.left
                      ? "bg-code-bg"
                      : "hatched opacity-40",
                  leftMatch && "shadow-[inset_3px_0_0_var(--amber-brand)]",
                  leftHl && "diff-line-highlight",
                )}
              >
                <span className="w-11 shrink-0 select-none px-2 text-right text-[12px] text-ink-subtle tabular-nums bg-code-gutter">
                  {pair.left?.oldLine || ""}
                </span>
                {!readOnly ? (
                  <span className="flex w-6 shrink-0 items-center justify-center">
                    {pair.left?.kind === "delete" && pair.left.oldLine ? (
                      <button
                        type="button"
                        aria-label={`Add note on old line ${pair.left.oldLine}`}
                        onClick={() => onSetComposingAt({ side: "old", line: pair.left?.oldLine ?? 1 })}
                        className="inline-flex size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100"
                      >
                        <MessageSquarePlus className="size-3.5" />
                      </button>
                    ) : null}
                  </span>
                ) : null}
                <pre className={cn("m-0 flex-1 min-w-0 px-2.5 text-ink font-mono", codeWrapClass)}>
                  {pair.left ? (
                    <>
                      {pair.left.kind === "delete" ? "- " : "  "}
                      <HighlightedCode
                        text={pair.left.text}
                        lang={lang}
                        span={pair.leftSpan}
                        kind={pair.left.kind === "delete" ? "delete" : "context"}
                      />
                    </>
                  ) : ""}
                </pre>
              </div>
              <div
                id={pair.right?.newLine ? `diff-new-${pair.right.newLine}` : undefined}
                data-highlighted={rightHl ? "true" : undefined}
                data-search-match={rightMatch ? "true" : undefined}
                className={cn(
                  "group flex items-stretch min-w-0 overflow-hidden scroll-mt-32",
                  pair.right?.kind === "add"
                    ? "bg-add-bg"
                    : pair.right
                      ? "bg-code-bg"
                      : "hatched opacity-40",
                  rightMatch && "shadow-[inset_3px_0_0_var(--amber-brand)]",
                  rightHl && "diff-line-highlight",
                )}
              >
                <span className="w-11 shrink-0 select-none px-2 text-right text-[12px] text-ink-subtle tabular-nums bg-code-gutter">
                  {pair.right?.newLine || ""}
                </span>
                {!readOnly ? (
                  <span className="flex w-6 shrink-0 items-center justify-center">
                    {pair.right?.newLine ? (
                      <button
                        type="button"
                        aria-label={`Add note on new line ${pair.right.newLine}`}
                        onClick={() => onSetComposingAt({ side: "new", line: pair.right?.newLine ?? 1 })}
                        className="inline-flex size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100"
                      >
                        <MessageSquarePlus className="size-3.5" />
                      </button>
                    ) : null}
                  </span>
                ) : (
                  <span className="w-2 shrink-0" />
                )}
                <pre className={cn("m-0 flex-1 min-w-0 pr-3 text-ink font-mono", codeWrapClass)}>
                  {pair.right ? (
                    <>
                      {pair.right.kind === "add" ? "+ " : "  "}
                      <HighlightedCode
                        text={pair.right.text}
                        lang={lang}
                        span={pair.rightSpan}
                        kind={pair.right.kind === "add" ? "add" : "context"}
                      />
                    </>
                  ) : ""}
                </pre>
              </div>
            </div>
            {pair.left?.oldLine && pair.left.kind === "delete"
              ? renderAttachments("old", pair.left.oldLine)
              : null}
            {pair.right?.newLine ? renderAttachments("new", pair.right.newLine) : null}
          </React.Fragment>
        );
      })}
    </>
  );
}

export function DiffHunkView({
  file,
  hunk,
  hunkIdx,
  mode,
  lang,
  collapsed,
  hunkAdds,
  hunkDels,
  highlightedAnchor,
  lowerQuery,
  splitRows,
  unifiedSpans,
  deferHunkPaint,
  codeWrapClass,
  readOnly,
  canTapNote,
  copiedKey,
  onCopySnippet,
  onSetComposingAt,
  onToggleHunk,
  renderAttachments,
  lineLimit,
  onShowAllLines,
}: DiffHunkViewProps): React.ReactElement {
  const truncated = !collapsed && lineLimit !== undefined && lineLimit < (mode === "unified" ? hunk.lines.length : splitRows.length);
  const hiddenCount = mode === "unified" ? hunk.lines.length - (lineLimit ?? hunk.lines.length) : splitRows.length - (lineLimit ?? splitRows.length);
  return (
    <div className="w-full max-w-full">
      <button
        type="button"
        data-hunk-header={hunkIdx}
        data-testid={`diff-hunk-${hunkIdx}`}
        onClick={() => onToggleHunk(hunkIdx)}
        className="w-full flex items-center gap-2 border-b border-line bg-surface-inset px-4 py-2 font-mono text-[12.5px] text-ink-subtle hover:text-ink overflow-x-auto [&:not(:first-child)]:border-t whitespace-nowrap text-left cursor-pointer scroll-mt-40"
      >
        {collapsed ? <ChevronRight className="size-3.5 shrink-0" /> : <ChevronDown className="size-3.5 shrink-0" />}
        <span className="truncate">
          {hunk.header || `@@ -${hunk.oldStart},${hunk.oldCount} +${hunk.newStart},${hunk.newCount} @@`}
        </span>
        <span className="ml-auto flex items-center gap-2 text-[12.5px] tabular-nums shrink-0 pl-3">
          {hunkAdds > 0 ? <span className="text-add-ink">+{hunkAdds}</span> : null}
          {hunkDels > 0 ? <span className="text-del-ink">-{hunkDels}</span> : null}
          {collapsed ? (
            <span className="text-ink-subtle">{plural(hunk.lines.length, "line")} hidden</span>
          ) : null}
        </span>
      </button>
      {collapsed ? null : mode === "unified" ? (
        <div className={cn("font-mono diff-code-unified w-full max-w-full", deferHunkPaint && "diff-hunk-body")}>
          <UnifiedRows
            filePath={file.path}
            hunk={hunk}
            hunkIdx={hunkIdx}
            lang={lang}
            highlightedAnchor={highlightedAnchor}
            lowerQuery={lowerQuery}
            unifiedSpans={unifiedSpans}
            codeWrapClass={codeWrapClass}
            readOnly={readOnly}
            canTapNote={canTapNote}
            copiedKey={copiedKey}
            onCopySnippet={onCopySnippet}
            onSetComposingAt={onSetComposingAt}
            renderAttachments={renderAttachments}
            lineLimit={lineLimit}
          />
        </div>
      ) : (
        <div className={cn("font-mono diff-code-split w-full max-w-full", deferHunkPaint && "diff-hunk-body")}>
          <SplitRows
            filePath={file.path}
            hunkIdx={hunkIdx}
            lang={lang}
            splitRows={splitRows}
            highlightedAnchor={highlightedAnchor}
            lowerQuery={lowerQuery}
            codeWrapClass={codeWrapClass}
            readOnly={readOnly}
            onSetComposingAt={onSetComposingAt}
            renderAttachments={renderAttachments}
            lineLimit={lineLimit}
          />
        </div>
      )}
      {truncated ? (
        <div
          className="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-surface-inset px-3 py-2 text-[13px] text-ink-muted"
          data-testid={`hunk-hidden-${hunkIdx}`}
        >
          <span>
            {plural(Math.max(0, hiddenCount), "line")} hidden in this large-file preview.
          </span>
          {onShowAllLines ? (
            <button
              type="button"
              data-testid="large-hunk-show-all"
              onClick={onShowAllLines}
              className="cursor-pointer rounded-md border border-line px-2 py-1 text-xs font-medium text-ink hover:bg-surface-hover"
            >
              Show all lines
            </button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
