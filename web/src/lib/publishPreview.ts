import { countPublishMarkers } from "./publishMarkdown.ts";

export function shortHead(value: string | null | undefined): string {
  const trimmed = (value ?? "").trim();
  return trimmed ? trimmed.slice(0, 8) : "unknown";
}

export interface CommitContext {
  reviewedHead: string;
  previousHead: string | null;
  latestHead: string | null;
  hasPrevious: boolean;
  isHistorical: boolean;
  previousSummary: string;
  latestSummary: string;
}

/** Describe the real revision facts available for this snapshot. Missing
 * history is stated plainly, never filled in. */
export function describeCommitContext(input: {
  reviewedHead: string | null | undefined;
  previousHead?: string | null;
  latestHead?: string | null;
}): CommitContext {
  const reviewedHead = (input.reviewedHead ?? "").trim();
  const previousHead = (input.previousHead ?? "").trim() || null;
  const latestHead = (input.latestHead ?? "").trim() || null;
  const hasPrevious = Boolean(previousHead && previousHead !== reviewedHead);
  const isHistorical = Boolean(latestHead && latestHead !== reviewedHead);
  const previousSummary = !previousHead
    ? "No earlier commit is recorded for this pull request."
    : previousHead === reviewedHead
      ? `The previous stored snapshot used the same commit ${shortHead(previousHead)}.`
      : `${shortHead(previousHead)} to ${shortHead(reviewedHead)}.`;
  const latestSummary = !latestHead
    ? "No newer stored commit is recorded for this pull request."
    : isHistorical
      ? `This is an older commit. The latest stored head for this pull request is ${shortHead(latestHead)}.`
      : `This matches the latest stored head ${shortHead(latestHead)}.`;
  return {
    reviewedHead,
    previousHead,
    latestHead,
    hasPrevious,
    isHistorical,
    previousSummary,
    latestSummary,
  };
}

export interface HeadFreshness {
  status: "current" | "stale" | "unknown";
  label: string;
  detail: string;
  previewHead: string | null;
  reviewedHead: string | null;
}

/** Compare a preview's recorded head with the review's head. */
export function describeHeadFreshness(input: {
  previewHead?: string | null;
  reviewedHead?: string | null;
  previousHead?: string | null;
}): HeadFreshness {
  const previewHead = (input.previewHead ?? "").trim() || null;
  const reviewedHead = (input.reviewedHead ?? "").trim() || null;
  const previousHead = (input.previousHead ?? "").trim() || null;
  if (!previewHead && !reviewedHead) {
    return {
      status: "unknown",
      label: "Commit freshness unknown",
      detail: "Neither the preview nor the review records a commit.",
      previewHead: null,
      reviewedHead: null,
    };
  }
  if (!previewHead) {
    return {
      status: "unknown",
      label: "Commit freshness unknown",
      detail: "The preview does not record which commit it was generated for.",
      previewHead: null,
      reviewedHead,
    };
  }
  if (!reviewedHead) {
    return {
      status: "unknown",
      label: "Commit freshness unknown",
      detail: "The review record does not include a commit.",
      previewHead,
      reviewedHead: null,
    };
  }
  if (previewHead === reviewedHead) {
    return {
      status: "current",
      label: "Matches the reviewed commit",
      detail: `Generated for ${shortHead(previewHead)}, the same commit under review.`,
      previewHead,
      reviewedHead,
    };
  }
  const matchesPrevious = Boolean(previousHead && previousHead === previewHead);
  return {
    status: "stale",
    label: "Preview is from a different commit",
    detail: matchesPrevious
      ? `This preview matches the previous head ${shortHead(previewHead)}, not the reviewed head ${shortHead(reviewedHead)}. Write a new preview before publishing.`
      : `Preview head ${shortHead(previewHead)} does not match reviewed head ${shortHead(reviewedHead)}. Write a new preview before publishing.`,
    previewHead,
    reviewedHead,
  };
}

export type GateTone = "ok" | "blocked" | "neutral";

export interface PublishGate {
  key: string;
  label: string;
  value: string;
  tone: GateTone;
  detail?: string;
}

export interface PublishGateModel {
  gates: PublishGate[];
  blockers: string[];
  statusLabel: string;
  statusTone: GateTone;
  canWritePreview: boolean;
  canPublishCheck: boolean;
  canPublishReview: boolean;
}

export interface PublishGateInput {
  publishGloballyEnabled: boolean;
  repoPublishEnabled: boolean;
  autoPublishMode?: string;
  canWriteChecks: boolean;
  canWritePRs: boolean;
  canPreviewPublish: boolean;
  canReview: boolean;
  canOperate: boolean;
  previewLoading: boolean;
  publishingMode: string | null;
  snapshotComplete?: boolean;
  activeRunState?: string;
  runIncompleteReasons?: string[];
  snapshotIncompleteReasons?: string[];
}

function reviewRecordDetail(input: PublishGateInput): string {
  if (input.canPreviewPublish) {
    return "Snapshot capture and a completed review run are available for this commit.";
  }
  const parts: string[] = [];
  if (input.snapshotComplete === false) {
    const reasons = (input.snapshotIncompleteReasons ?? []).filter(Boolean);
    parts.push(reasons.length > 0 ? `Snapshot capture is incomplete (${reasons.join("; ")}).` : "Snapshot capture is incomplete.");
  }
  const state = (input.activeRunState ?? "").trim();
  if (!state) {
    parts.push("No review run is stored for this snapshot.");
  } else if (state !== "completed") {
    const reasons = (input.runIncompleteReasons ?? []).filter(Boolean);
    parts.push(
      `Review run state is ${state}${reasons.length > 0 ? ` (${reasons.join("; ")})` : ""}.`,
    );
  }
  if (parts.length === 0) return "A preview needs a complete capture and a completed review run.";
  return parts.join(" ");
}

/** Turn the real gate inputs into compact, understandable rows without
 * inventing a success state when the review record is missing. */
export function derivePublishGates(input: PublishGateInput): PublishGateModel {
  const recordDetail = reviewRecordDetail(input);
  const gates: PublishGate[] = [
    {
      key: "global",
      label: "Global publishing",
      value: input.publishGloballyEnabled ? "Enabled" : "Shadow mode (blocked)",
      tone: input.publishGloballyEnabled ? "ok" : "blocked",
      detail: input.publishGloballyEnabled
        ? "Global publishing opt-in is set; repository opt-in and write scope are still enforced."
        : "Shadow mode is on, so nothing is posted and publishing stays disabled.",
    },
    {
      key: "repo",
      label: "Repository opt-in",
      value: input.repoPublishEnabled ? "Enabled" : "Disabled",
      tone: input.repoPublishEnabled ? "ok" : "blocked",
    },
    {
      key: "scope",
      label: "Checks / PR scope",
      value: `${input.canWriteChecks ? "checks:write" : "checks:read"} / ${input.canWritePRs ? "pr:write" : "pr:read"}`,
      tone: input.canWriteChecks || input.canWritePRs ? "neutral" : "blocked",
    },
    {
      key: "principal",
      label: "Principal access",
      value: input.canOperate ? "Operate" : "Read-only (operate required)",
      tone: input.canOperate ? "neutral" : "blocked",
    },
    {
      key: "record",
      label: "Review record",
      value: input.canPreviewPublish ? "Complete and matched" : "Incomplete",
      tone: input.canPreviewPublish ? "ok" : "blocked",
      detail: recordDetail,
    },
  ];
  if (input.autoPublishMode) {
    gates.push({
      key: "auto",
      label: "Auto-publish",
      value: input.autoPublishMode,
      tone: "neutral",
    });
  }

  const canWritePreview = input.canReview && input.canPreviewPublish && !input.previewLoading;
  const canPublishCheck =
    input.canOperate &&
    input.publishGloballyEnabled &&
    input.repoPublishEnabled &&
    input.canPreviewPublish &&
    input.canWriteChecks &&
    !input.publishingMode;
  const canPublishReview =
    input.canOperate &&
    input.publishGloballyEnabled &&
    input.repoPublishEnabled &&
    input.canPreviewPublish &&
    input.canWritePRs &&
    !input.publishingMode;

  const anyPublishAllowed = canPublishCheck || canPublishReview;
  const blockers: string[] = [];
  if (!anyPublishAllowed) {
    if (!input.publishGloballyEnabled) blockers.push("Shadow mode is on; global publishing is off.");
    if (!input.repoPublishEnabled) blockers.push("Repository opt-in is off.");
    if (!input.canOperate) blockers.push("Read-only principal: operate permission is required to publish.");
    if (!input.canPreviewPublish) blockers.push(`Review record is not ready. ${recordDetail}`);
    if (!input.canWriteChecks && !input.canWritePRs) {
      blockers.push("GitHub App has no write scope for checks or pull requests.");
    } else if (!input.canWriteChecks) {
      blockers.push("Checks write scope is missing.");
    } else if (!input.canWritePRs) {
      blockers.push("Pull requests write scope is missing.");
    }
    if (input.publishingMode) blockers.push(`A publication is already in progress (${input.publishingMode}).`);
  }

  return {
    gates,
    blockers,
    statusLabel:
      canPublishCheck && canPublishReview
        ? "Live publishing gates open"
        : anyPublishAllowed
          ? "One publish action available"
          : "Publishing blocked",
    statusTone: anyPublishAllowed ? "neutral" : "blocked",
    canWritePreview,
    canPublishCheck,
    canPublishReview,
  };
}

export interface IntentStateNotice {
  tone: "neutral" | "ok" | "warn" | "danger";
  text: string;
}

export function describeIntentState(state: string): IntentStateNotice {
  switch (state) {
    case "previewed":
      return { tone: "neutral", text: "Preview only. Reading, copying or previewing never posts to GitHub." };
    case "pending":
      return {
        tone: "warn",
        text: "Publication pending. Another request owns the GitHub write; this body is not confirmed posted.",
      };
    case "unknown":
      return {
        tone: "warn",
        text: "Publication outcome unknown. The next attempt reconciles the GitHub marker before writing again.",
      };
    case "failed":
      return {
        tone: "danger",
        text: "Publication failed. Review the recorded error before trying again.",
      };
    case "published":
      return { tone: "ok", text: "Published to GitHub." };
    case "superseded":
      return { tone: "neutral", text: "Superseded by a newer publication attempt. This body stays for history." };
    default:
      return { tone: "neutral", text: `Publication state is ${state || "unknown"}.` };
  }
}

export interface BodyCheck {
  canRender: boolean;
  markerCount: number;
  warnings: string[];
}

/** Inspect the untouched preview body for the constraints we promise. */
export function inspectPreviewBody(body: string): BodyCheck {
  const empty = body.trim().length === 0;
  const markerCount = countPublishMarkers(body);
  const warnings: string[] = [];
  if (empty) warnings.push("This preview body is empty; nothing would be rendered.");
  if (markerCount === 0) {
    warnings.push("No publish reconciliation marker was found in this preview body.");
  } else if (markerCount > 1) {
    warnings.push(`Expected one publish reconciliation marker, found ${markerCount}.`);
  }
  return { canRender: !empty, markerCount, warnings };
}
