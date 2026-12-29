import React from "react";
import { cn } from "@/lib/utils";

/** Every page opens the same way: a name, one sentence that says how things stand, and what you can do. */
export function PageHead({
  title,
  children,
  actions,
  level = 1,
}: {
  title: string;
  children?: React.ReactNode;
  actions?: React.ReactNode;
  level?: 1 | 2;
}): React.ReactElement {
  const Heading = level === 2 ? "h2" : "h1";
  return (
    <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1">
        <Heading
          className={cn(
            "font-semibold leading-tight tracking-[-0.02em] text-ink",
            level === 2 ? "text-[17px]" : "text-[22px]",
          )}
        >
          {title}
        </Heading>
        {children ? <p className={cn("max-w-[72ch] leading-normal text-ink-muted", level === 2 ? "text-[13.5px]" : "text-[15px]")}>{children}</p> : null}
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
    </header>
  );
}

export function PanelHead({
  title,
  hint,
  children,
}: {
  title: string;
  hint?: React.ReactNode;
  children?: React.ReactNode;
}): React.ReactElement {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-b border-line px-4 py-3">
      <div className="min-w-0 flex-1">
        <h2 className="text-sm font-semibold text-ink">{title}</h2>
        {hint ? <p className="text-[13px] text-ink-subtle">{hint}</p> : null}
      </div>
      {children}
    </div>
  );
}

export function Segmented<T extends string>({
  label,
  value,
  onChange,
  options,
  className,
}: {
  label: string;
  value: T | null;
  onChange: (value: T) => void;
  options: Array<{ value: T; label: React.ReactNode; testId?: string; ariaLabel?: string }>;
  className?: string;
}): React.ReactElement {
  return (
    <div
      role="group"
      aria-label={label}
      className={cn("inline-flex max-w-full items-center gap-0.5 overflow-x-auto no-scrollbar rounded-lg bg-surface-inset p-[3px]", className)}
    >
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          data-testid={o.testId}
          aria-label={o.ariaLabel}
          aria-pressed={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            "inline-flex flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-2.5 py-1 max-sm:min-h-9 text-[12.5px] font-medium cursor-pointer transition-colors duration-150",
            value === o.value
              ? "bg-surface text-ink shadow-[0_0_0_1px_var(--line-strong)] dark:bg-surface-hover"
              : "text-ink-subtle hover:text-ink",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function UnderlineTabs<T extends string>({
  label,
  value,
  onChange,
  options,
  className,
}: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: Array<{ value: T; label: React.ReactNode; count?: number; testId?: string }>;
  className?: string;
}): React.ReactElement {
  return (
    <div
      role="tablist"
      aria-label={label}
      className={cn(
        "flex w-full items-center gap-1 overflow-x-auto border-b border-line no-scrollbar",
        className,
      )}
    >
      {options.map((o) => {
        const active = value === o.value;
        return (
          <button
            key={o.value}
            type="button"
            role="tab"
            aria-selected={active}
            data-testid={o.testId}
            onClick={() => onChange(o.value)}
            className={cn(
              "relative -mb-px inline-flex shrink-0 cursor-pointer items-center gap-2 whitespace-nowrap border-b-2 px-3 pb-2.5 pt-1 text-[13.5px] transition-colors duration-150",
              active
                ? "border-amber-brand font-semibold text-ink"
                : "border-transparent font-medium text-ink-subtle hover:border-line-strong hover:text-ink",
            )}
          >
            <span>{o.label}</span>
            {typeof o.count === "number" ? (
              <span
                className={cn(
                  "rounded-full px-1.5 py-0.5 font-mono text-[11px] leading-none tabular-nums",
                  active
                    ? "bg-surface-inset text-ink"
                    : "bg-surface-inset/70 text-ink-subtle",
                )}
              >
                {o.count}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}

export function ChartEmptyState({
  title,
  detail,
  className,
}: {
  title: string;
  detail?: string;
  className?: string;
}): React.ReactElement {
  return (
    <div className={cn("flex flex-col items-center justify-center gap-2.5 px-4 py-8 text-center", className)}>
      <svg viewBox="0 0 64 40" className="h-9 w-14 text-line-strong" aria-hidden="true">
        <rect x="6" y="26" width="10" height="12" rx="2" fill="currentColor" opacity="0.55" />
        <rect x="20" y="18" width="10" height="20" rx="2" fill="currentColor" opacity="0.7" />
        <rect x="34" y="11" width="10" height="27" rx="2" fill="currentColor" opacity="0.85" />
        <rect x="48" y="4" width="10" height="34" rx="2" fill="currentColor" />
      </svg>
      <div className="flex flex-col gap-0.5">
        <p className="text-[13px] font-medium text-ink-muted">{title}</p>
        {detail ? <p className="text-[12px] text-ink-subtle">{detail}</p> : null}
      </div>
    </div>
  );
}

export interface BarRow {
  name: string;
  count: number;
  /** Any CSS background. */
  fill?: string;
}

/** Labelled horizontal bars. Values are printed, so nothing hides behind a hover. */
export function Bars({ rows, mono }: { rows: BarRow[]; mono?: boolean }): React.ReactElement {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return (
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)_max-content] items-center gap-x-4 gap-y-2.5 text-[13px]">
      {rows.map((r) => (
        <React.Fragment key={r.name}>
          <dt className={cn("text-ink-muted", mono && "font-mono text-[12.5px]")}>{r.name}</dt>
          <dd className="h-3" aria-hidden="true">
            {r.count > 0 ? (
              <span
                className="block h-full rounded-[3px]"
                style={{ width: `${(r.count / max) * 100}%`, minWidth: 4, background: r.fill ?? "var(--seg-done)" }}
              />
            ) : (
              <span className="block h-full border-l border-line-strong" />
            )}
          </dd>
          <dd className="text-right font-medium tabular-nums text-ink">{r.count}</dd>
        </React.Fragment>
      ))}
    </dl>
  );
}

export function EmptyState({
  dark,
  title,
  children,
  action,
  testId,
}: {
  dark?: boolean;
  title: string;
  children?: React.ReactNode;
  action?: React.ReactNode;
  testId?: string;
}): React.ReactElement {
  return (
    <div className="flex flex-col items-center gap-3 px-6 py-14 text-center" data-testid={testId}>
      <img src={dark ? "/brand/diffotter-mark-dark.svg" : "/brand/diffotter-mark.svg"} alt="" className="size-14" />
      <div className="flex max-w-[46ch] flex-col gap-1">
        <h2 className="text-base font-semibold text-ink">{title}</h2>
        {children ? <div className="text-sm text-ink-muted">{children}</div> : null}
      </div>
      {action ? <div className="flex flex-wrap justify-center gap-2">{action}</div> : null}
    </div>
  );
}
