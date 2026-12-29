import * as React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn } from "@/lib/utils";

export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;

export function DialogOverlay({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay>) {
  return (
    <DialogPrimitive.Overlay
      className={cn(
        "fixed inset-0 z-50 bg-[#070905]/65 backdrop-blur-[2px]",
        className,
      )}
      {...props}
    />
  );
}

export function DialogContent({
  className,
  children,
  onOpenAutoFocus,
  onCloseAutoFocus,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content>) {
  const returnFocusRef = React.useRef<HTMLElement | null>(null);
  return (
    <DialogPrimitive.Portal>
      <DialogOverlay />
      <DialogPrimitive.Content
        className={cn(
          "fixed left-1/2 top-1/2 z-50 flex max-h-[88vh] w-[calc(100vw-2rem)] max-w-xl -translate-x-1/2 -translate-y-1/2 flex-col rounded-[18px] border border-line-strong bg-surface p-6 text-ink shadow-[var(--shadow-pop)] focus:outline-none overflow-y-auto",
          className,
        )}
        {...props}
        onOpenAutoFocus={(e) => {
          if (document.activeElement instanceof HTMLElement) {
            returnFocusRef.current = document.activeElement;
          }
          onOpenAutoFocus?.(e);
        }}
        onCloseAutoFocus={(e) => {
          const target = returnFocusRef.current;
          if (target && target.isConnected) {
            e.preventDefault();
            target.focus();
          }
          onCloseAutoFocus?.(e);
        }}
      >
        {children}
        <DialogPrimitive.Close
          aria-label="Close"
          className="absolute right-3 top-3 rounded-md p-2.5 sm:right-4 sm:top-4 sm:p-1.5 text-ink-muted hover:bg-surface-hover hover:text-ink cursor-pointer"
        >
          <X className="size-4" />
        </DialogPrimitive.Close>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}

export function DialogHeader({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex flex-col gap-1 pr-8 pb-4", className)} {...props} />;
}

export function DialogTitle({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>) {
  return <DialogPrimitive.Title className={cn("font-serif text-[26px] font-normal leading-tight tracking-[-0.005em]", className)} {...props} />;
}

export function DialogDescription({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>) {
  return <DialogPrimitive.Description className={cn("text-[13px] text-ink-muted leading-relaxed", className)} {...props} />;
}

/** The strip at the top of a phone sheet. Drag it down to close. */
function Grab(): React.ReactElement {
  const close = React.useRef<HTMLButtonElement>(null);
  const from = React.useRef<number | null>(null);
  const sheet = () => close.current?.closest<HTMLElement>("[role=dialog]");
  const settle = (y: number) => {
    from.current = null;
    if (y > 80) {
      close.current?.click();
      return;
    }
    const el = sheet();
    if (el) el.style.transform = "";
  };
  return (
    <>
      <DialogPrimitive.Close ref={close} tabIndex={-1} aria-hidden="true" className="hidden" />
      <div
        aria-hidden="true"
        className="absolute inset-x-12 top-0 z-10 flex h-6 touch-none justify-center pt-2 sm:hidden"
        onPointerDown={(e) => {
          from.current = e.clientY;
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          const el = sheet();
          if (from.current !== null && el) el.style.transform = `translateY(${Math.max(0, e.clientY - from.current)}px)`;
        }}
        onPointerUp={(e) => from.current !== null && settle(e.clientY - from.current)}
        onPointerCancel={() => settle(0)}
      >
        <span className="h-1 w-9 rounded-full bg-line-strong" />
      </div>
    </>
  );
}

/** A side panel on a wide screen. On a phone it rises from the bottom, where the thumb is. */
export function SheetContent({
  className,
  side = "right",
  children,
  onOpenAutoFocus,
  onCloseAutoFocus,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
  side?: "left" | "right" | "center";
}) {
  const returnFocusRef = React.useRef<HTMLElement | null>(null);
  return (
    <DialogPrimitive.Portal>
      <DialogOverlay />
      <DialogPrimitive.Content
        className={cn(
          "sheet-enter fixed z-50 flex w-[min(92vw,34rem)] flex-col border-line-strong bg-surface p-5 text-ink shadow-[var(--shadow-pop)] overflow-y-auto focus:outline-none",
          side === "center"
            ? "sm:left-1/2 sm:top-1/2 sm:max-h-[90dvh] sm:-translate-x-1/2 sm:-translate-y-1/2 sm:rounded-[14px] sm:border"
            : side === "left"
              ? "sm:inset-y-0 sm:left-0 sm:border-r"
              : "sm:inset-y-0 sm:right-0 sm:border-l",
          className,
          "max-sm:inset-x-0 max-sm:bottom-0 max-sm:max-h-[90dvh] max-sm:w-full max-sm:rounded-t-[20px] max-sm:border-t max-sm:pb-[max(1rem,env(safe-area-inset-bottom))]",
        )}
        {...props}
        onOpenAutoFocus={(e) => {
          if (document.activeElement instanceof HTMLElement) {
            returnFocusRef.current = document.activeElement;
          }
          onOpenAutoFocus?.(e);
        }}
        onCloseAutoFocus={(e) => {
          const target = returnFocusRef.current;
          if (target && target.isConnected) {
            e.preventDefault();
            target.focus();
          }
          onCloseAutoFocus?.(e);
        }}
      >
        <Grab />
        {children}
        <DialogPrimitive.Close
          aria-label="Close panel"
          className="absolute right-3 top-3 rounded-md p-2.5 sm:right-4 sm:top-4 sm:p-1.5 text-ink-muted hover:bg-surface-hover hover:text-ink cursor-pointer"
        >
          <X className="size-4" />
        </DialogPrimitive.Close>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}
