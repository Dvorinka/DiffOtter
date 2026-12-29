import * as React from "react";
import { createPortal } from "react-dom";
import { cn } from "@/lib/utils";

export interface TooltipProps {
  content: React.ReactNode;
  children: React.ReactElement;
  side?: "top" | "bottom" | "left" | "right";
  className?: string;
  /** Render in a body portal so clipped/scroll panels never cut the tooltip. */
  portal?: boolean;
}

/** Lightweight Riverbed tooltip shown on hover and keyboard focus. */
export function Tooltip({ content, children, side = "top", className, portal = false }: TooltipProps): React.ReactElement {
  const [open, setOpen] = React.useState(false);
  const [coords, setCoords] = React.useState<React.CSSProperties | null>(null);
  const wrapRef = React.useRef<HTMLSpanElement>(null);
  const id = React.useId();

  const show = React.useCallback(() => setOpen(true), []);

  React.useEffect(() => {
    if (!portal || !open) {
      setCoords(null);
      return;
    }
    const rect = wrapRef.current?.getBoundingClientRect();
    if (!rect) return;
    const gap = 8;
    if (side === "right") {
      setCoords({ position: "fixed", left: rect.right + gap, top: rect.top + rect.height / 2, transform: "translateY(-50%)" });
    } else if (side === "left") {
      setCoords({ position: "fixed", left: rect.left - gap, top: rect.top + rect.height / 2, transform: "translate(-100%, -50%)" });
    } else if (side === "bottom") {
      setCoords({ position: "fixed", left: rect.left + rect.width / 2, top: rect.bottom + gap, transform: "translateX(-50%)" });
    } else {
      setCoords({ position: "fixed", left: rect.left + rect.width / 2, top: rect.top - gap, transform: "translate(-50%, -100%)" });
    }
    function onScroll() {
      setOpen(false);
    }
    window.addEventListener("scroll", onScroll, true);
    return () => window.removeEventListener("scroll", onScroll, true);
  }, [open, portal, side]);

  const pos = portal
    ? ""
    : side === "bottom"
      ? "left-1/2 top-full mt-1.5 -translate-x-1/2"
      : side === "left"
        ? "right-full top-1/2 mr-1.5 -translate-y-1/2"
        : side === "right"
          ? "left-full top-1/2 ml-1.5 -translate-y-1/2"
          : "left-1/2 bottom-full mb-1.5 -translate-x-1/2";

  const tip = open && content ? (
    <span
      id={id}
      role="tooltip"
      style={portal ? coords ?? undefined : undefined}
      className={cn(
        "pointer-events-none z-[80] w-max max-w-72 rounded-md bg-ink px-2 py-1 text-[11.5px] font-medium leading-snug text-surface shadow-[var(--shadow-pop)]",
        !portal && "absolute",
        !portal && pos,
      )}
    >
      {content}
    </span>
  ) : null;

  return (
    <span
      ref={wrapRef}
      className={cn("relative inline-flex items-center", className)}
      onMouseEnter={show}
      onMouseLeave={() => setOpen(false)}
      onFocus={(e) => {
        if ((e.target as HTMLElement)?.matches?.(":focus-visible")) show();
      }}
      onBlur={() => setOpen(false)}
      onPointerDown={() => setOpen(false)}
      onClick={() => setOpen(false)}
      aria-describedby={open ? id : undefined}
    >
      {children}
      {!portal ? tip : null}
      {portal && tip ? createPortal(tip, document.body) : null}
    </span>
  );
}
