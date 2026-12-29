import * as React from "react";
import { Check, Minus } from "lucide-react";
import { cn } from "@/lib/utils";

export interface CheckboxProps {
  id?: string;
  checked: boolean;
  indeterminate?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  onChange?: (e: { target: { checked: boolean } }) => void;
  disabled?: boolean;
  className?: string;
  "aria-label"?: string;
  "data-testid"?: string;
}

/** Custom Riverbed checkbox. Renders an accessible button[role=checkbox]. */
export const Checkbox = React.forwardRef<HTMLButtonElement, CheckboxProps>(
  (
    {
      id,
      checked,
      indeterminate = false,
      onCheckedChange,
      onChange,
      disabled,
      className,
      "aria-label": ariaLabel,
      "data-testid": testId,
    },
    ref,
  ) => {
    const toggle = () => {
      if (disabled) return;
      const next = !checked;
      onCheckedChange?.(next);
      onChange?.({ target: { checked: next } });
    };
    return (
      <button
        ref={ref}
        id={id}
        type="button"
        role="checkbox"
        aria-checked={indeterminate ? "mixed" : checked}
        aria-label={ariaLabel}
        data-testid={testId}
        disabled={disabled}
        onClick={toggle}
        className={cn(
          "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-[5px] border transition-colors duration-150",
          "focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink",
          checked || indeterminate
            ? "border-ink bg-ink text-surface"
            : "border-line-strong bg-surface hover:border-ink-muted",
          disabled && "pointer-events-none opacity-50",
          className,
        )}
      >
        {indeterminate ? (
          <Minus className="size-3 stroke-[2.5]" aria-hidden />
        ) : checked ? (
          <Check className="size-3 stroke-[2.5]" aria-hidden />
        ) : null}
      </button>
    );
  },
);
Checkbox.displayName = "Checkbox";
