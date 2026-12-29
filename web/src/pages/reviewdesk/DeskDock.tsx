import React from "react";
import { createPortal } from "react-dom";
import { List } from "lucide-react";
import type { Finding } from "@/api/client";
import { PatchGlyph } from "@/components/Current";
import { cn } from "@/lib/utils";
import { bySeverity, plural } from "@/lib/verdict";

export interface DeskDockStep {
  label: string;
  hint?: string;
  testId?: string;
  busy?: boolean;
  action: () => void;
}

export interface DeskDockProps {
  dockSlot: HTMLElement | null;
  diffFilesLength: number;
  fileAt: number;
  step: DeskDockStep;
  open: Finding[];
  canReview: boolean;
  triageActive?: boolean;
  onOpenFiles: () => void;
  onOpenEvidence: () => void;
  onOpenDeck: () => void;
}

export function DeskDock({
  dockSlot,
  diffFilesLength,
  fileAt,
  step,
  open,
  canReview,
  triageActive = true,
  onOpenFiles,
  onOpenEvidence,
  onOpenDeck,
}: DeskDockProps): React.ReactPortal | null {
  if (!dockSlot) return null;
  return createPortal(
    <div className="flex items-stretch gap-2 border-t border-line bg-surface px-3 pb-[max(0.5rem,env(safe-area-inset-bottom))] pt-2" data-testid="desk-dock">
      <button
        type="button"
        data-testid="dock-files"
        disabled={diffFilesLength === 0}
        onClick={onOpenFiles}
        className="flex h-13 w-[68px] shrink-0 cursor-pointer flex-col items-center justify-center gap-1 rounded-xl text-xs font-medium text-ink-muted active:bg-surface-hover disabled:opacity-40"
      >
        <span className="flex h-4 items-center gap-1.5 text-[13px] font-semibold tabular-nums text-ink">
          <List className="size-4" />
          {fileAt + 1}/{diffFilesLength}
        </span>
        Files
      </button>
      <button
        type="button"
        data-testid={step.testId ?? "dock-step"}
        disabled={step.busy}
        onClick={step.action}
        className="press-scale flex h-13 min-w-0 flex-1 cursor-pointer flex-col items-center justify-center rounded-xl bg-ink px-3 text-surface disabled:opacity-50"
      >
        <span className="text-[15px] font-semibold leading-tight">{step.label}</span>
        {step.hint ? <span className="max-w-full truncate text-xs opacity-75">{step.hint}</span> : null}
      </button>
      <button
        type="button"
        data-testid="dock-decide"
        aria-label={open.length > 0 && triageActive && canReview ? `Decide ${plural(open.length, "finding")}` : "Findings and run"}
        onClick={() => (open.length > 0 && triageActive && canReview ? onOpenDeck() : onOpenEvidence())}
        className="flex h-13 w-[68px] shrink-0 cursor-pointer flex-col items-center justify-center gap-1 rounded-xl text-xs font-medium text-ink-muted active:bg-surface-hover"
      >
        <span className={cn("patch !h-4", open[0] ? `patch-${[...open].sort(bySeverity)[0]?.severity}` : "patch-settled")}>
          <PatchGlyph />
          {open.length > 0 ? <span className="text-[11px]">{open.length}</span> : null}
        </span>
        {open.length > 0 && triageActive ? "Decide" : "Findings"}
      </button>
    </div>,
    dockSlot,
  );
}
