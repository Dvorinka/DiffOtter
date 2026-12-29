import * as React from "react";
import { createPortal } from "react-dom";
import { Check, ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => (
    <input
      ref={ref}
      className={cn(
        "flex h-9 w-full min-w-0 rounded-[10px] border border-line-strong bg-surface/70 px-3 py-1.5 text-sm max-sm:h-11 max-sm:text-base text-ink placeholder:text-ink-subtle transition-[border-color,background-color,box-shadow] duration-150 hover:bg-surface",
        "focus-visible:outline-offset-0 focus-visible:border-ink disabled:opacity-50",
        className,
      )}
      {...props}
    />
  ),
);
Input.displayName = "Input";

export function Label({ className, ...props }: React.LabelHTMLAttributes<HTMLLabelElement>) {
  return <label className={cn("text-[13px] font-medium text-ink", className)} {...props} />;
}

export const Textarea = React.forwardRef<
  HTMLTextAreaElement,
  React.TextareaHTMLAttributes<HTMLTextAreaElement>
>(({ className, ...props }, ref) => (
  <textarea
    ref={ref}
    className={cn(
      "flex min-h-20 w-full rounded-[10px] border border-line-strong bg-surface/70 px-3 py-2 text-sm max-sm:text-base text-ink placeholder:text-ink-subtle transition-[border-color,background-color] duration-150 hover:bg-surface",
      "focus-visible:outline-offset-0 focus-visible:border-ink disabled:opacity-50",
      className,
    )}
    {...props}
  />
));
Textarea.displayName = "Textarea";

export interface SelectChangeEvent {
  target: { value: string };
  currentTarget: { value: string };
}

export interface SelectFieldProps
  extends Omit<
    React.ButtonHTMLAttributes<HTMLButtonElement>,
    "value" | "defaultValue" | "onChange" | "children" | "type"
  > {
  icon?: React.ReactNode;
  wrapperClassName?: string;
  value?: string;
  defaultValue?: string;
  onChange?: (event: SelectChangeEvent) => void;
  searchable?: boolean;
  placeholder?: string;
  required?: boolean;
  children?: React.ReactNode;
}

interface SelectOption {
  value: string;
  label: React.ReactNode;
  text: string;
  disabled?: boolean;
  group?: string;
}

function nodeText(node: React.ReactNode): string {
  if (node === null || node === undefined || typeof node === "boolean") return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(nodeText).join("");
  if (React.isValidElement(node)) {
    return nodeText((node.props as { children?: React.ReactNode }).children);
  }
  return "";
}

function collectSelectOptions(children: React.ReactNode, group?: string, out: SelectOption[] = []): SelectOption[] {
  React.Children.forEach(children, (child) => {
    if (child === null || child === undefined || typeof child === "boolean") return;
    if (Array.isArray(child)) {
      collectSelectOptions(child, group, out);
      return;
    }
    if (!React.isValidElement(child)) return;
    if (child.type === React.Fragment) {
      collectSelectOptions((child.props as { children?: React.ReactNode }).children, group, out);
      return;
    }
    if (child.type === "optgroup") {
      const props = child.props as { label?: React.ReactNode; children?: React.ReactNode };
      collectSelectOptions(props.children, nodeText(props.label).trim(), out);
      return;
    }
    if (child.type === "option") {
      const props = child.props as { value?: unknown; disabled?: boolean; children?: React.ReactNode };
      const label = props.children;
      const value = props.value !== undefined ? String(props.value) : nodeText(label).trim();
      out.push({ value, label, text: nodeText(label).trim(), disabled: Boolean(props.disabled), group });
    }
  });
  return out;
}

/**
 * Custom listbox select. No native browser select exists in the app: the
 * trigger is a button and the menu is a portal with search, groups and full
 * keyboard support. The onChange shape stays compatible with existing callers.
 */
export const SelectField = React.forwardRef<HTMLButtonElement, SelectFieldProps>(
  (
    {
      className,
      wrapperClassName,
      icon,
      children,
      value,
      defaultValue = "",
      onChange,
      disabled,
      searchable,
      placeholder,
      id,
      name,
      required,
      onClick,
      onKeyDown,
      ...props
    },
    ref,
  ) => {
    const options = React.useMemo(() => collectSelectOptions(children), [children]);
    const [uncontrolled, setUncontrolled] = React.useState(defaultValue);
    const current = value !== undefined ? String(value) : uncontrolled;
    const selected = options.find((opt) => opt.value === current);

    const [open, setOpen] = React.useState(false);
    const [query, setQuery] = React.useState("");
    const [active, setActive] = React.useState(0);
    const [position, setPosition] = React.useState<{
      left: number;
      top?: number;
      bottom?: number;
      width: number;
      maxHeight: number;
    } | null>(null);

    const triggerRef = React.useRef<HTMLButtonElement | null>(null);
    const menuRef = React.useRef<HTMLDivElement | null>(null);
    const searchRef = React.useRef<HTMLInputElement | null>(null);
    const baseId = React.useId();
    const listId = `${baseId}-listbox`;
    const ariaLabel = props["aria-label"] ? String(props["aria-label"]) : undefined;
    const testId = (props as Record<string, unknown>)["data-testid"];
    const labelId = ariaLabel ? undefined : `${baseId}-label`;

    const showSearch = Boolean(searchable) || options.length > 8;
    const filtered = React.useMemo(() => {
      const q = query.trim().toLowerCase();
      if (!q) return options;
      return options.filter((opt) => opt.text.toLowerCase().includes(q) || opt.value.toLowerCase().includes(q));
    }, [options, query]);

    const setTriggerRef = React.useCallback(
      (node: HTMLButtonElement | null) => {
        triggerRef.current = node;
        if (typeof ref === "function") ref(node);
        else if (ref) (ref as React.MutableRefObject<HTMLButtonElement | null>).current = node;
      },
      [ref],
    );

    const updatePosition = React.useCallback(() => {
      const trigger = triggerRef.current;
      if (!trigger) return;
      const rect = trigger.getBoundingClientRect();
      const width = Math.min(Math.max(rect.width, 210), Math.max(160, window.innerWidth - 16));
      const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
      const roomBelow = window.innerHeight - rect.bottom - 8;
      const roomAbove = rect.top - 8;
      const placeAbove = roomBelow < 220 && roomAbove > roomBelow;
      const maxHeight = Math.max(140, Math.min(340, placeAbove ? roomAbove : roomBelow));
      setPosition(
        placeAbove
          ? { left, bottom: window.innerHeight - rect.top + 4, width, maxHeight }
          : { left, top: rect.bottom + 4, width, maxHeight },
      );
    }, []);

    const closeMenu = React.useCallback((restoreFocus = false) => {
      setOpen(false);
      setQuery("");
      if (restoreFocus) {
        window.requestAnimationFrame(() => triggerRef.current?.focus());
      }
    }, []);

    const openMenu = React.useCallback(() => {
      if (disabled) return;
      updatePosition();
      setQuery("");
      const selectedIndex = options.findIndex((opt) => opt.value === current && !opt.disabled);
      setActive(selectedIndex >= 0 ? selectedIndex : Math.max(0, options.findIndex((opt) => !opt.disabled)));
      setOpen(true);
    }, [current, disabled, options, updatePosition]);

    const choose = React.useCallback(
      (option: SelectOption) => {
        if (option.disabled) return;
        if (value === undefined) setUncontrolled(option.value);
        if (option.value !== current) {
          const detail: SelectChangeEvent = {
            target: { value: option.value },
            currentTarget: { value: option.value },
          };
          onChange?.(detail);
        }
        closeMenu(true);
      },
      [closeMenu, current, onChange, value],
    );

    React.useEffect(() => {
      if (!open) return;
      function onPointerDown(event: PointerEvent) {
        const target = event.target as Node | null;
        if (target && (triggerRef.current?.contains(target) || menuRef.current?.contains(target))) return;
        closeMenu();
      }
      function onViewportChange() {
        updatePosition();
      }
      document.addEventListener("pointerdown", onPointerDown, true);
      window.addEventListener("resize", onViewportChange);
      window.addEventListener("scroll", onViewportChange, true);
      return () => {
        document.removeEventListener("pointerdown", onPointerDown, true);
        window.removeEventListener("resize", onViewportChange);
        window.removeEventListener("scroll", onViewportChange, true);
      };
    }, [open, closeMenu, updatePosition]);

    React.useEffect(() => {
      if (!open || !showSearch) return;
      const input = searchRef.current;
      if (!input) return;
      input.focus();
      input.select();
    }, [open, showSearch]);

    React.useEffect(() => {
      if (!open) return;
      setActive((cur) => {
        if (filtered.length === 0) return 0;
        if (cur >= 0 && cur < filtered.length && !filtered[cur]?.disabled) return cur;
        const firstEnabled = filtered.findIndex((opt) => !opt.disabled);
        return firstEnabled >= 0 ? firstEnabled : 0;
      });
    }, [filtered, open]);

    const moveActive = React.useCallback(
      (step: 1 | -1) => {
        if (filtered.length === 0) return;
        setActive((cur) => {
          let next = cur;
          for (let i = 0; i < filtered.length; i++) {
            next = (next + step + filtered.length) % filtered.length;
            if (!filtered[next]?.disabled) return next;
          }
          return cur;
        });
      },
      [filtered],
    );

    const handleKeyDown = (event: React.KeyboardEvent) => {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        if (!open) openMenu();
        else moveActive(1);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        if (!open) openMenu();
        else moveActive(-1);
        return;
      }
      if (event.key === "Home" && open) {
        event.preventDefault();
        const first = filtered.findIndex((opt) => !opt.disabled);
        if (first >= 0) setActive(first);
        return;
      }
      if (event.key === "End" && open) {
        event.preventDefault();
        for (let i = filtered.length - 1; i >= 0; i--) {
          if (!filtered[i]?.disabled) {
            setActive(i);
            break;
          }
        }
        return;
      }
      if (event.key === "Enter") {
        if (open) {
          event.preventDefault();
          const option = filtered[active];
          if (option) choose(option);
        } else {
          event.preventDefault();
          openMenu();
        }
        return;
      }
      const targetName = event.target instanceof HTMLElement ? event.target.tagName : "";
      if (event.key === " " && targetName !== "INPUT") {
        event.preventDefault();
        if (!open) openMenu();
        else {
          const option = filtered[active];
          if (option) choose(option);
        }
        return;
      }
      if (event.key === "Escape" && open) {
        event.preventDefault();
        event.stopPropagation();
        closeMenu(true);
        return;
      }
      if (event.key === "Tab" && open) {
        closeMenu();
      }
    };

    let lastGroup: string | undefined;
    const menu = open && position ? (
      <div
        ref={menuRef}
        tabIndex={showSearch ? undefined : -1}
        data-select-popover={id || (testId ? String(testId) : undefined)}
        onKeyDown={handleKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        style={{
          position: "fixed",
          left: position.left,
          top: position.top,
          bottom: position.bottom,
          width: position.width,
          maxHeight: position.maxHeight,
          boxShadow: "var(--shadow-pop)",
        }}
        className="z-[1000] flex flex-col overflow-hidden rounded-[14px] border border-line-strong bg-surface text-[13px] text-ink outline-none"
      >
        {showSearch ? (
          <div className="shrink-0 border-b border-line p-1.5">
            <input
              ref={searchRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search..."
              aria-label="Search options"
              aria-controls={listId}
              aria-activedescendant={filtered[active] ? `${baseId}-opt-${active}` : undefined}
              className="h-8 w-full rounded-lg border border-line-strong bg-surface-inset/50 px-2.5 text-[13px] text-ink outline-none placeholder:text-ink-subtle focus:border-ink"
            />
          </div>
        ) : null}
        <div
          id={listId}
          role="listbox"
          aria-label={ariaLabel}
          aria-labelledby={labelId}
          aria-activedescendant={!showSearch && filtered[active] ? `${baseId}-opt-${active}` : undefined}
          className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1"
        >
          {filtered.length === 0 ? (
            <div className="px-2 py-3 text-center text-xs text-ink-subtle">No matches</div>
          ) : (
            filtered.map((option, idx) => {
              const showGroup = option.group !== undefined && option.group !== lastGroup;
              lastGroup = option.group;
              const isSelected = option.value === current;
              return (
                <React.Fragment key={`${option.value}-${idx}`}>
                  {showGroup ? (
                    <div
                      role="presentation"
                      className="px-2 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-[0.06em] text-ink-subtle"
                    >
                      {option.group}
                    </div>
                  ) : null}
                  <div
                    id={`${baseId}-opt-${idx}`}
                    role="option"
                    aria-selected={isSelected}
                    aria-disabled={option.disabled || undefined}
                    data-select-value={option.value}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => choose(option)}
                    onMouseEnter={() => {
                      if (!option.disabled) setActive(idx);
                    }}
                    className={cn(
                      "flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[13px] transition-colors duration-75",
                      option.disabled && "cursor-not-allowed opacity-45",
                      idx === active && !option.disabled && "bg-surface-hover",
                      isSelected ? "font-medium text-ink" : "text-ink-muted",
                    )}
                  >
                    <span className="min-w-0 flex-1 truncate">{option.label}</span>
                    {isSelected ? <Check className="size-3.5 shrink-0 text-ink" aria-hidden="true" /> : null}
                  </div>
                </React.Fragment>
              );
            })
          )}
        </div>
      </div>
    ) : null;

    return (
      <div className={cn("relative inline-flex min-w-0 items-center", wrapperClassName)}>
        {icon ? (
          <span className="pointer-events-none absolute left-2.5 z-10 flex items-center text-ink-subtle">{icon}</span>
        ) : null}
        <button
          {...props}
          ref={setTriggerRef}
          type="button"
          id={id}
          name={name}
          disabled={disabled}
          data-selected-value={current}
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-required={required || undefined}
          aria-label={ariaLabel ?? (nodeText(selected?.label) || placeholder || "Select")}
          onClick={(event) => {
            onClick?.(event);
            if (disabled) return;
            if (open) closeMenu();
            else openMenu();
            if (!open) {
              window.requestAnimationFrame(() => {
                if (menuRef.current && !showSearch) menuRef.current.focus();
              });
            }
          }}
          onKeyDown={(event) => {
            onKeyDown?.(event);
            if (event.defaultPrevented) return;
            handleKeyDown(event);
          }}
          className={cn(
            "inline-flex h-8 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-[10px] border border-line-strong bg-surface/70 pl-2.5 pr-2 text-left text-[13px] text-ink transition-[border-color,background-color,box-shadow] duration-150",
            "hover:border-ink-subtle hover:bg-surface focus-visible:outline-offset-0 focus-visible:border-ink disabled:cursor-not-allowed disabled:opacity-50 max-sm:h-10",
            icon && "pl-8",
            className,
          )}
        >
          <span className="pointer-events-none min-w-0 flex-1 truncate">
            {selected ? (
              selected.label
            ) : (
              <span className="text-ink-subtle">{placeholder ?? "Select"}</span>
            )}
          </span>
          <ChevronDown
            className={cn("pointer-events-none size-3.5 shrink-0 text-ink-subtle transition-transform duration-150", open && "rotate-180")}
            aria-hidden="true"
          />
        </button>
        {menu ? createPortal(menu, document.body) : null}
      </div>
    );
  },
);
SelectField.displayName = "SelectField";

export function Skeleton({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("animate-pulse rounded-lg bg-surface-inset", className)} {...props} />;
}

export function Alert({
  variant = "neutral",
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement> & {
  variant?: "neutral" | "amber" | "danger" | "ok";
}) {
  const styles = {
    neutral: "bg-surface-inset border-line text-ink",
    amber: "bg-amber-soft border-amber-border text-ink",
    danger: "bg-danger-soft border-danger-border text-ink",
    ok: "bg-ok-soft border-ok-border text-ink",
  }[variant];
  return (
    <div
      role="alert"
      className={cn("flex flex-col gap-1 rounded-[10px] border p-3.5 text-sm", styles, className)}
      {...props}
    />
  );
}
