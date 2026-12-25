import React, { useLayoutEffect, useMemo, useRef, useState } from "react";
import { Check } from "lucide-react";
import type { DiffFile, Finding } from "@/api/client";
import { asSentence, cn } from "@/lib/utils";
import { bySeverity, isDecided, plural } from "@/lib/verdict";

const GAP = 3;
const MIN_SEG = 14;
const PATCH_ROOM = 26;

export function PatchGlyph(): React.ReactElement {
  return (
    <svg viewBox="0 0 20 12" width="13" height="8" fill="currentColor" aria-hidden="true">
      <path d="M1 4.5h6v3H1zM12 4.5h2.5V2h3v2.5H20v3h-2.5V10h-3V7.5H12z" />
    </svg>
  );
}

/** Severity while a decision is open, ink once accepted as real, hollow once it is out of the way. */
export function patchTone(findings: Finding[]): string {
  const live = findings.filter((f) => !isDecided(f)).sort(bySeverity);
  if (live[0]) return `patch-${live[0].severity}`;
  return findings.some((f) => f.disposition === "accepted") ? "patch-accepted" : "patch-settled";
}

/** Shares `total` by weight while keeping every part at least its own minimum wide. */
function shareWidth(weights: number[], total: number, mins: number[]): number[] {
  const pinned = new Set<number>();
  for (;;) {
    const room = total - [...pinned].reduce((s, i) => s + (mins[i] ?? 0), 0);
    const sum = weights.reduce((s, w, i) => (pinned.has(i) ? s : s + w), 0);
    const small = weights.findIndex((w, i) => !pinned.has(i) && (w / sum) * room < (mins[i] ?? 0));
    if (small < 0) return weights.map((w, i) => (pinned.has(i) ? (mins[i] ?? 0) : (w / sum) * room));
    pinned.add(small);
  }
}

const nameOf = (path: string) => path.split("/").pop() ?? path;
/** Room a file name needs inside its segment, in the 11.5px mono the label uses. */
const labelRoom = (path: string) => nameOf(path).length * 7 + 18;

const weigh = (f: DiffFile) => Math.sqrt(f.added + f.deleted + 6);

/** Where in the file's changed lines a finding sits, 0 to 1. */
function depthOf(file: DiffFile, finding: Finding): number {
  const ev = finding.evidence[0];
  const lines = file.hunks.flatMap((h) => h.lines);
  const at = lines.findIndex((l) => (ev?.side === "old" ? l.oldLine : l.newLine) === ev?.startLine);
  return at < 0 ? 0.5 : (at + 0.5) / lines.length;
}

export interface CurrentProps {
  files: DiffFile[];
  findings: Finding[];
  reviewed?: Map<string, boolean>;
  /** path to reason */
  skipped?: Map<string, string>;
  changedSince?: Set<string>;
  selectedPath?: string;
  selectedFindingId?: string | null;
  onSelectFile: (path: string) => void;
  onSelectFinding: (finding: Finding) => void;
  /** Choosing something leaves the page, so arrow keys only move focus. */
  leaves?: boolean;
}

/** The whole patch as one river: a segment per file, a patch per finding. */
export function Current({
  files,
  findings,
  reviewed,
  skipped,
  changedSince,
  selectedPath,
  selectedFindingId,
  onSelectFile,
  onSelectFinding,
  leaves = false,
}: CurrentProps): React.ReactElement {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [tip, setTip] = useState<number | null>(null);
  const [hoverX, setHoverX] = useState<number | null>(null);
  const [scrub, setScrub] = useState<{ x: number; mark?: Finding; seg: number } | null>(null);
  const drag = useRef<{ x: number; moved: boolean } | null>(null);

  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    setWidth(el.clientWidth);
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const needed = files.length * (MIN_SEG + GAP);
  const scrolls = width > 0 && needed > width;
  const inner = Math.max(width, needed);

  const segs = useMemo(() => {
    const total = inner - GAP * (files.length - 1);
    // On a narrow river the selected file widens until its name can be read.
    const lens = (f: DiffFile) =>
      width > 0 && width < 640 && f.path === selectedPath ? Math.min(labelRoom(f.path), total * 0.5) : MIN_SEG;
    const widths = shareWidth(files.map(weigh), total, files.map((f) => Math.min(lens(f), total / files.length + 200)));
    let x = 0;
    return files.map((file, i) => {
      const w = widths[i] ?? MIN_SEG;
      const seg = { file, x, w };
      x += w + GAP;
      return seg;
    });
  }, [files, inner, width, selectedPath]);

  const marks = useMemo(() => {
    const placed = findings
      .flatMap((finding) => {
        const i = segs.findIndex((s) => s.file.path === finding.evidence[0]?.path);
        const seg = segs[i];
        if (!seg) return [];
        const x = seg.x + Math.min(Math.max(seg.w * depthOf(seg.file, finding), 11), Math.max(seg.w - 11, seg.w / 2));
        return [{ finding, x: Math.min(Math.max(x, 11), inner - 11), i }];
      })
      .sort((a, b) => a.x - b.x);
    const groups: Array<{ x: number; i: number; findings: Finding[] }> = [];
    for (const p of placed) {
      const last = groups.at(-1);
      if (last && p.x - last.x < PATCH_ROOM) last.findings.push(p.finding);
      else groups.push({ x: p.x, i: p.i, findings: [p.finding] });
    }
    return groups;
  }, [findings, segs, inner]);

  const selectedIdx = Math.max(0, files.findIndex((f) => f.path === selectedPath));

  function onKeyDown(e: React.KeyboardEvent, i: number) {
    const next = e.key === "ArrowRight" ? i + 1 : e.key === "ArrowLeft" ? i - 1 : -1;
    const file = files[next];
    if (!file) return;
    e.preventDefault();
    if (!leaves) onSelectFile(file.path);
    box.current?.querySelectorAll<HTMLElement>(".seg-bar")[next]?.focus();
  }

  /** What is under a finger at x: a finding if one is close, otherwise the file. */
  function under(clientX: number) {
    const x = clientX - (box.current?.getBoundingClientRect().left ?? 0);
    const near = marks.reduce<(typeof marks)[number] | undefined>(
      (best, m) => (Math.abs(m.x - x) < Math.min(12, best ? Math.abs(best.x - x) : 12) ? m : best),
      undefined,
    );
    const seg = Math.max(0, segs.findLastIndex((s) => s.x <= x));
    return { x: Math.min(Math.max(x, 0), inner), mark: near?.findings[0], seg };
  }

  // Touch only. A mouse has hover and exact clicks already.
  const scrubbing = scrolls
    ? {}
    : {
        onPointerDown: (e: React.PointerEvent) => {
          if (e.pointerType !== "mouse") drag.current = { x: e.clientX, moved: false };
        },
        onPointerMove: (e: React.PointerEvent) => {
          const d = drag.current;
          if (!d) return;
          if (!d.moved && Math.abs(e.clientX - d.x) < 8) return;
          if (!d.moved) e.currentTarget.setPointerCapture(e.pointerId);
          d.moved = true;
          setScrub(under(e.clientX));
        },
        onPointerUp: (e: React.PointerEvent) => {
          if (drag.current?.moved) {
            const at = under(e.clientX);
            const file = files[at.seg];
            if (at.mark) onSelectFinding(at.mark);
            else if (file) onSelectFile(file.path);
          }
          drag.current = null;
          setScrub(null);
        },
        onPointerCancel: () => {
          drag.current = null;
          setScrub(null);
        },
      };

  const tipSeg = scrub ? segs[scrub.seg] : tip === null ? undefined : segs[tip];

  function statusOf(file: DiffFile): string {
    if (skipped?.has(file.path)) return `Not checked. ${asSentence(skipped.get(file.path))}`;
    if (file.binary) return "Binary, not checked";
    if (changedSince?.has(file.path)) return "Changed since you last read it";
    if (!reviewed) return `${file.added} added, ${file.deleted} removed`;
    return reviewed.get(file.path) ? "Read" : "Not read yet";
  }

  return (
    <div ref={box} className={cn("relative min-w-0", scrolls && "overflow-x-auto")}>
      <div
        className={cn("current", !scrolls && "current-scrub")}
        {...scrubbing}
        onMouseMove={
          scrolls
            ? undefined
            : (e) => {
                const rect = box.current?.getBoundingClientRect();
                if (!rect) return;
                const x = e.clientX - rect.left;
                setHoverX(x >= 0 && x <= rect.width ? x : null);
              }
        }
        onMouseLeave={scrolls ? undefined : () => setHoverX(null)}
        role="group"
        aria-label={`The patch: ${plural(files.length, "file")}, ${plural(findings.length, "finding")}. Arrow keys move between files.`}
        style={scrolls ? { width: inner } : undefined}
      >
        {segs.map(({ file, w }, i) => {
          const skip = file.binary || skipped?.has(file.path);
          const done = !skip && reviewed?.get(file.path);
          return (
            <div
              key={file.path}
              className={cn("seg", skip ? "seg-skip" : done && "seg-done", file.path === selectedPath && "seg-sel")}
              style={{ flex: width ? `0 0 ${w}px` : undefined, "--i": Math.min(i, 14) } as React.CSSProperties}
            >
              <button
                type="button"
                className="seg-bar w-full"
                tabIndex={i === selectedIdx ? 0 : -1}
                aria-current={file.path === selectedPath ? "true" : undefined}
                aria-label={`${file.path}. ${statusOf(file)}.`}
                onClick={() => onSelectFile(file.path)}
                onKeyDown={(e) => onKeyDown(e, i)}
                onPointerEnter={(e) => e.pointerType === "mouse" && setTip(i)}
                onPointerLeave={() => setTip(null)}
                onFocus={(e) => e.currentTarget.matches(":focus-visible") && setTip(i)}
                onBlur={() => setTip(null)}
              >
                {!skip && (w >= labelRoom(file.path) - 4 || w > 110) ? <span className="seg-label">{nameOf(file.path)}</span> : null}
              </button>
              {changedSince?.has(file.path) ? <span className="seg-new" /> : null}
            </div>
          );
        })}

        {marks.map((m) => {
          const at = m.findings.findIndex((f) => f.id === selectedFindingId);
          const worst = [...m.findings].sort(bySeverity)[0];
          const label =
            m.findings.length === 1
              ? `${worst?.severity} on line ${worst?.evidence[0]?.startLine}: ${worst?.message}`
              : `${m.findings.length} findings here. Click again for the next one.`;
          return (
            <button
              key={m.findings[0]?.id}
              type="button"
              tabIndex={-1}
              data-testid={`minimap-tick-${m.findings[0]?.id}`}
              title={label}
              aria-label={label}
              className={cn("patch", patchTone(m.findings), (at >= 0 || (scrub?.mark && m.findings.includes(scrub.mark))) && "patch-on")}
              style={{ left: m.x, "--i": Math.min(m.i, 14) } as React.CSSProperties}
              onClick={() => {
                const next = m.findings[(at + 1) % m.findings.length];
                if (next) onSelectFinding(next);
              }}
            >
              <PatchGlyph />
              {m.findings.length > 1 ? m.findings.length : null}
            </button>
          );
        })}
      </div>

      {hoverX !== null && !scrub ? <span className="river-cursor" style={{ left: hoverX }} aria-hidden="true" /> : null}
      {scrub ? <span className="scrub-line" style={{ left: scrub.x }} aria-hidden="true" /> : null}

      {tipSeg && !scrolls ? (
        <div
          className="seg-tip"
          aria-hidden="true"
          style={tipSeg.x > inner / 2 ? { right: inner - tipSeg.x - tipSeg.w } : { left: tipSeg.x }}
        >
          <div className="font-mono text-[11.5px] break-all">{tipSeg.file.path}</div>
          <div className="opacity-75">{scrub?.mark ? scrub.mark.message : statusOf(tipSeg.file)}</div>
        </div>
      ) : null}
    </div>
  );
}

/** The same river running down the page, for a thumb: one stretch per file, as tall as its change. */
function clusterByDepth(file: DiffFile, findings: Finding[]): Array<{ depth: number; findings: Finding[] }> {
  const placed = findings
    .map((finding) => ({ finding, depth: depthOf(file, finding) }))
    .sort((a, b) => a.depth - b.depth || a.finding.id.localeCompare(b.finding.id));
  const groups: Array<{ depth: number; maxDepth: number; findings: Finding[]; total: number }> = [];
  for (const item of placed) {
    const last = groups.at(-1);
    if (last && item.depth - last.maxDepth < 0.14) {
      last.findings.push(item.finding);
      last.maxDepth = item.depth;
      last.total += item.depth;
      last.depth = last.total / last.findings.length;
    } else {
      groups.push({ depth: item.depth, maxDepth: item.depth, findings: [item.finding], total: item.depth });
    }
  }
  return groups.map((g) => ({ depth: g.depth, findings: g.findings }));
}

export function RiverBank({
  files,
  findings,
  reviewed,
  skipped,
  changedSince,
  selectedPath,
  onSelectFile,
  onToggleRead,
}: {
  files: DiffFile[];
  findings: Finding[];
  reviewed: Map<string, boolean>;
  skipped: Map<string, string>;
  changedSince: Set<string>;
  selectedPath?: string;
  onSelectFile: (path: string) => void;
  onToggleRead?: (path: string) => void;
}): React.ReactElement {
  const heaviest = Math.max(...files.map(weigh));
  return (
    <ul className="min-h-0 overflow-y-auto py-2">
      {files.map((file) => {
        const skip = file.binary || skipped.has(file.path);
        const done = Boolean(reviewed.get(file.path));
        const mine = findings.filter((f) => f.evidence[0]?.path === file.path);
        const live = mine.filter((f) => !isDecided(f)).length;
        const slash = file.path.lastIndexOf("/");
        return (
          <li
            key={file.path}
            className={cn("flex items-stretch gap-3 pl-4 pr-2", file.path === selectedPath && "bg-surface-hover")}
            style={{ minHeight: 60 + Math.round((weigh(file) / heaviest) * 44) }}
          >
            <span
              className={cn("bank", skip ? "bank-skip" : done && "bank-done", file.path === selectedPath && "bank-sel")}
              aria-hidden="true"
            >
              <span className="bank-bar" />
              {clusterByDepth(file, mine).map((group, gi) => (
                <span
                  key={group.findings[0]?.id ?? gi}
                  data-testid={`riverbank-cluster-${file.path}-${gi}`}
                  className={cn("patch", patchTone(group.findings))}
                  style={{ top: `${15 + group.depth * 70}%` }}
                >
                  <PatchGlyph />
                  {group.findings.length > 1 ? group.findings.length : null}
                </span>
              ))}
            </span>
            <button
              type="button"
              onClick={() => onSelectFile(file.path)}
              aria-current={file.path === selectedPath ? "true" : undefined}
              className="flex min-w-0 flex-1 cursor-pointer flex-col justify-center py-2 text-left"
            >
              <span className={cn("truncate text-[15px] font-medium", done ? "text-ink-subtle" : "text-ink")}>{nameOf(file.path)}</span>
              {slash > 0 ? <span className="truncate text-xs text-ink-subtle">{file.path.slice(0, slash)}</span> : null}
              <span className="text-[13px] text-ink-muted">
                {skip
                  ? "Not checked"
                  : `${file.added} added, ${file.deleted} removed${live > 0 ? `, ${plural(live, "finding")}` : ""}`}
              </span>
              {changedSince.has(file.path) ? <span className="text-[13px] text-amber-ink">Changed since you read it</span> : null}
            </button>
            {file.binary || !onToggleRead ? null : (
              <button
                type="button"
                aria-pressed={done}
                aria-label={`${file.path} is read`}
                onClick={() => onToggleRead(file.path)}
                className="flex w-14 shrink-0 cursor-pointer items-center justify-center"
              >
                <span
                  className={cn(
                    "flex size-7 items-center justify-center rounded-full border-[1.5px] transition-colors duration-150",
                    done ? "border-ink bg-ink text-surface" : "border-line-strong text-transparent",
                  )}
                >
                  <Check className="size-4" />
                </span>
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** Only explains marks that are actually on screen. */
export function CurrentLegend({
  unread,
  read,
  skipped,
  changed,
}: {
  unread?: boolean;
  read?: boolean;
  skipped?: boolean;
  changed?: boolean;
}): React.ReactElement {
  const swatch = "inline-block h-2 w-[18px] rounded-[2px]";
  return (
    <div className="flex flex-wrap gap-x-3.5 gap-y-1 text-xs text-ink-subtle">
      {unread ? (
        <span className="inline-flex items-center gap-1.5">
          <span className={cn(swatch, "shadow-[inset_0_0_0_1.5px_var(--ink-subtle)]")} />
          To read
        </span>
      ) : null}
      {read ? (
        <span className="inline-flex items-center gap-1.5">
          <span className={cn(swatch, "bg-[var(--seg-done)]")} />
          Read
        </span>
      ) : null}
      {skipped ? (
        <span className="inline-flex items-center gap-1.5">
          <span className={cn(swatch, "hatched")} />
          Not checked
        </span>
      ) : null}
      {changed ? (
        <span className="inline-flex items-center gap-1.5">
          <span className="inline-block size-[7px] rounded-full bg-amber-brand" />
          Changed since you read it
        </span>
      ) : null}
    </div>
  );
}

/** The river at list size. A picture, not a control. */
export function MiniCurrent({
  files,
  findings,
  reviewed,
  className,
}: {
  files: DiffFile[];
  findings: Finding[];
  reviewed?: Set<string>;
  className?: string;
}): React.ReactElement {
  return (
    <span
      className={cn("mini-current", className)}
      role="img"
      aria-label={`${plural(files.length, "file")}, ${plural(findings.length, "finding")}, ${reviewed?.size ?? 0} read`}
    >
      {files.map((f) => {
        const worst = findings.filter((x) => x.evidence[0]?.path === f.path && !isDecided(x)).sort(bySeverity)[0];
        return (
          <span
            key={f.path}
            style={{ flex: `${weigh(f)} 1 0` }}
            className={
              f.binary
                ? "mini-skip"
                : worst && worst.severity !== "info"
                  ? `mini-${worst.severity}`
                  : reviewed?.has(f.path)
                    ? "mini-done"
                    : undefined
            }
          />
        );
      })}
    </span>
  );
}
