import React, { useEffect, useMemo, useRef, useState } from "react";
import { Check, Lightbulb, Undo2, Wrench, X } from "lucide-react";
import type { DiffFile, DiffLine, Finding } from "@/api/client";
import { HighlightedCode } from "@/components/DiffViewer";
import { SeverityBadge } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import { Dialog, DialogDescription, DialogTitle, SheetContent } from "@/components/ui/dialog";
import { getRemediationGuidance } from "@/lib/remediation";
import { detectLanguage } from "@/lib/syntax";
import { cn } from "@/lib/utils";
import { bySeverity, isDecided, plural } from "@/lib/verdict";

export type Decision = "accepted" | "dismissed" | "resolved";

const PAST: Record<Decision, string> = { accepted: "Accepted", dismissed: "Dismissed", resolved: "Resolved" };
const SWIPE = 96;
const CONTEXT = 2;

/** The lines a finding points at, with a little of what is around them. */
function snippetFor(file: DiffFile | undefined, finding: Finding): Array<{ line: DiffLine; hit: boolean }> {
  const ev = finding.evidence[0];
  if (!file || !ev) return [];
  const no = (l: DiffLine) => (ev.side === "old" ? l.oldLine : l.newLine) ?? 0;
  const hit = (l: DiffLine) => no(l) >= ev.startLine && no(l) <= ev.endLine;
  for (const h of file.hunks) {
    const first = h.lines.findIndex(hit);
    if (first < 0) continue;
    const last = h.lines.findLastIndex(hit);
    // ponytail: long findings show their first 6 lines; the full range is one tap away in the diff.
    const end = Math.min(last, first + 5) + CONTEXT + 1;
    return h.lines.slice(Math.max(0, first - CONTEXT), end).map((line) => ({ line, hit: hit(line) }));
  }
  return [];
}

function CardBody({ finding, file, onShow }: { finding: Finding; file?: DiffFile; onShow: () => void }): React.ReactElement {
  const [fixOpen, setFixOpen] = useState(false);
  const ev = finding.evidence[0];
  const guidance = getRemediationGuidance(finding);
  const lines = useMemo(() => snippetFor(file, finding), [file, finding]);
  const lang = detectLanguage(ev?.path ?? "");
  return (
    <div className="flex flex-col">
      <div className="flex items-center justify-between gap-3 px-4 pt-4">
        <SeverityBadge severity={finding.severity} />
        <span className="text-xs text-ink-subtle">{finding.category}</span>
      </div>
      <p className="px-4 pb-3 pt-1.5 text-[17px] font-medium leading-snug tracking-[-0.01em] text-ink">{finding.message}</p>
      {lines.length > 0 ? (
        <div className="border-y border-line font-mono text-[12.5px] leading-[21px]">
          {lines.map(({ line, hit }, i) => (
            <div
              key={i}
              className={cn(
                "flex",
                line.kind === "add" ? "bg-add-bg" : line.kind === "delete" ? "bg-del-bg" : "bg-code-bg",
                hit && "shadow-[inset_3px_0_0_var(--amber-brand)]",
              )}
            >
              <span className="w-10 shrink-0 select-none pr-2 text-right tabular-nums text-ink-subtle">
                {line.newLine || line.oldLine}
              </span>
              <span className="w-3 shrink-0 select-none text-ink-subtle">
                {line.kind === "add" ? "+" : line.kind === "delete" ? "-" : ""}
              </span>
              <pre className="m-0 min-w-0 flex-1 whitespace-pre-wrap break-words pr-3 font-mono text-ink">
                <HighlightedCode text={line.text} lang={lang} />
              </pre>
            </div>
          ))}
        </div>
      ) : null}
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-2">
        <button
          type="button"
          onClick={onShow}
          data-testid="deck-show"
          className="min-w-0 cursor-pointer truncate py-1.5 text-left font-mono text-xs text-ink-muted underline decoration-line-strong underline-offset-4 hover:text-ink"
        >
          {ev?.path.split("/").pop()}:{ev?.startLine}
        </button>
        {guidance ? (
          <button
            type="button"
            aria-expanded={fixOpen}
            onClick={() => setFixOpen((o) => !o)}
            className="inline-flex cursor-pointer items-center gap-1.5 py-1.5 text-[13px] font-medium text-ink-muted hover:text-ink"
          >
            <Lightbulb className="size-3.5" />
            {fixOpen ? "Hide how to fix" : "How to fix"}
          </button>
        ) : null}
      </div>
      {guidance && fixOpen ? (
        <div className="flex flex-col gap-1.5 border-t border-line bg-surface-inset px-4 py-3">
          <p className="text-[13px] text-ink-muted">{guidance.summary}</p>
          <pre className="m-0 whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-ink">{guidance.safeExample}</pre>
          <p className="text-xs text-ink-subtle">A fixed pattern for this rule, not written for your code.</p>
        </div>
      ) : null}
    </div>
  );
}

interface DeckProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  findings: Finding[];
  files: DiffFile[];
  /** Resolves false when the decision was not saved; the card then comes back. */
  onDecide: (id: string, to: Decision | "open") => Promise<boolean>;
  onShow: (finding: Finding) => void;
  /** What to do once nothing is left to decide. */
  next: { label: string; action: () => void } | null;
}

/** One finding at a time, with its code. Swipe, press a button, or use the arrow keys. */
export function Deck({ open, onOpenChange, findings, files, onDecide, onShow, next }: DeckProps): React.ReactElement {
  const [later, setLater] = useState<string[]>([]);
  const [leaving, setLeaving] = useState<{ id: string; to: Decision | "later" } | null>(null);
  const [history, setHistory] = useState<Array<{ id: string; to: Decision }>>([]);
  const [dx, setDx] = useState(0);
  const [dragging, setDragging] = useState(false);
  const start = useRef<{ x: number; y: number; sideways: boolean } | null>(null);
  const area = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (open) {
      setLater([]);
      setHistory([]);
    }
  }, [open]);

  const queue = useMemo(() => {
    const live = findings.filter((f) => !isDecided(f)).sort(bySeverity);
    return [
      ...live.filter((f) => !later.includes(f.id)),
      ...later.flatMap((id) => live.find((f) => f.id === id) ?? []),
    ];
  }, [findings, later]);
  const top = queue[0];
  const undoable = history.at(-1);

  async function decide(to: Decision) {
    if (!top || leaving) return;
    setLeaving({ id: top.id, to });
    setDx(0);
    const [saved] = await Promise.all([onDecide(top.id, to), new Promise((r) => setTimeout(r, 220))]);
    if (saved) setHistory((h) => [...h, { id: top.id, to }]);
    setLeaving(null);
  }

  function putLater() {
    if (!top || leaving || queue.length < 2) return;
    setLater((l) => [...l.filter((id) => id !== top.id), top.id]);
  }

  async function undo() {
    if (!undoable || leaving) return;
    if (await onDecide(undoable.id, "open")) {
      setHistory((h) => h.slice(0, -1));
      setLater((l) => l.filter((id) => id !== undoable.id));
    }
  }

  function onKeyDown(e: React.KeyboardEvent) {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const act = {
      ArrowRight: () => void decide("accepted"),
      ArrowLeft: () => void decide("dismissed"),
      ArrowUp: () => void decide("resolved"),
      ArrowDown: putLater,
      z: () => void undo(),
    }[e.key];
    if (!act) return;
    e.preventDefault();
    act();
  }

  function release(e: React.PointerEvent) {
    // Measured from the event: a fast flick can end before the last move has rendered.
    const mx = start.current?.sideways ? e.clientX - start.current.x : 0;
    if (Math.abs(mx) >= SWIPE) void decide(mx > 0 ? "accepted" : "dismissed");
    start.current = null;
    setDragging(false);
    setDx(0);
  }

  const decided = findings.length - queue.length;
  const pull = Math.min(1, Math.abs(dx) / SWIPE);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="center"
        data-testid="decide-deck"
        className="overflow-x-clip bg-canvas p-4 pt-5 sm:w-[min(92vw,36rem)] sm:p-6"
        onKeyDown={onKeyDown}
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          area.current?.focus();
        }}
      >
        <div className="flex items-end justify-between gap-4 pb-3 pr-10">
          <div>
            <DialogTitle>{top ? `${queue.length} to decide` : "Nothing left to decide"}</DialogTitle>
            <DialogDescription>
              {top ? "Move the card right to accept it, left to dismiss it." : `${plural(findings.length, "finding")}, every one with a decision.`}
            </DialogDescription>
          </div>
        </div>

        <div className="flex gap-1 pb-4" role="img" aria-label={`${decided} of ${findings.length} decided`}>
          {[...findings]
            .sort((a, b) => Number(isDecided(b)) - Number(isDecided(a)) || bySeverity(a, b))
            .map((f) => (
              <span
                key={f.id}
                className={cn(
                  "h-1.5 flex-1 rounded-full transition-colors duration-200",
                  isDecided(f)
                    ? "bg-[var(--seg-done)]"
                    : f.severity === "error"
                      ? "bg-danger"
                      : f.severity === "warning"
                        ? "bg-amber-brand"
                        : "shadow-[inset_0_0_0_1px_var(--ink-subtle)]",
                )}
              />
            ))}
        </div>

        <div ref={area} tabIndex={-1} className="outline-none" aria-live="polite">
          {top ? (
            <div className="deck mb-5">
              {queue.slice(0, 3).map((f, depth) => {
                const gone = leaving?.id === f.id ? leaving.to : null;
                const isTop = depth === 0;
                const style: React.CSSProperties | undefined = gone
                  ? {
                      transform:
                        gone === "resolved" ? "translateY(-40%) scale(0.9)" : `translateX(${gone === "accepted" ? 120 : -120}%) rotate(${gone === "accepted" ? 9 : -9}deg)`,
                      opacity: 0,
                    }
                  : isTop && dx !== 0
                    ? { transform: `translateX(${dx}px) rotate(${dx / 28}deg)` }
                    : undefined;
                return (
                  <article
                    key={f.id}
                    className="deck-card"
                    data-testid={isTop ? "deck-card" : undefined}
                    data-depth={leaving && !gone ? Math.max(0, depth - 1) : depth}
                    data-drag={isTop && dragging ? "" : undefined}
                    aria-hidden={isTop ? undefined : true}
                    inert={!isTop}
                    style={style}
                    onPointerDown={(e) => {
                      if (!isTop || leaving || e.button !== 0 || (e.target as HTMLElement).closest("button")) return;
                      start.current = { x: e.clientX, y: e.clientY, sideways: false };
                    }}
                    onPointerMove={(e) => {
                      const s = start.current;
                      if (!s || !isTop) return;
                      const mx = e.clientX - s.x;
                      if (!s.sideways) {
                        if (Math.abs(mx) < 8 || Math.abs(mx) < Math.abs(e.clientY - s.y)) return;
                        e.currentTarget.setPointerCapture(e.pointerId);
                        s.sideways = true;
                        setDragging(true);
                      }
                      setDx(mx);
                    }}
                    onPointerUp={release}
                    onPointerCancel={() => {
                      start.current = null;
                      setDragging(false);
                      setDx(0);
                    }}
                  >
                    <CardBody finding={f} file={files.find((x) => x.path === f.evidence[0]?.path)} onShow={() => onShow(f)} />
                    {isTop && dx !== 0 ? (
                      <span
                        aria-hidden="true"
                        style={{ opacity: Math.min(1, pull * 3), transform: `scale(${0.8 + pull * 0.2})` }}
                        className={cn(
                          "absolute -top-4 rounded-lg px-3 py-1.5 text-[15px] font-semibold",
                          dx > 0 ? "left-4 bg-ink text-surface" : "right-4 border border-line-strong bg-surface text-ink",
                        )}
                      >
                        {dx > 0 ? "Accept" : "Dismiss"}
                      </span>
                    ) : null}
                  </article>
                );
              })}
            </div>
          ) : (
            <div className="flex flex-col items-center gap-4 pb-6 pt-4 text-center">
              <img src="/brand/diffotter-mark.svg" alt="" className="size-20 dark:hidden" />
              <img src="/brand/diffotter-mark-dark.svg" alt="" className="hidden size-20 dark:block" />
              {next ? (
                <Button size="lg" onClick={next.action} data-testid="deck-next">
                  {next.label}
                </Button>
              ) : null}
            </div>
          )}
        </div>

        {top ? (
          <div className="grid grid-cols-3 gap-2">
            {(
              [
                ["dismissed", "Dismiss", "Not worth it", X],
                ["resolved", "Resolve", "Already fixed", Wrench],
                ["accepted", "Accept", "Real problem", Check],
              ] as const
            ).map(([to, label, why, Icon]) => (
              <button
                key={to}
                type="button"
                data-testid={`deck-${to}`}
                disabled={Boolean(leaving)}
                onClick={() => void decide(to)}
                className={cn(
                  "flex cursor-pointer flex-col items-center gap-0.5 rounded-xl border px-2 py-2.5 transition-colors duration-150 active:translate-y-px",
                  to === "accepted"
                    ? "border-ink bg-ink text-surface hover:bg-ink-muted"
                    : "border-line-strong bg-surface text-ink hover:bg-surface-hover",
                )}
              >
                <span className="inline-flex items-center gap-1.5 text-[15px] font-semibold">
                  <Icon className="size-4" />
                  {label}
                </span>
                <span className={cn("text-xs", to === "accepted" ? "opacity-80" : "text-ink-subtle")}>{why}</span>
              </button>
            ))}
          </div>
        ) : null}

        <div className="flex min-h-10 items-center justify-between gap-2 pt-2">
          {undoable ? (
            <Button variant="ghost" size="sm" onClick={() => void undo()} data-testid="deck-undo" className="-ml-2 px-2">
              <Undo2 className="size-4" />
              {PAST[undoable.to]}. Undo
            </Button>
          ) : (
            <span className="hidden text-xs text-ink-subtle sm:block">Arrow keys work too: right, left, up. Down puts it last.</span>
          )}
          {queue.length > 1 ? (
            <Button variant="ghost" size="sm" onClick={putLater} data-testid="deck-later" className="-mr-2 ml-auto px-2">
              Decide later
            </Button>
          ) : null}
        </div>
      </SheetContent>
    </Dialog>
  );
}
