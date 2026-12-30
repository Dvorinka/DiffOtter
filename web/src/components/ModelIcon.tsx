import React from "react";
import { cn } from "@/lib/utils";
import { modelLogoSlug } from "@/lib/providerDisplay";

const MODEL_TONE: Record<string, string> = {
  openai: "border-line-strong bg-surface text-ink",
  claude: "border-amber-border bg-amber-soft text-amber-ink",
  anthropic: "border-amber-border bg-amber-soft text-amber-ink",
  gemini: "border-line-strong bg-surface-inset text-ink",
  gemma: "border-line-strong bg-surface-inset text-ink",
  nvidia: "border-ok-border bg-ok-soft text-ok",
  glmv: "border-line-strong bg-surface-inset text-ink",
  zhipu: "border-line-strong bg-surface-inset text-ink",
  liquid: "border-line-strong bg-surface-inset text-ink",
  deepseek: "border-line-strong bg-surface-inset text-ink",
  mistral: "border-amber-border bg-amber-soft text-amber-ink",
  xai: "border-line-strong bg-surface text-ink",
  grok: "border-line-strong bg-surface text-ink",
  openrouter: "border-line-strong bg-surface text-ink",
  meta: "border-line-strong bg-surface-inset text-ink",
  qwen: "border-line-strong bg-surface-inset text-ink",
  custom: "border-line bg-surface-inset text-ink-muted",
};

const MODEL_SIZE = {
  xs: "size-5 rounded-md",
  sm: "size-7 rounded-[8px]",
  md: "size-9 rounded-[10px]",
};

export interface ModelIconProps {
  model: string;
  size?: keyof typeof MODEL_SIZE;
  className?: string;
  label?: string;
}

/** Real AI model-family mark vendored from @lobehub/icons-static-svg. */
export function ModelIcon({ model, size = "sm", className, label }: ModelIconProps): React.ReactElement {
  const slug = modelLogoSlug(model);
  const style = { "--provider-logo": `url(/brand/models/${slug}.svg)` } as React.CSSProperties;
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center justify-center border",
        MODEL_SIZE[size],
        MODEL_TONE[slug] ?? MODEL_TONE.custom,
        className,
      )}
      data-testid={`model-icon-${slug}`}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      <span className="provider-logo" style={style} />
    </span>
  );
}
