import React from "react";
import { cn, stateLabel } from "@/lib/utils";

/** Shape and word carry severity; colour only repeats it. */
export function SeverityBadge({ severity }: { severity: string | undefined }): React.ReactElement {
  const s =
    severity === "error"
      ? { label: "Error", tone: "text-danger", d: "M6 .5 11.5 6 6 11.5.5 6z" }
      : severity === "warning"
        ? { label: "Warning", tone: "text-amber-ink", d: "M6 1l5.5 10H.5z" }
        : { label: severity === "info" || !severity ? "Note" : severity, tone: "text-ink-subtle", d: "M6 1a5 5 0 1 0 0 10A5 5 0 0 0 6 1z" };
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1.5 text-xs font-semibold", s.tone)}>
      <svg viewBox="0 0 12 12" className="size-[11px]" fill="currentColor" aria-hidden="true">
        <path d={s.d} />
      </svg>
      {s.label}
    </span>
  );
}

export function DispositionBadge({ disposition }: { disposition: string | undefined }): React.ReactElement {
  const label = { accepted: "Accepted", dismissed: "Dismissed", resolved: "Resolved" }[disposition ?? ""];
  return <span className={cn("text-xs", label ? "text-ink-subtle" : "text-ink-muted")}>{label ?? "Open"}</span>;
}

export function AccessBadge({ state }: { state: string | undefined }): React.ReactElement {
  const ok = state === "active";
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-[13px] font-medium", ok ? "text-ink-muted" : "text-danger")}>
      <span className={cn("size-2 rounded-full", ok ? "bg-ok" : "border-[1.5px] border-danger")} aria-hidden="true" />
      {ok ? "Active" : state ? state.charAt(0).toUpperCase() + state.slice(1) : "Unknown"}
    </span>
  );
}

export function RunWord({ state, verdict }: { state: string | undefined; verdict: string | undefined }): React.ReactElement {
  const word =
    state === "completed" ? (verdict === "clean" ? "Clean" : verdict === "needs_attention" ? "Needs attention" : "No verdict") : stateLabel(state);
  const hot = state === "failed" || state === "incomplete" || (state === "completed" && verdict !== "clean");
  return <span className={cn("text-[13px] font-medium whitespace-nowrap", hot ? "text-amber-ink" : "text-ink-subtle")}>{word}</span>;
}

export function Churn({ added, deleted, className }: { added: number; deleted: number; className?: string }): React.ReactElement {
  return (
    <span className={cn("whitespace-nowrap tabular-nums", className)}>
      <span className="text-add-ink">+{added}</span> <span className="text-del-ink">-{deleted}</span>
    </span>
  );
}

/** Risk in words first, with the score as a short scale. */
export function RiskMeter({ score, level }: { score: number; level: string }): React.ReactElement {
  const capped = Math.max(0, Math.min(10, Math.round(score)));
  const fill = level === "high" ? "bg-danger" : level === "medium" ? "bg-amber-brand" : "bg-[var(--seg-done)]";
  return (
    <span className="inline-flex items-center gap-2 whitespace-nowrap text-[13px] text-ink-muted" role="img" aria-label={`Risk score ${score} out of 10`}>
      <span className="inline-flex gap-[2px]" aria-hidden="true">
        {Array.from({ length: 10 }).map((_, i) => (
          <span key={i} className={cn("h-2.5 w-1.5 rounded-[1.5px]", i < capped ? fill : "bg-line")} />
        ))}
      </span>
      <span>{level.charAt(0).toUpperCase() + level.slice(1)} risk</span>
    </span>
  );
}

export function BrandLogo({ dark, compact = false }: { dark: boolean; compact?: boolean }): React.ReactElement {
  const file = compact ? "diffotter-mark" : "diffotter-logo";
  return <img src={`/brand/${file}${dark ? "-dark" : ""}.svg`} alt="DiffOtter" className={compact ? "size-8 shrink-0" : "h-7 w-auto shrink-0"} />;
}
