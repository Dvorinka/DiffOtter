import React, { useEffect, useMemo, useRef, useState } from "react";
import type { DiffFile, Finding, ReviewNote } from "@/api/client";
import { Button } from "@/components/ui/button";
import { SeverityBadge } from "@/components/StatusBadges";
import { DiffHunkView } from "@/components/diff/DiffHunkView";
import { DiffToolbar } from "@/components/diff/DiffToolbar";
import { InlineAttachments } from "@/components/diff/InlineAttachments";
import {
  LARGE_FILE_LINE_THRESHOLD,
  LARGE_FILE_PREVIEW_LINES,
  computeUnifiedSpans,
  findMatchesInFile,
  isLineHighlighted,
  pairHunkForSplit,
  type DiffMode,
  type ReviewAnchor,
  type TriageDisposition,
} from "@/components/diff/model";
import { detectLanguage } from "@/lib/syntax";
import { cn } from "@/lib/utils";
import { useDisplayPrefs } from "@/lib/prefs";
import { useNarrow } from "@/lib/useNarrow";
import { plural } from "@/lib/verdict";

export { HighlightedCode } from "@/components/diff/HighlightedCode";

interface DiffViewerProps {
  file: DiffFile;
  findings: Finding[];
  notes: ReviewNote[];
  mode: DiffMode;
  onModeChange: (mode: DiffMode) => void;
  highlightedAnchor: ReviewAnchor | null;
  selectedFindingId: string | null;
  onSelectFinding: (id: string) => void;
  readOnly?: boolean;
  reviewed?: boolean;
  changedSince?: boolean;
  onToggleReviewed?: () => void;
  onQuickDisposition?: (findingId: string, disposition: TriageDisposition) => Promise<void>;
  onCreateNote?: (input: {
    path: string;
    side: "old" | "new";
    startLine: number;
    endLine: number;
    body: string;
  }) => Promise<void>;
  onToggleNoteResolved?: (noteId: string, resolved: boolean) => Promise<void>;
  /** Editor deep link for this file (local mode only); null hides the action. */
  editorUrl?: string | null;
  /** Optional sticky offset class for the file header under a sticky river bar. */
  stickyHeaderClass?: string;
  /** Optional attached footer inside the diff panel (for next-unread navigation). */
  footer?: React.ReactNode;
}

export function DiffViewer({
  file,
  findings,
  notes,
  mode: wantedMode,
  onModeChange,
  highlightedAnchor,
  selectedFindingId,
  onSelectFinding,
  readOnly = false,
  reviewed = false,
  changedSince = false,
  onToggleReviewed,
  onQuickDisposition,
  onCreateNote,
  onToggleNoteResolved,
  editorUrl = null,
  stickyHeaderClass,
  footer,
}: DiffViewerProps): React.ReactElement {
  const narrow = useNarrow();
  // Two columns of code do not fit a phone.
  const mode = narrow ? "unified" : wantedMode;
  const [composingAt, setComposingAt] = useState<{ side: "old" | "new"; line: number } | null>(null);
  const [noteBody, setNoteBody] = useState("");
  const [savingNote, setSavingNote] = useState(false);
  const [prefs, updatePrefs] = useDisplayPrefs();
  const wrapLines = prefs.wrapLines;
  const [copiedPath, setCopiedPath] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [expandedFixes, setExpandedFixes] = useState<Set<string>>(new Set());
  const [collapsedHunks, setCollapsedHunks] = useState<Set<number>>(new Set());
  const [searchOpen, setSearchOpen] = useState(false);
  const [findQuery, setFindQuery] = useState("");
  const [findIndex, setFindIndex] = useState(0);
  const [expandedLargeFiles, setExpandedLargeFiles] = useState<Set<string>>(new Set());
  const rootRef = useRef<HTMLDivElement>(null);
  const lastGRef = useRef(0);
  const lang = useMemo(() => detectLanguage(file.path), [file.path]);

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (target?.closest?.('button[aria-haspopup="listbox"], [data-select-popover]')) return;
      if (document.querySelector("[role=dialog]")) return;
      const root = rootRef.current;
      if (!root || file.hunks.length === 0) return;
      const smooth = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
      if (e.key === "}" || e.key === "{") {
        const headers = Array.from(root.querySelectorAll<HTMLElement>("[data-hunk-header]"));
        if (headers.length === 0) return;
        const threshold = 140;
        const next =
          e.key === "}"
            ? headers.find((h) => h.getBoundingClientRect().top > threshold)
            : [...headers].reverse().find((h) => h.getBoundingClientRect().top < threshold - 16);
        if (next) {
          e.preventDefault();
          next.scrollIntoView({ behavior: smooth, block: "start" });
        }
        return;
      }
      const scroller = (() => {
        let node = root.parentElement;
        while (node) {
          const style = window.getComputedStyle(node);
          if ((style.overflowY === "auto" || style.overflowY === "scroll") && node.scrollHeight > node.clientHeight) {
            return node;
          }
          node = node.parentElement;
        }
        return null;
      })();
      if (e.key === "G") {
        e.preventDefault();
        const rect = root.getBoundingClientRect();
        if (scroller) {
          scroller.scrollTo({ top: Math.max(0, scroller.scrollTop + rect.bottom - scroller.clientHeight + 24), behavior: smooth });
        } else {
          window.scrollTo({ top: Math.max(0, window.scrollY + rect.bottom - window.innerHeight + 24), behavior: smooth });
        }
        return;
      }
      if (e.key === "g") {
        const now = Date.now();
        if (now - lastGRef.current < 650) {
          e.preventDefault();
          lastGRef.current = 0;
          const rect = root.getBoundingClientRect();
          if (scroller) {
            scroller.scrollTo({ top: Math.max(0, scroller.scrollTop + rect.top - 120), behavior: smooth });
          } else {
            window.scrollTo({ top: Math.max(0, window.scrollY + rect.top - 120), behavior: smooth });
          }
        } else {
          lastGRef.current = now;
        }
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [file.path, file.hunks.length]);

  const totalHunkLines = useMemo(
    () => file.hunks.reduce((sum, h) => sum + h.lines.length, 0),
    [file.hunks],
  );
  const hunkStats = useMemo(
    () =>
      file.hunks.map((h) => {
        let adds = 0;
        let dels = 0;
        for (const l of h.lines) {
          if (l.kind === "add") adds++;
          else if (l.kind === "delete") dels++;
        }
        return { adds, dels };
      }),
    [file.hunks],
  );
  const isLargeCollapsed = totalHunkLines > LARGE_FILE_LINE_THRESHOLD && !expandedLargeFiles.has(file.path);

  // Large files render a bounded preview: at most LARGE_FILE_PREVIEW_LINES
  // lines across visible hunks, plus headers/footers for hunks with evidence
  // so the full file is one explicit Show all action away.
  const previewHunkLimits = useMemo(() => {
    if (!isLargeCollapsed) return null;
    const limits = new Map<number, number>();
    let remaining = LARGE_FILE_PREVIEW_LINES;
    file.hunks.forEach((h, idx) => {
      const hasAttachment =
        findings.some((f) => {
          const ev = f.evidence[0];
          return ev && ev.path === file.path && h.lines.some((l) => (ev.side === "old" ? l.oldLine : l.newLine) === ev.endLine);
        }) ||
        notes.some((n) => n.path === file.path && h.lines.some((l) => (n.side === "old" ? l.oldLine : l.newLine) === n.endLine));
      if (!hasAttachment && remaining <= 0) return;
      const limit = Math.max(0, Math.min(h.lines.length, remaining));
      if (limit > 0 || hasAttachment) {
        limits.set(idx, limit);
        remaining -= limit;
      }
    });
    return limits;
  }, [file.hunks, file.path, findings, isLargeCollapsed, notes]);

  // Memoize hunk pairing and intraline diffs so typing/hovering never recomputes LCS.
  const splitRowsByHunk = useMemo(
    () => (mode === "split" ? file.hunks.map((h) => pairHunkForSplit(h.lines)) : []),
    [file.hunks, mode],
  );
  const unifiedSpansByHunk = useMemo(
    () => (mode === "unified" ? file.hunks.map((h) => computeUnifiedSpans(h.lines)) : []),
    [file.hunks, mode],
  );
  const lowerQuery = findQuery.trim().toLowerCase();
  const findMatches = useMemo(() => findMatchesInFile(file.hunks, lowerQuery), [file.hunks, lowerQuery]);

  const activeFindIdx = findMatches.length > 0 ? Math.min(findIndex, findMatches.length - 1) : 0;

  function stepFindMatch(delta: number) {
    if (findMatches.length === 0) return;
    const nextIdx = (activeFindIdx + delta + findMatches.length) % findMatches.length;
    setFindIndex(nextIdx);
    const match = findMatches[nextIdx];
    if (!match) return;
    setCollapsedHunks((prev) => {
      if (!prev.has(match.hunkIdx)) return prev;
      const next = new Set(prev);
      next.delete(match.hunkIdx);
      return next;
    });
    requestAnimationFrame(() => {
      const el = document.getElementById(match.domId);
      el?.scrollIntoView({ behavior: "smooth", block: "center" });
    });
  }

  function toggleAllHunks() {
    if (collapsedHunks.size === file.hunks.length) {
      setCollapsedHunks(new Set());
    } else {
      setCollapsedHunks(new Set(file.hunks.map((_, i) => i)));
    }
  }

  const fileFindings = useMemo(
    () => findings.filter((f) => f.evidence[0]?.path === file.path),
    [findings, file.path],
  );

  const findingsByAnchor = useMemo(() => {
    const map = new Map<string, Finding[]>();
    for (const f of fileFindings) {
      const ev = f.evidence[0];
      if (!ev) continue;
      const key = `${ev.side}:${ev.endLine}`;
      const list = map.get(key) ?? [];
      list.push(f);
      map.set(key, list);
    }
    return map;
  }, [fileFindings]);

  const notesByAnchor = useMemo(() => {
    const map = new Map<string, ReviewNote[]>();
    for (const n of notes) {
      if (n.path !== file.path) continue;
      const key = `${n.side}:${n.endLine}`;
      const list = map.get(key) ?? [];
      list.push(n);
      map.set(key, list);
    }
    return map;
  }, [notes, file.path]);

  async function submitNote(e: React.FormEvent) {
    e.preventDefault();
    if (!composingAt || !noteBody.trim() || !onCreateNote) return;
    setSavingNote(true);
    try {
      await onCreateNote({
        path: file.path,
        side: composingAt.side,
        startLine: composingAt.line,
        endLine: composingAt.line,
        body: noteBody.trim(),
      });
      setNoteBody("");
      setComposingAt(null);
    } finally {
      setSavingNote(false);
    }
  }

  async function copyFilePath() {
    try {
      await navigator.clipboard.writeText(file.path);
      setCopiedPath(true);
      setTimeout(() => setCopiedPath(false), 1400);
    } catch {
      // clipboard unavailable
    }
  }

  function toggleHunk(idx: number) {
    setCollapsedHunks((prev) => {
      const next = new Set(prev);
      if (next.has(idx)) next.delete(idx);
      else next.add(idx);
      return next;
    });
  }

  function toggleFix(findingId: string) {
    setExpandedFixes((prev) => {
      const next = new Set(prev);
      if (next.has(findingId)) next.delete(findingId);
      else next.add(findingId);
      return next;
    });
  }

  async function copySnippet(key: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1400);
    } catch {
      // clipboard unavailable
    }
  }

  function toggleSearch() {
    setSearchOpen((v) => {
      if (v) setFindQuery("");
      return !v;
    });
  }

  function changeFindQuery(value: string) {
    setFindQuery(value);
    setFindIndex(0);
  }

  function closeSearch() {
    setFindQuery("");
    setFindIndex(0);
    setSearchOpen(false);
  }

  function renderInlineAttachments(side: "old" | "new", lineNo: number) {
    const key = `${side}:${lineNo}`;
    const lineFindings = findingsByAnchor.get(key) ?? [];
    const lineNotes = notesByAnchor.get(key) ?? [];
    const isComposing = !readOnly && composingAt?.side === side && composingAt.line === lineNo;
    return (
      <InlineAttachments
        file={file}
        side={side}
        lineNo={lineNo}
        lineFindings={lineFindings}
        lineNotes={lineNotes}
        isComposing={isComposing}
        readOnly={readOnly}
        selectedFindingId={selectedFindingId}
        onSelectFinding={onSelectFinding}
        expandedFixes={expandedFixes}
        onToggleFix={toggleFix}
        copiedKey={copiedKey}
        onCopySnippet={(key, text) => void copySnippet(key, text)}
        onQuickDisposition={onQuickDisposition}
        onToggleNoteResolved={onToggleNoteResolved}
        noteBody={noteBody}
        savingNote={savingNote}
        onNoteBodyChange={setNoteBody}
        onSubmitNote={(e) => void submitNote(e)}
        onCancelCompose={() => {
          setComposingAt(null);
          setNoteBody("");
        }}
      />
    );
  }

  // No hover on a phone, so there the line number itself takes the note.
  const canTapNote = narrow && !readOnly && Boolean(onCreateNote);
  const codeWrapClass = wrapLines ? "whitespace-pre-wrap break-words" : "whitespace-pre overflow-x-auto";

  return (
    <div ref={rootRef} data-testid="diff-viewer" className="panel panel-bleed flex min-w-0 flex-col overflow-clip sm:max-w-full">
      <DiffToolbar
        file={file}
        narrow={narrow}
        mode={mode}
        onModeChange={onModeChange}
        searchOpen={searchOpen}
        onToggleSearch={toggleSearch}
        collapsedHunks={collapsedHunks}
        onToggleAllHunks={toggleAllHunks}
        wrapLines={wrapLines}
        onToggleWrap={() => updatePrefs({ wrapLines: !wrapLines })}
        reviewed={reviewed}
        onToggleReviewed={onToggleReviewed}
        editorUrl={editorUrl}
        copiedPath={copiedPath}
        onCopyPath={() => void copyFilePath()}
        stickyHeaderClass={stickyHeaderClass}
        findQuery={findQuery}
        onFindQueryChange={changeFindQuery}
        findMatchesCount={findMatches.length}
        activeFindIdx={activeFindIdx}
        lowerQuery={lowerQuery}
        onStepFind={stepFindMatch}
        onCloseSearch={closeSearch}
      />

      {changedSince || (file.oldPath && file.oldPath !== file.path) || file.status === "added" || file.status === "deleted" ? (
        <p className={cn("border-b border-line px-4 py-2.5 text-[13.5px]", changedSince ? "bg-amber-soft text-ink" : "text-ink-subtle")}>
          {changedSince ? "This file changed since you last read it. " : null}
          {file.oldPath && file.oldPath !== file.path ? (
            <>
              Renamed from <span className="break-all font-mono text-xs">{file.oldPath}</span>.{" "}
            </>
          ) : null}
          {file.status === "added" ? "New file." : file.status === "deleted" ? "This file was deleted." : null}
        </p>
      ) : null}

      {file.binary ? (
        <div className="px-6 py-12 text-center">
          <span className="hatched mx-auto mb-4 block h-3 w-24 rounded-[4px]" aria-hidden="true" />
          <p className="text-[15px] font-semibold text-ink">Binary file, not checked</p>
          <p className="mx-auto max-w-[46ch] text-sm text-ink-muted">
            There are no lines to compare. It counts as skipped, never as clean.
          </p>
        </div>
      ) : file.hunks.length === 0 ? (
        <div className="px-6 py-12 text-center">
          <p className="text-[15px] font-semibold text-ink">No lines changed</p>
          <p className="text-sm text-ink-muted">Only the name or file mode is different.</p>
        </div>
      ) : (
        <div className="w-full max-w-full overflow-hidden">
          {isLargeCollapsed ? (
            <div
              className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-surface-inset px-4 py-2.5 text-[13.5px] text-ink-muted"
              data-testid="large-file-guard"
            >
              <span>
                Large diff ({plural(totalHunkLines, "line")}). Showing the first {LARGE_FILE_PREVIEW_LINES} lines plus headers for hunks with findings or notes to keep opening and scrolling responsive.
              </span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                data-testid="large-file-expand-btn"
                onClick={() =>
                  setExpandedLargeFiles((prev) => {
                    const next = new Set(prev);
                    next.add(file.path);
                    return next;
                  })
                }
              >
                Show all {totalHunkLines} lines
              </Button>
            </div>
          ) : null}
          {file.hunks.map((hunk, hunkIdx) => {
            if (previewHunkLimits && !previewHunkLimits.has(hunkIdx)) return null;
            const collapsed = collapsedHunks.has(hunkIdx);
            const unifiedSpans = mode === "unified" && !collapsed ? (unifiedSpansByHunk[hunkIdx] ?? null) : null;
            const stats = hunkStats[hunkIdx] ?? { adds: 0, dels: 0 };
            const hunkAdds = stats.adds;
            const hunkDels = stats.dels;
            const hasHighlight =
              Boolean(highlightedAnchor && highlightedAnchor.path === file.path) &&
              hunk.lines.some((l) => isLineHighlighted(file.path, l, highlightedAnchor));
            const deferHunkPaint = !lowerQuery && !hasHighlight && file.hunks.length > 1;
            return (
              <DiffHunkView
                key={hunkIdx}
                file={file}
                hunk={hunk}
                hunkIdx={hunkIdx}
                mode={mode}
                lang={lang}
                collapsed={collapsed}
                hunkAdds={hunkAdds}
                hunkDels={hunkDels}
                highlightedAnchor={highlightedAnchor}
                lowerQuery={lowerQuery}
                splitRows={splitRowsByHunk[hunkIdx] ?? []}
                unifiedSpans={unifiedSpans}
                deferHunkPaint={deferHunkPaint}
                codeWrapClass={codeWrapClass}
                readOnly={readOnly}
                canTapNote={canTapNote}
                copiedKey={copiedKey}
                onCopySnippet={(key, text) => void copySnippet(key, text)}
                onSetComposingAt={setComposingAt}
                onToggleHunk={toggleHunk}
                renderAttachments={renderInlineAttachments}
                lineLimit={previewHunkLimits ? (previewHunkLimits.get(hunkIdx) ?? 0) : undefined}
                onShowAllLines={
                  isLargeCollapsed
                    ? () =>
                        setExpandedLargeFiles((prev) => {
                          const next = new Set(prev);
                          next.add(file.path);
                          return next;
                        })
                    : undefined
                }
              />
            );
          })}
        </div>
      )}

      {fileFindings
        .filter((f) => {
          const ev = f.evidence[0];
          if (!ev) return false;
          return !file.hunks.some((h) =>
            h.lines.some((l) =>
              ev.side === "new" ? l.newLine === ev.endLine : l.oldLine === ev.endLine,
            ),
          );
        })
        .map((f) => (
          <button
            key={f.id}
            type="button"
            onClick={() => onSelectFinding(f.id)}
            className="flex w-full cursor-pointer flex-col gap-0.5 border-t border-line px-4 py-3 text-left hover:bg-surface-hover"
          >
            <span className="flex items-center gap-3">
              <SeverityBadge severity={f.severity} />
              <span className="text-xs text-ink-subtle">
                {f.evidence[0]?.side} line {f.evidence[0]?.startLine} is outside the lines shown
              </span>
            </span>
            <span className="text-sm text-ink">{f.message}</span>
          </button>
        ))}
      {canTapNote && file.hunks.length > 0 ? (
        <p className="border-t border-line px-4 py-3 text-[13px] text-ink-subtle">Tap a line number to leave a note.</p>
      ) : null}
      {footer ? (
        <div className="border-t border-line bg-surface-inset" data-testid="diff-footer">
          {footer}
        </div>
      ) : null}
    </div>
  );
}
