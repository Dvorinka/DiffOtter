import React, { useMemo, useState } from "react";
import {
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ChevronsDownUp,
  ChevronsUpDown,
  Copy,
  ExternalLink,
  Lightbulb,
  MessageSquarePlus,
  Search,
  WrapText,
  X,
} from "lucide-react";
import type { DiffFile, DiffHunk, DiffLine, Finding, ReviewNote } from "@/api/client";
import { Button } from "@/components/ui/button";
import { PatchGlyph, patchTone } from "@/components/Current";
import { Segmented } from "@/components/Page";
import { Textarea } from "@/components/ui/primitives";
import { Churn, DispositionBadge, SeverityBadge } from "@/components/StatusBadges";
import { computeIntralineHighlight, type IntralineSpan } from "@/lib/intraline";
import { getRemediationGuidance } from "@/lib/remediation";
import { detectLanguage, tokenizeLine, type SyntaxLang } from "@/lib/syntax";
import { cn } from "@/lib/utils";
import { useDisplayPrefs } from "@/lib/prefs";
import { useNarrow } from "@/lib/useNarrow";
import { isDecided, isSettled, plural } from "@/lib/verdict";

export function HighlightedCode({
  text,
  lang,
  span,
  kind,
}: {
  text: string;
  lang: SyntaxLang;
  span?: IntralineSpan | null;
  kind?: "add" | "delete" | "context";
}): React.ReactElement {
  const tokens = useMemo(() => tokenizeLine(text, lang), [text, lang]);
  const emphClass =
    kind === "add" ? "diff-emph-add" : kind === "delete" ? "diff-emph-del" : "";

  if (!span || !emphClass) {
    return (
      <>
        {tokens.map((tok, i) =>
          tok.kind === "plain" ? (
            <React.Fragment key={i}>{tok.text}</React.Fragment>
          ) : (
            <span key={i} className={`tok-${tok.kind}`}>{tok.text}</span>
          ),
        )}
      </>
    );
  }

  // Layer intraline character emphasis directly over syntax tokens.
  const pieces: React.ReactNode[] = [];
  let pos = 0;
  for (let i = 0; i < tokens.length; i++) {
    const tok = tokens[i];
    if (!tok) continue;
    const tStart = pos;
    const tEnd = pos + tok.text.length;
    const tokClass = tok.kind === "plain" ? undefined : `tok-${tok.kind}`;

    if (tEnd <= span.start || tStart >= span.end) {
      pieces.push(
        tokClass ? (
          <span key={`${i}-a`} className={tokClass}>{tok.text}</span>
        ) : (
          <React.Fragment key={`${i}-a`}>{tok.text}</React.Fragment>
        ),
      );
    } else {
      const preEnd = Math.max(tStart, span.start) - tStart;
      const midEnd = Math.min(tEnd, span.end) - tStart;
      const before = tok.text.slice(0, preEnd);
      const mid = tok.text.slice(preEnd, midEnd);
      const after = tok.text.slice(midEnd);
      if (before) {
        pieces.push(
          tokClass ? (
            <span key={`${i}-b`} className={tokClass}>{before}</span>
          ) : (
            <React.Fragment key={`${i}-b`}>{before}</React.Fragment>
          ),
        );
      }
      if (mid) {
        pieces.push(
          <mark key={`${i}-m`} className={cn(tokClass, emphClass, "text-inherit")}>
            {mid}
          </mark>,
        );
      }
      if (after) {
        pieces.push(
          tokClass ? (
            <span key={`${i}-c`} className={tokClass}>{after}</span>
          ) : (
            <React.Fragment key={`${i}-c`}>{after}</React.Fragment>
          ),
        );
      }
    }
    pos = tEnd;
  }
  return <>{pieces}</>;
}

const TRIAGE = [
  { id: "accept", value: "accepted", label: "Accept" },
  { id: "dismiss", value: "dismissed", label: "Dismiss" },
  { id: "resolve", value: "resolved", label: "Resolve" },
] as const;

interface DiffViewerProps {
  file: DiffFile;
  findings: Finding[];
  notes: ReviewNote[];
  mode: "unified" | "split";
  onModeChange: (mode: "unified" | "split") => void;
  highlightedAnchor: { path: string; side: "old" | "new"; startLine: number; endLine: number } | null;
  selectedFindingId: string | null;
  onSelectFinding: (id: string) => void;
  readOnly?: boolean;
  reviewed?: boolean;
  changedSince?: boolean;
  onToggleReviewed?: () => void;
  onQuickDisposition?: (findingId: string, disposition: "accepted" | "dismissed" | "resolved") => Promise<void>;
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
}

interface SplitRow {
  left: DiffLine | null;
  right: DiffLine | null;
  leftSpan: IntralineSpan | null;
  rightSpan: IntralineSpan | null;
}

function pairHunkForSplit(lines: DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (!line) {
      i++;
      continue;
    }
    if (line.kind === "context") {
      rows.push({ left: line, right: line, leftSpan: null, rightSpan: null });
      i++;
      continue;
    }
    const dels: DiffLine[] = [];
    const adds: DiffLine[] = [];
    while (i < lines.length && lines[i]?.kind === "delete") {
      const l = lines[i];
      if (l) dels.push(l);
      i++;
    }
    while (i < lines.length && lines[i]?.kind === "add") {
      const l = lines[i];
      if (l) adds.push(l);
      i++;
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let k = 0; k < maxLen; k++) {
      const left = dels[k] ?? null;
      const right = adds[k] ?? null;
      const pair =
        left && right
          ? computeIntralineHighlight(left.text, right.text)
          : { oldSpan: null, newSpan: null };
      rows.push({
        left,
        right,
        leftSpan: pair.oldSpan,
        rightSpan: pair.newSpan,
      });
    }
  }
  return rows;
}

function computeUnifiedSpans(lines: DiffLine[]): Map<number, IntralineSpan> {
  const map = new Map<number, IntralineSpan>();
  let i = 0;
  while (i < lines.length) {
    const dels: number[] = [];
    const adds: number[] = [];
    while (i < lines.length && lines[i]?.kind === "delete") {
      dels.push(i);
      i++;
    }
    while (i < lines.length && lines[i]?.kind === "add") {
      adds.push(i);
      i++;
    }
    if (dels.length === 0 && adds.length === 0) {
      i++;
      continue;
    }
    const pairs = Math.min(dels.length, adds.length);
    for (let k = 0; k < pairs; k++) {
      const di = dels[k];
      const ai = adds[k];
      if (di === undefined || ai === undefined) continue;
      const dl = lines[di];
      const al = lines[ai];
      if (!dl || !al) continue;
      const { oldSpan, newSpan } = computeIntralineHighlight(dl.text, al.text);
      if (oldSpan) map.set(di, oldSpan);
      if (newSpan) map.set(ai, newSpan);
    }
  }
  return map;
}

function isLineHighlighted(
  filePath: string,
  line: DiffLine,
  anchor: DiffViewerProps["highlightedAnchor"],
): boolean {
  if (!anchor || anchor.path !== filePath) return false;
  if (anchor.side === "new" && line.newLine && line.newLine >= anchor.startLine && line.newLine <= anchor.endLine) {
    return true;
  }
  if (anchor.side === "old" && line.oldLine && line.oldLine >= anchor.startLine && line.oldLine <= anchor.endLine) {
    return true;
  }
  return false;
}

const LARGE_FILE_LINE_THRESHOLD = 1500;
const LARGE_FILE_PREVIEW_LINES = 400;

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
  const lang = useMemo(() => detectLanguage(file.path), [file.path]);

  const totalHunkLines = useMemo(
    () => file.hunks.reduce((sum, h) => sum + h.lines.length, 0),
    [file.hunks],
  );
  const isLargeCollapsed = totalHunkLines > LARGE_FILE_LINE_THRESHOLD && !expandedLargeFiles.has(file.path);

  const visibleHunkIndices = useMemo(() => {
    if (!isLargeCollapsed) return null;
    const keep = new Set<number>();
    let shownLines = 0;
    file.hunks.forEach((h, idx) => {
      const hasAttachment =
        findings.some((f) => {
          const ev = f.evidence[0];
          return ev && ev.path === file.path && h.lines.some((l) => (ev.side === "old" ? l.oldLine : l.newLine) === ev.endLine);
        }) ||
        notes.some((n) => n.path === file.path && h.lines.some((l) => (n.side === "old" ? l.oldLine : l.newLine) === n.endLine));
      if (hasAttachment || shownLines < LARGE_FILE_PREVIEW_LINES) {
        keep.add(idx);
        shownLines += h.lines.length;
      }
    });
    return keep;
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
  const findMatches = useMemo(() => {
    if (!lowerQuery) return [] as Array<{ hunkIdx: number; domId: string }>;
    const hits: Array<{ hunkIdx: number; domId: string }> = [];
    file.hunks.forEach((h, hunkIdx) => {
      h.lines.forEach((l) => {
        if (!l.text.toLowerCase().includes(lowerQuery)) return;
        const side: "old" | "new" = l.kind === "delete" ? "old" : "new";
        const lineNo = side === "old" ? (l.oldLine ?? 0) : (l.newLine ?? 0);
        if (lineNo > 0) {
          hits.push({ hunkIdx, domId: `diff-${side}-${lineNo}` });
        }
      });
    });
    return hits;
  }, [file.hunks, lowerQuery]);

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

  function buildFixPrompt(f: Finding): string {
    const ev = f.evidence[0];
    const loc = ev ? `${ev.path}:${ev.startLine}${ev.endLine > ev.startLine ? `-${ev.endLine}` : ""} (${ev.side} side)` : file.path;
    const lines: string[] = [];
    if (ev) {
      for (const h of file.hunks) {
        const idx = h.lines.findIndex((l) => (ev.side === "old" ? l.oldLine : l.newLine) === ev.startLine);
        if (idx >= 0) {
          const lo = Math.max(0, idx - 2);
          const hi = Math.min(h.lines.length, idx + 5);
          for (const l of h.lines.slice(lo, hi)) {
            lines.push(`${l.kind === "add" ? "+" : l.kind === "delete" ? "-" : " "}${l.text}`);
          }
          break;
        }
      }
    }
    return [
      `Fix this DiffOtter finding with the smallest safe change:`,
      `- Severity/Category: [${f.severity}] ${f.category}`,
      `- Location: ${loc}`,
      `- Finding: ${f.message}`,
      ...(lines.length > 0 ? ["```diff", ...lines, "```"] : []),
    ].join("\n");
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

  function renderInlineAttachments(side: "old" | "new", lineNo: number) {
    const key = `${side}:${lineNo}`;
    const lineFindings = findingsByAnchor.get(key) ?? [];
    const lineNotes = notesByAnchor.get(key) ?? [];
    const isComposing = !readOnly && composingAt?.side === side && composingAt.line === lineNo;
    if (lineFindings.length === 0 && lineNotes.length === 0 && !isComposing) return null;

    return (
      <div className="flex w-full min-w-0 flex-col gap-2 whitespace-normal bg-code-bg py-2 pl-3 pr-3 font-sans sm:pl-[88px]">
        {lineFindings.map((f) => {
          const isSelected = f.id === selectedFindingId;
          const guidance = getRemediationGuidance(f);
          const fixOpen = expandedFixes.has(f.id);
          const settled = isSettled(f);
          const ev = f.evidence[0];
          return (
            <article
              key={f.id}
              onClick={() => onSelectFinding(f.id)}
              data-testid={`inline-finding-${f.id}`}
              data-selected={isSelected ? "true" : undefined}
              className={cn(
                "relative w-full max-w-[640px] cursor-pointer break-words rounded-[10px] border bg-surface",
                isSelected
                  ? "border-ink shadow-[0_0_0_1px_var(--ink)]"
                  : isDecided(f)
                    ? "border-line"
                    : f.severity === "error"
                    ? "border-danger-border"
                    : f.severity === "warning"
                      ? "border-amber-brand/70"
                      : "border-line-strong",
              )}
            >
              {/* The stitch: ties the card to the line above it. */}
              <span
                className={cn("patch absolute -top-[7px] left-3", patchTone([f]))}
                aria-hidden="true"
              >
                <PatchGlyph />
              </span>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3.5 pt-3">
                <SeverityBadge severity={f.severity} />
                {!readOnly ? <DispositionBadge disposition={f.disposition} /> : null}
                <span className="ml-auto text-xs tabular-nums text-ink-subtle">
                  {f.category}, {side} line {ev?.startLine}
                  {ev && ev.endLine > ev.startLine ? ` to ${ev.endLine}` : ""}
                </span>
              </div>
              <p className={cn("px-3.5 pb-3 pt-1 text-sm leading-relaxed", settled ? "text-ink-subtle" : "text-ink")}>{f.message}</p>
              {guidance && fixOpen ? (
                <div
                  className="mx-3.5 mb-3 flex flex-col gap-1.5 rounded-lg bg-surface-inset p-3"
                  onClick={(e) => e.stopPropagation()}
                  data-testid={`inline-fix-body-${f.id}`}
                >
                  <span className="text-[13px] font-semibold text-ink">{guidance.title}</span>
                  <p className="text-[13px] text-ink-muted">{guidance.summary}</p>
                  <div className="relative rounded-md border border-line bg-code-bg p-2.5 pr-10">
                    <pre className="m-0 overflow-x-auto font-mono text-xs leading-relaxed text-ink">{guidance.safeExample}</pre>
                    <button
                      type="button"
                      aria-label="Copy example"
                      onClick={() => void copySnippet(`fix-${f.id}`, guidance.safeExample)}
                      className="absolute right-1.5 top-1.5 cursor-pointer rounded-md p-1.5 text-ink-subtle hover:bg-surface-hover hover:text-ink"
                    >
                      {copiedKey === `fix-${f.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                    </button>
                  </div>
                  <p className="text-xs text-ink-subtle">A fixed pattern for this rule, not written for your code.</p>
                </div>
              ) : null}
              {(!readOnly && onQuickDisposition) || guidance ? (
                <div
                  className="flex flex-wrap items-center gap-1.5 border-t border-line px-2.5 py-2"
                  onClick={(e) => e.stopPropagation()}
                >
                  {!readOnly && onQuickDisposition
                    ? TRIAGE.map((t) => (
                        <Button
                          key={t.value}
                          size="sm"
                          variant={f.disposition === t.value ? "default" : "outline"}
                          className="h-7 px-2.5 text-xs max-sm:flex-1 max-sm:text-[13px]"
                          aria-pressed={f.disposition === t.value}
                          data-testid={`inline-triage-${t.id}-${f.id}`}
                          onClick={() => void onQuickDisposition(f.id, t.value)}
                        >
                          {t.label}
                        </Button>
                      ))
                    : null}
                  {guidance ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-7 px-2.5 text-xs max-sm:w-full max-sm:text-[13px]"
                      aria-expanded={fixOpen}
                      data-testid={`inline-fix-toggle-${f.id}`}
                      onClick={() => toggleFix(f.id)}
                    >
                      <Lightbulb className="size-3.5" />
                      {fixOpen ? "Hide how to fix" : "How to fix"}
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-7 px-2.5 text-xs max-sm:w-full max-sm:text-[13px]"
                    data-testid={`inline-copy-prompt-${f.id}`}
                    onClick={() => void copySnippet(`prompt-${f.id}`, buildFixPrompt(f))}
                  >
                    {copiedKey === `prompt-${f.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                    {copiedKey === `prompt-${f.id}` ? "Prompt copied" : "Copy fix prompt"}
                  </Button>
                </div>
              ) : null}
            </article>
          );
        })}

        {lineNotes.map((n) => (
          <div
            key={n.id}
            data-testid={`inline-note-${n.id}`}
            className={cn("w-full max-w-[640px] rounded-[10px] border border-line-strong bg-surface px-3.5 py-3", n.resolved && "opacity-70")}
          >
            <div className="flex flex-wrap items-center gap-x-3 text-xs text-ink-subtle">
              <span className="text-[13px] font-semibold text-ink">{n.author}</span>
              {!n.verified ? <span className="text-[11px] text-ink-subtle">(unverified)</span> : null}
              <span>
                {n.resolved ? "Resolved note" : "Note"} on {n.side} line {n.startLine}
              </span>
              {!readOnly && onToggleNoteResolved ? (
                <Button
                  variant="ghost"
                  size="sm"
                  className="ml-auto h-7 px-2 text-xs"
                  onClick={() => void onToggleNoteResolved(n.id, !n.resolved)}
                >
                  {n.resolved ? "Reopen" : "Resolve"}
                </Button>
              ) : null}
            </div>
            <p className="whitespace-pre-wrap text-sm text-ink-muted">{n.body}</p>
          </div>
        ))}

        {isComposing ? (
          <form
            onSubmit={(e) => void submitNote(e)}
            className="flex w-full max-w-[640px] flex-col gap-2 rounded-[10px] border border-line-strong bg-surface p-3"
          >
            <span className="text-[13px] font-semibold text-ink">
              Note on {side} line {lineNo}
            </span>
            <Textarea
              data-testid="note-body-input"
              value={noteBody}
              onChange={(e) => setNoteBody(e.target.value)}
              placeholder="What should the author know about this line?"
              aria-label="Note"
              className="min-h-16 text-sm"
              autoFocus
            />
            <div className="flex items-center justify-end gap-2">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => {
                  setComposingAt(null);
                  setNoteBody("");
                }}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="note-submit-btn"
                disabled={savingNote || !noteBody.trim()}
              >
                {savingNote ? "Saving" : "Save note"}
              </Button>
            </div>
          </form>
        ) : null}
      </div>
    );
  }

  // No hover on a phone, so there the line number itself takes the note.
  const canTapNote = narrow && !readOnly && Boolean(onCreateNote);
  const Gutter = canTapNote ? "button" : "span";
  const codeWrapClass = wrapLines ? "whitespace-pre-wrap break-words" : "whitespace-pre overflow-x-auto";

  return (
    <div className="panel panel-bleed flex min-w-0 flex-col overflow-clip sm:max-w-full">
      <div className="flex items-center justify-between gap-x-3 gap-y-2 border-b border-line px-4 py-2.5 sm:flex-wrap">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-mono text-[13px] text-ink" title={file.path}>
            {narrow ? file.path.split("/").pop() : file.path}
          </span>
          <button
            type="button"
            onClick={() => void copyFilePath()}
            aria-label="Copy file path"
            data-testid="diff-copy-path"
            className="shrink-0 cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
          >
            {copiedPath ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
          </button>
          {editorUrl ? (
            <a
              href={editorUrl}
              data-testid="open-in-editor"
              aria-label={`Open ${file.path} in editor`}
              title="Open in editor"
              className="inline-flex size-6 shrink-0 items-center justify-center rounded text-ink-subtle hover:bg-surface-hover hover:text-ink"
            >
              <ExternalLink className="size-3.5" />
            </a>
          ) : null}
          <Churn added={file.added} deleted={file.deleted} className="shrink-0 text-xs" />
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {file.hunks.length > 0 ? (
            <Button
              variant="ghost"
              size="sm"
              className={cn("px-2", searchOpen && "text-ink")}
              data-testid="diff-search-toggle"
              aria-pressed={searchOpen}
              title="Search in file"
              onClick={() => {
                setSearchOpen((v) => {
                  if (v) setFindQuery("");
                  return !v;
                });
              }}
            >
              <Search className="size-4" />
              <span className="sr-only">Search in file</span>
            </Button>
          ) : null}
          {file.hunks.length > 1 ? (
            <Button
              variant="ghost"
              size="sm"
              className="px-2"
              data-testid="diff-collapse-all-hunks"
              title={collapsedHunks.size === file.hunks.length ? "Expand all hunks" : "Collapse all hunks"}
              onClick={toggleAllHunks}
            >
              {collapsedHunks.size === file.hunks.length ? (
                <ChevronsUpDown className="size-4" />
              ) : (
                <ChevronsDownUp className="size-4" />
              )}
              <span className="sr-only">Toggle all hunks</span>
            </Button>
          ) : null}
          <Button
            variant="ghost"
            size="sm"
            className={cn("px-2", wrapLines && "text-ink")}
            data-testid="diff-wrap-toggle"
            onClick={() => updatePrefs({ wrapLines: !wrapLines })}
            aria-pressed={wrapLines}
            title={wrapLines ? "Long lines wrap" : "Long lines scroll"}
          >
            <WrapText className="size-4" />
            <span className="sr-only">Wrap long lines</span>
          </Button>
          <Segmented
            className="max-sm:hidden"
            label="Diff layout"
            value={mode}
            onChange={onModeChange}
            options={[
              { value: "unified", label: "Unified", testId: "diff-mode-unified" },
              { value: "split", label: "Split", testId: "diff-mode-split" },
            ]}
          />
          {onToggleReviewed && !file.binary ? (
            <Button
              size="sm"
              variant={reviewed ? "outline" : "default"}
              aria-pressed={reviewed}
              data-testid="diff-mark-read"
              className="max-lg:hidden"
              onClick={onToggleReviewed}
            >
              {reviewed ? <Check className="size-3.5" /> : null}
              {reviewed ? "Read" : "Mark as read"}
            </Button>
          ) : null}
        </div>
      </div>

      {searchOpen ? (
        <div className="flex items-center gap-2 border-b border-line bg-surface-inset px-4 py-2" data-testid="diff-search-bar">
          <Search className="size-3.5 shrink-0 text-ink-subtle" />
          <input
            type="search"
            value={findQuery}
            onChange={(e) => {
              setFindQuery(e.target.value);
              setFindIndex(0);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                stepFindMatch(e.shiftKey ? -1 : 1);
              }
            }}
            placeholder="Find text in this file"
            aria-label="Find text in this file"
            data-testid="diff-search-input"
            autoFocus
            className="h-7 min-w-0 flex-1 bg-transparent text-[13px] text-ink outline-none placeholder:text-ink-subtle"
          />
          {lowerQuery ? (
            <span className="shrink-0 text-xs tabular-nums text-ink-subtle" data-testid="diff-search-count">
              {findMatches.length > 0 ? `${activeFindIdx + 1} of ${findMatches.length}` : "0 matches"}
            </span>
          ) : null}
          <button
            type="button"
            aria-label="Previous match"
            data-testid="diff-search-prev"
            disabled={findMatches.length === 0}
            onClick={() => stepFindMatch(-1)}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink disabled:cursor-default disabled:opacity-40"
          >
            <ChevronUp className="size-3.5" />
          </button>
          <button
            type="button"
            aria-label="Next match"
            data-testid="diff-search-next"
            disabled={findMatches.length === 0}
            onClick={() => stepFindMatch(1)}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink disabled:cursor-default disabled:opacity-40"
          >
            <ChevronDown className="size-3.5" />
          </button>
          <button
            type="button"
            aria-label="Close search"
            onClick={() => {
              setFindQuery("");
              setFindIndex(0);
              setSearchOpen(false);
            }}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
          >
            <X className="size-3.5" />
          </button>
        </div>
      ) : null}

      {changedSince || (file.oldPath && file.oldPath !== file.path) || file.status === "added" || file.status === "deleted" ? (
        <p className={cn("border-b border-line px-4 py-2 text-[13px]", changedSince ? "bg-amber-soft text-ink" : "text-ink-subtle")}>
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
              className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-surface-inset px-4 py-2 text-[13px] text-ink-muted"
              data-testid="large-file-guard"
            >
              <span>
                Large diff ({plural(totalHunkLines, "line")}). Showing hunks with findings or notes plus the opening lines to keep scrolling responsive.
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
          {file.hunks.map((hunk: DiffHunk, hunkIdx: number) => {
            if (visibleHunkIndices && !visibleHunkIndices.has(hunkIdx)) return null;
            const collapsed = collapsedHunks.has(hunkIdx);
            const unifiedSpans = mode === "unified" && !collapsed ? (unifiedSpansByHunk[hunkIdx] ?? null) : null;
            const hunkAdds = hunk.lines.filter((l) => l.kind === "add").length;
            const hunkDels = hunk.lines.filter((l) => l.kind === "delete").length;
            return (
              <div key={hunkIdx} className="w-full max-w-full">
                <button
                  type="button"
                  onClick={() => toggleHunk(hunkIdx)}
                  className="w-full flex items-center gap-1.5 border-b border-line bg-surface-inset px-3 py-1.5 font-mono text-xs text-ink-subtle hover:text-ink overflow-x-auto [&:not(:first-child)]:border-t whitespace-nowrap text-left cursor-pointer"
                >
                  {collapsed ? <ChevronRight className="size-3 shrink-0" /> : <ChevronDown className="size-3 shrink-0" />}
                  <span className="truncate">
                    {hunk.header || `@@ -${hunk.oldStart},${hunk.oldCount} +${hunk.newStart},${hunk.newCount} @@`}
                  </span>
                  <span className="ml-auto flex items-center gap-2 text-xs tabular-nums shrink-0 pl-3">
                    {hunkAdds > 0 ? <span className="text-add-ink">+{hunkAdds}</span> : null}
                    {hunkDels > 0 ? <span className="text-del-ink">-{hunkDels}</span> : null}
                    {collapsed ? (
                      <span className="text-ink-subtle">{plural(hunk.lines.length, "line")} hidden</span>
                    ) : null}
                  </span>
                </button>
                {collapsed ? null : mode === "unified" ? (
                  <div className="font-mono diff-code-unified w-full max-w-full">
                    {hunk.lines.map((line, li) => {
                      const hl = isLineHighlighted(file.path, line, highlightedAnchor);
                      const matchesFind = Boolean(lowerQuery && line.text.toLowerCase().includes(lowerQuery));
                      const rowSide: "old" | "new" = line.kind === "delete" ? "old" : "new";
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
                                "hidden w-10 shrink-0 select-none px-1.5 text-right text-ink-subtle tabular-nums bg-code-gutter sm:block",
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
                                    onClick: () => setComposingAt({ side: rowSide, line: rowLineNo }),
                                  }
                                : {})}
                              className={cn(
                                "min-h-6 w-9 shrink-0 select-none px-1.5 text-right align-top text-ink-subtle tabular-nums bg-code-gutter max-sm:flex max-sm:justify-end sm:w-10",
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
                                      aria-label={`Copy reference ${file.path}:${rowLineNo}`}
                                      title={`Copy ${file.path}:L${rowLineNo}`}
                                      onClick={() => void copySnippet(`ref-${rowSide}-${rowLineNo}`, `${file.path}:L${rowLineNo}`)}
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
                                      onClick={() => setComposingAt({ side: rowSide, line: rowLineNo })}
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
                                "w-4 shrink-0 select-none text-center",
                                line.kind === "add" && "text-add-ink font-semibold",
                                line.kind === "delete" && "text-del-ink font-semibold",
                                line.kind === "context" && "text-ink-subtle",
                              )}
                            >
                              {marker}
                            </span>
                            <pre className={cn("m-0 flex-1 min-w-0 pr-3 text-ink font-mono", codeWrapClass)}>
                              <HighlightedCode
                                text={line.text}
                                lang={lang}
                                span={unifiedSpans?.get(li) ?? null}
                                kind={lineKind}
                              />
                            </pre>
                          </div>
                          {rowLineNo > 0 ? renderInlineAttachments(rowSide, rowLineNo) : null}
                        </React.Fragment>
                      );
                    })}
                  </div>
                ) : (
                  <div className="font-mono diff-code-split w-full max-w-full">
                    {(splitRowsByHunk[hunkIdx] ?? []).map((pair, pi) => {
                      const leftHl = pair.left ? isLineHighlighted(file.path, pair.left, highlightedAnchor) : false;
                      const rightHl = pair.right ? isLineHighlighted(file.path, pair.right, highlightedAnchor) : false;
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
                              <span className="w-9 shrink-0 select-none px-1 text-right text-ink-subtle tabular-nums bg-code-gutter">
                                {pair.left?.oldLine || ""}
                              </span>
                              {!readOnly ? (
                                <span className="flex w-6 shrink-0 items-center justify-center">
                                  {pair.left?.kind === "delete" && pair.left.oldLine ? (
                                    <button
                                      type="button"
                                      aria-label={`Add note on old line ${pair.left.oldLine}`}
                                      onClick={() => setComposingAt({ side: "old", line: pair.left?.oldLine ?? 1 })}
                                      className="inline-flex size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100"
                                    >
                                      <MessageSquarePlus className="size-3.5" />
                                    </button>
                                  ) : null}
                                </span>
                              ) : null}
                              <pre className={cn("m-0 flex-1 min-w-0 px-2 text-ink font-mono", codeWrapClass)}>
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
                              <span className="w-9 shrink-0 select-none px-1 text-right text-ink-subtle tabular-nums bg-code-gutter">
                                {pair.right?.newLine || ""}
                              </span>
                              {!readOnly ? (
                                <span className="flex w-6 shrink-0 items-center justify-center">
                                  {pair.right?.newLine ? (
                                    <button
                                      type="button"
                                      aria-label={`Add note on new line ${pair.right.newLine}`}
                                      onClick={() => setComposingAt({ side: "new", line: pair.right?.newLine ?? 1 })}
                                      className="inline-flex size-6 items-center justify-center rounded opacity-0 text-ink-subtle hover:text-ink cursor-pointer group-hover:opacity-100 focus:opacity-100"
                                    >
                                      <MessageSquarePlus className="size-3.5" />
                                    </button>
                                  ) : null}
                                </span>
                              ) : (
                                <span className="w-2 shrink-0" />
                              )}
                              <pre className={cn("m-0 flex-1 min-w-0 pr-2 text-ink font-mono", codeWrapClass)}>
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
                            ? renderInlineAttachments("old", pair.left.oldLine)
                            : null}
                          {pair.right?.newLine ? renderInlineAttachments("new", pair.right.newLine) : null}
                        </React.Fragment>
                      );
                    })}
                  </div>
                )}
              </div>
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
    </div>
  );
}
