import * as React from "react";
import { cn } from "@/lib/utils";

export interface TooltipProps {
  content: React.ReactNode;
  children: React.ReactElement;
  side?: "top" | "bottom" | "left" | "right";
  className?: string;
}

/** Lightweight Riverbed tooltip shown on hover and keyboard focus. */
export function Tooltip({ content, children, side = "top", className }: TooltipProps): React.ReactElement {
  const [open, setOpen] = React.useState(false);
  const id = React.useId();
  const pos =
    side === "bottom"
      ? "left-1/2 top-full mt-1.5 -translate-x-1/2"
      : side === "left"
        ? "right-full top-1/2 mr-1.5 -translate-y-1/2"
        : side === "right"
          ? "left-full top-1/2 ml-1.5 -translate-y-1/2"
          : "left-1/2 bottom-full mb-1.5 -translate-x-1/2";
  return (
    <span
      className={cn("relative inline-flex items-center", className)}
      onMouseEnter={() => setOpen(true)}
      onMouseLeave={() => setOpen(false)}
      onFocus={(e) => {
        if ((e.target as HTMLElement)?.matches?.(":focus-visible")) setOpen(true);
      }}
      onBlur={() => setOpen(false)}
      onPointerDown={() => setOpen(false)}
      onClick={() => setOpen(false)}
      aria-describedby={open ? id : undefined}
    >
      {children}
      {open && content ? (
        <span
          id={id}
          role="tooltip"
          className={cn(
            "pointer-events-none absolute z-50 w-max max-w-64 rounded-md bg-ink px-2 py-1 text-[11px] font-medium leading-snug text-surface shadow-[var(--shadow-pop)]",
            pos,
          )}
        >
          {content}
        </span>
      ) : null}
    </span>
  );
}
