import type { DiffFile, DiffHunk, DiffLine, Finding } from "@/api/client";
import { computeIntralineHighlight, type IntralineSpan } from "@/lib/intraline";

export type DiffSide = "old" | "new";

export type DiffMode = "unified" | "split";

export type TriageDisposition = "accepted" | "dismissed" | "resolved";

export interface ReviewAnchor {
  path: string;
  side: DiffSide;
  startLine: number;
  endLine: number;
}

export const TRIAGE = [
  { id: "accept", value: "accepted", label: "Accept" },
  { id: "dismiss", value: "dismissed", label: "Dismiss" },
  { id: "resolve", value: "resolved", label: "Resolve" },
] as const;

export interface SplitRow {
  left: DiffLine | null;
  right: DiffLine | null;
  leftSpan: IntralineSpan | null;
  rightSpan: IntralineSpan | null;
}

export function pairHunkForSplit(lines: DiffLine[]): SplitRow[] {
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

export function computeUnifiedSpans(lines: DiffLine[]): Map<number, IntralineSpan> {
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

export function isLineHighlighted(
  filePath: string,
  line: DiffLine,
  anchor: ReviewAnchor | null,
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

export const LARGE_FILE_LINE_THRESHOLD = 1500;
export const LARGE_FILE_PREVIEW_LINES = 400;

export interface FindMatch {
  hunkIdx: number;
  domId: string;
}

export function findMatchesInFile(hunks: DiffHunk[], lowerQuery: string): FindMatch[] {
  if (!lowerQuery) return [];
  const hits: FindMatch[] = [];
  hunks.forEach((h, hunkIdx) => {
    h.lines.forEach((l) => {
      if (!l.text.toLowerCase().includes(lowerQuery)) return;
      const side: DiffSide = l.kind === "delete" ? "old" : "new";
      const lineNo = side === "old" ? (l.oldLine ?? 0) : (l.newLine ?? 0);
      if (lineNo > 0) {
        hits.push({ hunkIdx, domId: `diff-${side}-${lineNo}` });
      }
    });
  });
  return hits;
}

export function buildFixPrompt(file: DiffFile, f: Finding): string {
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
