import * as React from "react";
import { createPortal } from "react-dom";
import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function isoDate(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

function parseIsoDate(value: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!m) return null;
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  return Number.isNaN(d.getTime()) ? null : d;
}

function formatDisplayDate(value: string): string | null {
  const d = parseIsoDate(value);
  if (!d) return null;
  return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

function buildMonthGrid(year: number, month: number): Date[] {
  const first = new Date(year, month, 1);
  const start = new Date(year, month, 1 - first.getDay());
  const days: Date[] = [];
  for (let i = 0; i < 42; i++) {
    days.push(new Date(start.getFullYear(), start.getMonth(), start.getDate() + i));
  }
  return days;
}

type DateFieldProps = {
  value?: string;
  defaultValue?: string;
  onChange?: (value: string) => void;
  className?: string;
  placeholder?: string;
  disabled?: boolean;
  min?: string;
  max?: string;
  id?: string;
  "aria-label"?: string;
  "data-testid"?: string;
};

/**
 * Custom date picker. Renders a button trigger and a portal calendar so the
 * app never falls back to the browser date input.
 */
export function DateField({
  value,
  defaultValue,
  onChange,
  className,
  placeholder = "Pick a date",
  disabled,
  min,
  max,
  id,
  "aria-label": ariaLabel,
  "data-testid": testId,
}: DateFieldProps) {
  const [internal, setInternal] = React.useState(defaultValue ?? "");
  const controlled = value !== undefined;
  const current = controlled ? value : internal;
  const parsed = parseIsoDate(current);
  const [open, setOpen] = React.useState(false);
  const [viewYear, setViewYear] = React.useState(() => (parsed ?? new Date()).getFullYear());
  const [viewMonth, setViewMonth] = React.useState(() => (parsed ?? new Date()).getMonth());
  const [menuStyle, setMenuStyle] = React.useState<React.CSSProperties>({});
  const triggerRef = React.useRef<HTMLButtonElement>(null);
  const menuRef = React.useRef<HTMLDivElement>(null);
  const menuId = React.useId();
  const todayIso = isoDate(new Date());
  const display = formatDisplayDate(current);

  React.useEffect(() => {
    if (!open) return;
    const base = parseIsoDate(current) ?? new Date();
    setViewYear(base.getFullYear());
    setViewMonth(base.getMonth());
    const update = () => {
      const el = triggerRef.current;
      if (!el) return;
      const r = el.getBoundingClientRect();
      const width = Math.min(292, window.innerWidth - 16);
      const spaceBelow = window.innerHeight - r.bottom - 12;
      const openAbove = spaceBelow < 300 && r.top > spaceBelow;
      setMenuStyle({
        left: Math.max(8, Math.min(r.left, window.innerWidth - width - 8)),
        top: openAbove ? Math.max(8, r.top - 318) : r.bottom + 6,
        width,
      });
    };
    update();
    const onPointer = (e: PointerEvent) => {
      const t = e.target as Node;
      if (triggerRef.current?.contains(t) || menuRef.current?.contains(t)) return;
      setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    window.addEventListener("pointerdown", onPointer, true);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
      window.removeEventListener("pointerdown", onPointer, true);
      window.removeEventListener("keydown", onKey);
    };
  }, [open, current]);

  const choose = (next: string) => {
    if (!controlled) setInternal(next);
    setOpen(false);
    onChange?.(next);
    triggerRef.current?.focus();
  };

  const days = buildMonthGrid(viewYear, viewMonth);
  const monthLabel = new Date(viewYear, viewMonth, 1).toLocaleDateString(undefined, {
    month: "long",
    year: "numeric",
  });
  const blocked = (iso: string) => Boolean((min && iso < min) || (max && iso > max));

  return (
    <span className="relative inline-flex w-full max-w-full">
      <button
        type="button"
        ref={triggerRef}
        id={id}
        className={cn(
          "flex h-9 w-full min-w-0 items-center justify-between gap-2 rounded-lg border border-line-strong bg-surface px-3 py-1.5 text-sm text-ink transition-colors max-sm:h-11 max-sm:text-base",
          "focus-visible:border-ink focus-visible:outline-offset-0 disabled:opacity-50",
          className,
        )}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={menuId}
        aria-label={ariaLabel}
        disabled={disabled}
        data-testid={testId}
        onClick={() => setOpen((v) => !v)}
      >
        <span className={cn("truncate", !display && "text-ink-subtle")}>{display ?? placeholder}</span>
        <CalendarDays className="size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            id={menuId}
            role="dialog"
            aria-label="Choose date"
            className="fixed z-[120] rounded-[14px] border border-line-strong bg-surface-elevated p-3 text-ink shadow-[var(--shadow-pop)]"
            style={menuStyle}
          >
            <div className="mb-2 flex items-center justify-between gap-2">
              <button
                type="button"
                className="grid size-7 place-items-center rounded-md text-ink-muted hover:bg-surface-hover hover:text-ink"
                aria-label="Previous month"
                onClick={() => {
                  const d = new Date(viewYear, viewMonth - 1, 1);
                  setViewYear(d.getFullYear());
                  setViewMonth(d.getMonth());
                }}
              >
                <ChevronLeft className="size-4" aria-hidden="true" />
              </button>
              <span className="text-[13px] font-semibold">{monthLabel}</span>
              <button
                type="button"
                className="grid size-7 place-items-center rounded-md text-ink-muted hover:bg-surface-hover hover:text-ink"
                aria-label="Next month"
                onClick={() => {
                  const d = new Date(viewYear, viewMonth + 1, 1);
                  setViewYear(d.getFullYear());
                  setViewMonth(d.getMonth());
                }}
              >
                <ChevronRight className="size-4" aria-hidden="true" />
              </button>
            </div>
            <div className="mb-1 grid grid-cols-7 gap-0.5 text-center text-[10.5px] font-medium uppercase tracking-wide text-ink-subtle" aria-hidden="true">
              {["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"].map((d) => (
                <span key={d}>{d}</span>
              ))}
            </div>
            <div className="grid grid-cols-7 gap-0.5" role="grid">
              {days.map((d) => {
                const iso = isoDate(d);
                const selected = iso === current;
                const outside = d.getMonth() !== viewMonth;
                const today = iso === todayIso;
                const isBlocked = blocked(iso);
                return (
                  <button
                    key={iso}
                    type="button"
                    role="gridcell"
                    aria-selected={selected}
                    aria-disabled={isBlocked || undefined}
                    disabled={isBlocked}
                    className={cn(
                      "h-8 rounded-md text-xs font-medium tabular-nums text-ink transition-colors hover:bg-surface-hover disabled:cursor-not-allowed disabled:opacity-30",
                      outside && "text-ink-subtle opacity-60",
                      today && !selected && "ring-1 ring-inset ring-line-strong",
                      selected && "bg-ink text-canvas hover:bg-ink",
                    )}
                    onClick={() => choose(iso)}
                  >
                    {d.getDate()}
                  </button>
                );
              })}
            </div>
            <div className="mt-2 flex items-center justify-between border-t border-line pt-2">
              <button
                type="button"
                className="text-xs font-medium text-ink-muted underline underline-offset-2 hover:text-ink disabled:opacity-40"
                disabled={blocked(todayIso)}
                onClick={() => choose(todayIso)}
              >
                Today
              </button>
              <button
                type="button"
                className="text-xs font-medium text-ink-muted underline underline-offset-2 hover:text-ink"
                onClick={() => choose("")}
              >
                Clear
              </button>
            </div>
          </div>,
          document.body,
        )}
    </span>
  );
}
