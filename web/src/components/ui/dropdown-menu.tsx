import * as React from "react";
import { cn } from "@/lib/utils";

export interface DropdownMenuItem {
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  destructive?: boolean;
  hint?: string;
  testId?: string;
}

export interface DropdownMenuProps {
  trigger: React.ReactElement;
  items: DropdownMenuItem[];
  align?: "left" | "right";
  className?: string;
}

/** Keyboard-navigable Riverbed dropdown menu. */
export function DropdownMenu({ trigger, items, align = "right", className }: DropdownMenuProps): React.ReactElement {
  const [open, setOpen] = React.useState(false);
  const [active, setActive] = React.useState(0);
  const rootRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    if (!open) return;
    function onDown(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    }
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") {
        setOpen(false);
      } else if (e.key === "ArrowDown") {
        e.preventDefault();
        setActive((i) => (i + 1) % Math.max(1, items.length));
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        setActive((i) => (i - 1 + Math.max(1, items.length)) % Math.max(1, items.length));
      } else if (e.key === "Enter" && items[active] && !items[active].disabled) {
        e.preventDefault();
        items[active].onSelect();
        setOpen(false);
      }
    }
    document.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [open, active, items]);

  return (
    <div ref={rootRef} className={cn("relative inline-flex", className)}>
      {React.cloneElement(trigger as React.ReactElement<React.HTMLAttributes<HTMLElement>>, {
        "aria-haspopup": "menu",
        "aria-expanded": open,
        onClick: (e: React.MouseEvent<HTMLElement>) => {
          (trigger.props as { onClick?: (e: React.MouseEvent<HTMLElement>) => void }).onClick?.(e);
          setActive(0);
          setOpen((o) => !o);
        },
      })}
      {open ? (
        <div
          role="menu"
          style={{ boxShadow: "var(--shadow-pop)" }}
          className={cn(
            "absolute top-full z-50 mt-1.5 min-w-48 rounded-[10px] border border-line-strong bg-surface p-1",
            align === "right" ? "right-0" : "left-0",
          )}
        >
          {items.map((item, idx) => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              disabled={item.disabled}
              data-testid={item.testId}
              onMouseEnter={() => setActive(idx)}
              onClick={() => {
                if (item.disabled) return;
                item.onSelect();
                setOpen(false);
              }}
              className={cn(
                "flex w-full cursor-pointer items-center justify-between gap-3 rounded-[7px] px-2.5 py-1.5 text-left text-[13px] transition-colors",
                active === idx ? "bg-surface-hover" : "bg-transparent",
                item.destructive ? "text-danger" : "text-ink",
                item.disabled && "pointer-events-none opacity-45",
              )}
            >
              <span>{item.label}</span>
              {item.hint ? <span className="font-mono text-[11px] text-ink-subtle">{item.hint}</span> : null}
            </button>
          ))}
        </div>
      ) : null}
    </div>
  );
}
