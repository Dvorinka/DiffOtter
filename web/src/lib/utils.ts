import { type ClassValue, clsx } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

/** Server reasons arrive as lowercase fragments; the interface speaks in sentences. */
export function asSentence(text: string | undefined): string {
  const t = text?.trim();
  if (!t) return "";
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? "" : ".");
}

export function shortSha(sha: string | undefined): string {
  if (!sha) return "-";
  return sha.length > 12 ? sha.slice(0, 12) : sha;
}

export function formatRelativeTime(iso: string | undefined): string {
  if (!iso) return "-";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return iso;
  const diffSec = Math.round((Date.now() - ts) / 1000);
  if (Math.abs(diffSec) < 45) return "just now";
  const absMin = Math.round(Math.abs(diffSec) / 60);
  if (absMin < 60) return diffSec >= 0 ? `${absMin}m ago` : `in ${absMin}m`;
  const absHr = Math.round(absMin / 60);
  if (absHr < 36) return diffSec >= 0 ? `${absHr}h ago` : `in ${absHr}h`;
  const absDay = Math.round(absHr / 24);
  return diffSec >= 0 ? `${absDay}d ago` : `in ${absDay}d`;
}

export function formatTimestamp(iso: string | undefined): string {
  if (!iso) return "-";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return iso;
  return new Date(ts).toISOString().replace("T", " ").slice(0, 19) + " UTC";
}

export function stateLabel(state: string | undefined): string {
  switch (state) {
    case "completed":
      return "Completed";
    case "pending":
      return "Pending";
    case "incomplete":
      return "Incomplete";
    case "failed":
      return "Failed";
    case "superseded":
      return "Superseded";
    case "canceled":
      return "Canceled";
    default:
      return state ?? "Unknown";
  }
}

export function verdictLabel(verdict: string | undefined): string {
  switch (verdict) {
    case "clean":
      return "Clean";
    case "needs_attention":
      return "Needs attention";
    case "unknown":
      return "Unknown";
    default:
      return verdict ?? "Unknown";
  }
}
