import React from "react";
import { cn } from "@/lib/utils";

/** One on/off setting: the whole row is the control, with its sentence underneath. */
export function SwitchRow({
  label,
  hint,
  checked,
  onChange,
  disabled,
  testId,
}: {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  testId?: string;
}): React.ReactElement {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      disabled={disabled}
      data-testid={testId}
      onClick={() => onChange(!checked)}
      className="flex w-full cursor-pointer items-start justify-between gap-4 rounded-lg px-2 py-2 text-left hover:bg-surface-hover disabled:cursor-default disabled:hover:bg-transparent max-sm:min-h-11"
    >
      <span className="min-w-0">
        <span className={cn("block text-sm font-medium", disabled ? "text-ink-subtle" : "text-ink")}>{label}</span>
        {hint ? <span className="block text-[13px] leading-snug text-ink-subtle">{hint}</span> : null}
      </span>
      <span
        aria-hidden="true"
        className={cn(
          "mt-0.5 flex h-5 w-9 shrink-0 items-center rounded-full border p-0.5 transition-colors duration-150",
          checked ? "border-ink bg-ink" : "border-line-strong bg-surface-inset",
          disabled && "opacity-50",
        )}
      >
        <span className={cn("size-3.5 rounded-full transition-transform duration-150 ease-out", checked ? "translate-x-4 bg-surface" : "bg-ink-subtle")} />
      </span>
    </button>
  );
}
