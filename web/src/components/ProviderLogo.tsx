import React from "react";
import { cn } from "@/lib/utils";
import { providerLogoSlug, providerTone, type ProviderIdentity } from "@/lib/providerDisplay";

const TONE_CLASS: Record<"ok" | "amber" | "info" | "ink", string> = {
  ok: "border-ok-border bg-ok-soft text-ok",
  amber: "border-amber-border bg-amber-soft text-amber-ink",
  info: "border-line-strong bg-surface-inset text-ink",
  ink: "border-line-strong bg-surface text-ink",
};

const SIZE_CLASS = {
  sm: "size-8 rounded-[9px]",
  md: "size-10 rounded-[10px]",
  lg: "size-12 rounded-[12px]",
};

export interface ProviderLogoProps {
  provider?: ProviderIdentity;
  slug?: string;
  tone?: "ok" | "amber" | "info" | "ink";
  size?: keyof typeof SIZE_CLASS;
  className?: string;
  label?: string;
}

/** Local self-hosted provider mark; uses CSS mask so marks adapt to theme tokens. */
export function ProviderLogo({
  provider,
  slug,
  tone,
  size = "md",
  className,
  label,
}: ProviderLogoProps): React.ReactElement {
  const resolvedSlug = slug ?? (provider ? providerLogoSlug(provider) : "custom");
  const resolvedTone = tone ?? (provider ? providerTone(provider) : "ink");
  const style = { "--provider-logo": `url(/brand/providers/${resolvedSlug}.svg)` } as React.CSSProperties;
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center justify-center border",
        SIZE_CLASS[size],
        TONE_CLASS[resolvedTone],
        className,
      )}
      data-testid={`provider-logo-${resolvedSlug}`}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      <span className="provider-logo" style={style} />
    </span>
  );
}
