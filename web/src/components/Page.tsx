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
    <header className="flex flex-wrap items-end justify-between gap-x-8 gap-y-4">
      <div className="flex min-w-0 items-start gap-3">
        {level === 1 ? (
          <span aria-hidden="true" className="mt-[13px] hidden h-7 w-[3px] shrink-0 rounded-full bg-amber-brand sm:block" />
        ) : null}
        <div className="flex min-w-0 flex-col gap-1.5">
          <Heading
            className={cn(
              "font-serif font-normal text-ink",
              level === 2
                ? "text-[24px] leading-none tracking-[-0.005em]"
                : "text-[40px] leading-[0.88] tracking-[-0.015em] sm:text-[48px]",
            )}
          >
            {title}
          </Heading>
          {children ? (
            <p className={cn("max-w-[72ch] leading-normal text-ink-muted", level === 2 ? "text-[13px]" : "text-[14px]")}>
              {children}
            </p>
          ) : null}
        </div>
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
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-b border-line px-5 py-3.5">
      <div className="min-w-0 flex-1">
        <h2 className="font-serif text-[22px] font-normal leading-none tracking-[-0.005em] text-ink">{title}</h2>
        {hint ? <p className="mt-1.5 text-[12.5px] leading-normal text-ink-subtle">{hint}</p> : null}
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
      className={cn("inline-flex max-w-full items-center gap-0.5 overflow-x-auto no-scrollbar rounded-[11px] border border-line bg-surface-inset/70 p-[3px]", className)}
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
            "inline-flex flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-[8px] px-2.5 py-1 max-sm:min-h-9 text-[12px] font-medium cursor-pointer transition-[background-color,color,box-shadow] duration-150 ease-[var(--ease-out)]",
            value === o.value
              ? "bg-ink text-surface shadow-[0_1px_2px_rgba(0,0,0,0.28)]"
              : "text-ink-subtle hover:bg-surface/60 hover:text-ink",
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
        "flex w-full items-center gap-0.5 overflow-x-auto border-b border-line no-scrollbar",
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
              "group relative -mb-px inline-flex shrink-0 cursor-pointer items-center gap-2 whitespace-nowrap px-3 pb-3 pt-1.5 text-[13.5px] transition-colors duration-150",
              active ? "font-semibold text-ink" : "font-medium text-ink-subtle hover:text-ink",
            )}
          >
            <span
              aria-hidden="true"
              className={cn(
                "size-[6px] shrink-0 rounded-[1.5px] transition-colors duration-150",
                active ? "bg-amber-brand" : "bg-line-strong/70 group-hover:bg-ink-subtle",
              )}
            />
            <span>{o.label}</span>
            {typeof o.count === "number" ? (
              <span
                className={cn(
                  "ml-0.5 font-mono text-[10.5px] leading-none tabular-nums",
                  active ? "text-ink-muted" : "text-ink-subtle",
                )}
              >
                {o.count}
              </span>
            ) : null}
            {active ? (
              <span aria-hidden="true" className="absolute inset-x-3 bottom-0 h-[2px] rounded-full bg-ink" />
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
        <p className="font-serif text-[20px] leading-tight text-ink-muted">{title}</p>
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
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)_max-content] items-center gap-x-4 gap-y-3 text-[13px]">
      {rows.map((r) => (
        <React.Fragment key={r.name}>
          <dt className={cn("text-ink-muted", mono && "font-mono text-[12px]")}>{r.name}</dt>
          <dd className="tick-track h-2.5 overflow-hidden rounded-[3px] bg-surface-inset" aria-hidden="true">
            {r.count > 0 ? (
              <span
                className="block h-full rounded-[3px]"
                style={{ width: `${(r.count / max) * 100}%`, minWidth: 4, background: r.fill ?? "var(--seg-done)" }}
              />
            ) : null}
          </dd>
          <dd className="text-right font-mono text-[12.5px] font-medium tabular-nums text-ink">{r.count}</dd>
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
    <div className="flex flex-col items-center gap-4 px-6 py-16 text-center" data-testid={testId}>
      <img src={dark ? "/brand/diffotter-mark-dark.svg" : "/brand/diffotter-mark.svg"} alt="" className="size-16 drop-shadow-sm" />
      <div className="flex max-w-[48ch] flex-col gap-1.5">
        <h2 className="font-serif text-[28px] font-normal leading-tight text-ink">{title}</h2>
        {children ? <div className="text-[13.5px] leading-relaxed text-ink-muted">{children}</div> : null}
      </div>
      {action ? <div className="flex flex-wrap justify-center gap-2">{action}</div> : null}
    </div>
  );
}
