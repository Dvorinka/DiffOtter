import * as React from "react";
import { ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => (
    <input
      ref={ref}
      className={cn(
        "flex h-9 w-full min-w-0 rounded-lg border border-line-strong bg-surface px-3 py-1.5 text-sm max-sm:h-11 max-sm:text-base text-ink placeholder:text-ink-subtle transition-colors",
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
      "flex min-h-20 w-full rounded-lg border border-line-strong bg-surface px-3 py-2 text-sm max-sm:text-base text-ink placeholder:text-ink-subtle transition-colors",
      "focus-visible:outline-offset-0 focus-visible:border-ink disabled:opacity-50",
      className,
    )}
    {...props}
  />
));
Textarea.displayName = "Textarea";

export interface SelectFieldProps extends React.SelectHTMLAttributes<HTMLSelectElement> {
  icon?: React.ReactNode;
  wrapperClassName?: string;
}

export const SelectField = React.forwardRef<HTMLSelectElement, SelectFieldProps>(
  ({ className, wrapperClassName, icon, children, ...props }, ref) => (
    <div className={cn("relative inline-flex items-center min-w-0", wrapperClassName)}>
      {icon ? (
        <span className="pointer-events-none absolute left-2.5 flex items-center text-ink-subtle">
          {icon}
        </span>
      ) : null}
      <select
        ref={ref}
        className={cn(
          "h-8 w-full min-w-0 max-sm:h-10 appearance-none rounded-lg border border-line-strong bg-surface pr-7 text-[13px] text-ink transition-[border-color,background-color] duration-150 cursor-pointer",
          "hover:bg-surface-hover focus-visible:outline-offset-0 focus-visible:border-ink disabled:opacity-50",
          icon ? "pl-8" : "pl-2.5",
          className,
        )}
        {...props}
      >
        {children}
      </select>
      <ChevronDown
        className="pointer-events-none absolute right-2 size-3.5 text-ink-subtle shrink-0"
        aria-hidden="true"
      />
    </div>
  ),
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
