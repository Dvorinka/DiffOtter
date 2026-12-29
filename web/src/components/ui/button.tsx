import * as React from "react";
import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-[10px] text-[13px] font-medium transition-[background-color,border-color,color,opacity,transform,box-shadow] duration-150 ease-[var(--ease-out)] active:scale-[0.98] disabled:pointer-events-none disabled:opacity-70 cursor-pointer shrink-0",
  {
    variants: {
      variant: {
        default: "bg-ink text-surface shadow-[inset_0_1px_0_rgba(255,255,255,0.16),0_2px_6px_-2px_rgba(0,0,0,0.35)] hover:bg-ink-muted",
        outline: "border border-line-strong bg-surface/70 text-ink hover:border-ink-subtle hover:bg-surface-hover",
        secondary: "bg-surface-inset text-ink hover:bg-surface-hover border border-line",
        ghost: "text-ink-muted hover:bg-surface-hover hover:text-ink",
        destructive: "bg-danger-soft text-danger border border-danger-border hover:opacity-90",
      },
      size: {
        default: "h-9 px-3.5 py-2 max-sm:h-11",
        sm: "h-8 px-3 max-sm:h-10",
        lg: "h-10 px-5",
        icon: "size-9",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, ...props }, ref) => {
    const Comp = asChild ? Slot : "button";
    return (
      <Comp
        className={cn(buttonVariants({ variant, size, className }))}
        ref={ref}
        {...props}
      />
    );
  },
);
Button.displayName = "Button";
