import type { Finding, PullRequestRevision } from "@/api/client";
import { asSentence } from "@/lib/utils";

export type Tone = "needs-you" | "machine" | "settled";

export interface VerdictLine {
  tone: Tone;
  /** The one thing to know. */
  headline: string;
  /** What to do about it. */
  detail: string;
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** Someone has said what this finding is. An accepted one is still a real problem, but no longer waits on a decision. */
export function isDecided(f: Pick<Finding, "disposition">): boolean {
  return (f.disposition ?? "open") !== "open";
}

/** Nothing more to do about it, so it can fade back. */
export function isSettled(f: Pick<Finding, "disposition">): boolean {
  return f.disposition === "dismissed" || f.disposition === "resolved";
}

const SEVERITY_RANK: Record<string, number> = { error: 0, warning: 1, info: 2 };

export function bySeverity(a: Finding, b: Finding): number {
  return (SEVERITY_RANK[a.severity] ?? 3) - (SEVERITY_RANK[b.severity] ?? 3);
}

function countPhrase(findings: Finding[]): string {
  const n = (sev: string) => findings.filter((f) => f.severity === sev).length;
  const parts = [
    n("error") ? plural(n("error"), "error") : "",
    n("warning") ? plural(n("warning"), "warning") : "",
    n("info") ? plural(n("info"), "note") : "",
  ].filter(Boolean);
  return parts.length > 1 ? `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}` : (parts[0] ?? "");
}

/** Says a run's outcome as a sentence. Anything short of a complete, clean run never reads as approval. */
export function describeRun(input: {
  state?: string;
  verdict?: string;
  complete: boolean;
  reason?: string;
  findings: Finding[];
  /** Leave out when it is not known; the sentence then makes no claim about it. */
  unread?: number;
}): VerdictLine {
  const { state, verdict, complete, findings, unread } = input;
  const reason = asSentence(input.reason);
  const files =
    unread === undefined ? "" : unread === 0 ? "Every file is read." : `${plural(unread, "file")} left to read.`;
  if (state === "pending") {
    return { tone: "machine", headline: "The run has not finished.", detail: "Findings appear here when it does." };
  }
  if (state === "superseded") {
    return { tone: "settled", headline: "A newer commit replaced this snapshot.", detail: "It stays here as history." };
  }
  if (state === "canceled") {
    return { tone: "settled", headline: "This run was canceled.", detail: reason || "Rerun it to get a verdict." };
  }
  if (state === "failed") {
    return { tone: "needs-you", headline: "The run failed, so there is no verdict.", detail: reason || "Rerun it when the cause is fixed." };
  }
  if (!complete || state === "incomplete") {
    return { tone: "needs-you", headline: "Part of this patch was not captured, so it cannot pass.", detail: reason || "Capture it again or read it by hand." };
  }
  if (!state) {
    return { tone: "machine", headline: "No run yet.", detail: "Start one to check this patch." };
  }
  const open = findings.filter((f) => !isDecided(f));
  if (open.length > 0) {
    const where = new Set(open.map((f) => f.evidence[0]?.path)).size;
    return {
      tone: verdict === "needs_attention" ? "needs-you" : "settled",
      headline: `${countPhrase(open)} in ${plural(where, "file")} ${open.length === 1 ? "needs" : "need"} a decision.`,
      detail: files,
    };
  }
  if (findings.length > 0) {
    return { tone: "settled", headline: "Every finding has a decision.", detail: files };
  }
  if (verdict === "needs_attention") {
    return { tone: "needs-you", headline: "Findings need a decision.", detail: files };
  }
  if (verdict === "clean") {
    return { tone: "settled", headline: "Nothing found in a complete capture.", detail: files };
  }
  return { tone: "needs-you", headline: "The run finished without a verdict.", detail: files };
}

export type Lane = "you" | "machine" | "settled";

export function laneOf(rev: PullRequestRevision): Lane {
  const st = rev.latestRun?.state;
  if (st === "superseded" || st === "canceled") return "settled";
  if (st === "pending" || !st) return "machine";
  if (st === "completed" && rev.latestRun?.verdict === "clean" && rev.complete) return "settled";
  return "you";
}
