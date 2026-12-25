import React from "react";
import { Check, Copy, Download } from "lucide-react";
import type { FinishingTouchRecipe } from "@/api/client";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export interface FinishingTouchesPaneProps {
  finishingTouches: FinishingTouchRecipe[];
  copiedKey: string | null;
  onCopy: (key: string, text: string) => void;
  onDownload: (filename: string, text: string) => void;
}

export function FinishingTouchesPane({
  finishingTouches,
  copiedKey,
  onCopy,
  onDownload,
}: FinishingTouchesPaneProps): React.ReactElement | null {
  if (finishingTouches.length === 0) return null;
  return (
    <section
      className="panel flex flex-col gap-3 p-4"
      aria-label="Finishing-touch recipes"
      data-testid="finishing-touches-panel"
    >
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-sm font-semibold text-ink">Finishing touches</h3>
        <span className="text-[12px] text-ink-muted">
          Human approval only; DiffOtter never applies, commits, or pushes these.
        </span>
      </div>
      <ul className="flex flex-col gap-2" data-testid="finishing-touches-list">
        {finishingTouches.map((recipe) => (
          <FinishingTouchCard
            key={recipe.id}
            recipe={recipe}
            copiedKey={copiedKey}
            onCopy={onCopy}
            onDownload={onDownload}
          />
        ))}
      </ul>
      <div aria-live="polite" className="sr-only" data-testid="finishing-touches-live">
        {copiedKey?.startsWith("ft-") ? "Copied to clipboard" : ""}
      </div>
    </section>
  );
}

// FinishingTouchCard renders one named finishing-touch recipe result with
// Copy and Download actions. There is deliberately no Apply button: recipes
// are data for human approval only, and DiffOtter never applies, commits, or
// pushes them.
function FinishingTouchCard({
  recipe,
  copiedKey,
  onCopy,
  onDownload,
}: {
  recipe: FinishingTouchRecipe;
  copiedKey: string | null;
  onCopy: (key: string, text: string) => void;
  onDownload: (filename: string, text: string) => void;
}): React.ReactElement {
  const kindLabel = recipe.kind === "patch" ? "Patch" : "Prompt";
  const statusLabel = recipe.status === "available" ? "Available" : "Skipped";
  const safeName = recipe.name.replace(/[^a-z0-9-]/gi, "_");
  const bodyText =
    recipe.kind === "patch"
      ? (recipe.patchHunks ?? []).map((h) => h.diff).join("\n")
      : (recipe.promptText ?? "");
  const hasBody = bodyText.trim().length > 0;
  const copyKey = `ft-copy-${recipe.id}`;
  const copied = copiedKey === copyKey;

  return (
    <li
      className="flex min-w-0 flex-col gap-2 rounded-lg border border-line p-3"
      data-testid={`finishing-touch-${recipe.id}`}
    >
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        <span className="font-semibold text-ink" data-testid={`finishing-touch-${recipe.id}-title`}>
          {recipe.title}
        </span>
        <span
          className="rounded border border-line px-1.5 py-0.5 text-[11px] font-medium text-ink-muted"
          data-testid={`finishing-touch-${recipe.id}-kind`}
        >
          {kindLabel}
        </span>
        <span
          className={cn(
            "rounded border px-1.5 py-0.5 text-[11px] font-medium",
            recipe.status === "available"
              ? "border-ok/40 text-ok"
              : "border-line text-ink-muted",
          )}
          data-testid={`finishing-touch-${recipe.id}-status`}
        >
          {statusLabel}
        </span>
      </div>
      <p className="text-[13px] text-ink-muted" data-testid={`finishing-touch-${recipe.id}-summary`}>
        {recipe.summary}
      </p>
      {recipe.status === "skipped" && recipe.skipReason ? (
        <p className="text-[13px] text-ink-muted" data-testid={`finishing-touch-${recipe.id}-skip-reason`}>
          Skipped: {recipe.skipReason}
        </p>
      ) : null}
      {recipe.customInstructions ? (
        <p className="text-[13px] text-ink-muted">
          Custom instructions: {recipe.customInstructions}
        </p>
      ) : null}
      {(recipe.files ?? []).length > 0 ? (
        <p className="break-all font-mono text-xs text-ink-subtle" data-testid={`finishing-touch-${recipe.id}-files`}>
          {(recipe.files ?? []).join(", ")}
        </p>
      ) : null}
      {hasBody ? (
        <pre
          tabIndex={0}
          role="region"
          aria-label={`${recipe.title} ${kindLabel.toLowerCase()} body`}
          className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface p-2 font-mono text-xs text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--amber-brand)]"
          data-testid={`finishing-touch-${recipe.id}-body`}
        >
          {bodyText}
        </pre>
      ) : null}
      {hasBody ? (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => onCopy(copyKey, bodyText)}
            aria-label={`Copy ${recipe.title} ${kindLabel.toLowerCase()} to clipboard`}
            data-testid={`finishing-touch-${recipe.id}-copy`}
          >
            {copied ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
            {copied ? "Copied" : "Copy"}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() =>
              onDownload(
                `diffotter-finishing-touch-${safeName}.${recipe.kind === "patch" ? "diff" : "txt"}`,
                bodyText,
              )
            }
            aria-label={`Download ${recipe.title} ${kindLabel.toLowerCase()} as a file`}
            data-testid={`finishing-touch-${recipe.id}-download`}
          >
            <Download className="size-3.5" />
            Download
          </Button>
        </div>
      ) : null}
    </li>
  );
}
