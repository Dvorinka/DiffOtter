import type { Finding } from "@/api/client";

export type ReviewDeskNotify = (msg: string, kind?: "ok" | "error") => void;

export type LocalCaptureMode = "working_tree" | "staged" | "base";

export type BatchDisposition = "accepted" | "dismissed" | "resolved";

export type FindingDisposition = "open" | "accepted" | "dismissed" | "resolved";

export interface TourItem {
  label: string;
  detail: string;
  finding?: Finding;
  filePath?: string;
}

export interface CreateNoteInput {
  path: string;
  side: "old" | "new";
  startLine: number;
  endLine: number;
  body: string;
}

export function publishIntentLabel(state: string, isLatest: boolean): string {
  switch (state) {
    case "published":
      return "Published";
    case "pending":
      return "Pending publication";
    case "unknown":
      return "Unknown publication outcome";
    case "failed":
      return "Publication failed";
    case "superseded":
      return "Publication superseded";
    default:
      return isLatest ? "Latest preview" : "Earlier preview";
  }
}
