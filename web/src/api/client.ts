import type { components } from "./schema";

export type ServerMeta = components["schemas"]["ServerMeta"];
export type MeResponse = components["schemas"]["MeResponse"];
export type Installation = components["schemas"]["Installation"];
export type InstallationList = components["schemas"]["InstallationList"];
export type Repository = components["schemas"]["Repository"];
export type RepositoryPage = components["schemas"]["RepositoryPage"];
export type PullRequestRevision = components["schemas"]["PullRequestRevision"];
export type PullRequestRevisionPage = components["schemas"]["PullRequestRevisionPage"];
export type Snapshot = components["schemas"]["Snapshot"];
export type SnapshotDiff = components["schemas"]["SnapshotDiff"];
export type DiffFile = components["schemas"]["DiffFile"];
export type DiffHunk = components["schemas"]["DiffHunk"];
export type DiffLine = components["schemas"]["DiffLine"];
export type RibbonFile = components["schemas"]["RibbonFile"];
export type RevisionRibbon = components["schemas"]["RevisionRibbon"];
export type DeliveryInfo = components["schemas"]["DeliveryInfo"];
export type DeliveryList = components["schemas"]["DeliveryList"];
export type Run = components["schemas"]["Run"];
export type RunPage = components["schemas"]["RunPage"];
export type FinishingTouchRecipe = components["schemas"]["FinishingTouchRecipe"];
export type FinishingTouchPatchHunk = components["schemas"]["FinishingTouchPatchHunk"];
export type Finding = components["schemas"]["Finding"];
export type Suggestion = components["schemas"]["Suggestion"];
export type SuppressedFinding = components["schemas"]["SuppressedFinding"];
export type FindingPage = components["schemas"]["FindingPage"];
export type FindingAudit = components["schemas"]["FindingAudit"];
export type FindingAuditList = components["schemas"]["FindingAuditList"];
export type FileReview = components["schemas"]["FileReview"];
export type FileReviewList = components["schemas"]["FileReviewList"];
export type ReviewNote = components["schemas"]["ReviewNote"];
export type ReviewNoteList = components["schemas"]["ReviewNoteList"];
export type PublishIntent = components["schemas"]["PublishIntent"];
export type PublishIntentList = components["schemas"]["PublishIntentList"];
export type AnalyzerInfo = components["schemas"]["AnalyzerInfo"];
export type AnalyzerList = components["schemas"]["AnalyzerList"];
export type PolicyValidateResponse = components["schemas"]["PolicyValidateResponse"];
export type SnapshotSummaryResponse = components["schemas"]["SnapshotSummaryResponse"];
export type SnapshotSinceResponse = components["schemas"]["SnapshotSinceResponse"];
export type SinceFileChange = components["schemas"]["SinceFileChange"];
export type SinceFinding = components["schemas"]["SinceFinding"];
export type MergeRisk = components["schemas"]["MergeRisk"];
export type PreMergeCheckResult = components["schemas"]["PreMergeCheckResult"];
export type ChecksRerunResponse = components["schemas"]["ChecksRerunResponse"];
export type CheckIgnoreResponse = components["schemas"]["CheckIgnoreResponse"];
export type AskRequest = components["schemas"]["AskRequest"];
export type AskResponse = components["schemas"]["AskResponse"];
export type AskCitation = components["schemas"]["AskCitation"];
export type AskHistoryEntry = components["schemas"]["AskHistoryEntry"];
export type PriorReviewedFile = components["schemas"]["PriorReviewedFile"];
export type ChangeStack = components["schemas"]["ChangeStack"];
export type ChangeLayer = components["schemas"]["ChangeLayer"];
export type WorkspaceDigest = components["schemas"]["WorkspaceDigest"];
export type SecurityPostureResponse = components["schemas"]["SecurityPostureResponse"];
export type PostureTopEntry = components["schemas"]["PostureTopEntry"];
export type LearnedRule = components["schemas"]["LearnedRule"];
export type LearnedRuleList = components["schemas"]["LearnedRuleList"];
export type PolicyExplainResponse = components["schemas"]["PolicyExplainResponse"];
export type PolicySuggestionsResponse = components["schemas"]["PolicySuggestionsResponse"];
export type PolicySuggestionsApplyResponse = components["schemas"]["PolicySuggestionsApplyResponse"];
export type PolicySuggestionSetting = components["schemas"]["PolicySuggestionSetting"];
export type PolicyGuidelineFile = components["schemas"]["PolicyGuidelineFile"];
export type LocalRefreshResponse = components["schemas"]["LocalRefreshResponse"];
export type PatchReviewResponse = components["schemas"]["PatchReviewResponse"];
export type IssueRef = components["schemas"]["IssueRef"];
export type ClearSecrets = components["schemas"]["ClearSecrets"];
export type SetupConfig = components["schemas"]["SetupConfigResponse"];
export type SetupConfigUpdate = components["schemas"]["SetupConfigUpdateRequest"];
export type SetupCheck = components["schemas"]["SetupCheck"];
export type SetupVerifyResponse = components["schemas"]["SetupVerifyResponse"];
export type RepoExportBundle = components["schemas"]["RepoExportBundle"];
export type RepoDeleteResponse = components["schemas"]["RepoDeleteResponse"];
export type RetentionPruneResponse = components["schemas"]["RetentionPruneResponse"];
export type StudioSettings = components["schemas"]["StudioSettingsResponse"];
export type StudioEffectiveSettings = components["schemas"]["StudioEffectiveSettings"];
export type StudioOverrideInfo = components["schemas"]["StudioOverrideInfo"];
export type StudioOverrideSummary = components["schemas"]["StudioOverrideSummary"];
export type StudioOverrideResponse = components["schemas"]["StudioOverrideResponse"];
export type StudioDeleteResponse = components["schemas"]["StudioDeleteResponse"];
export type StudioPreviewResponse = components["schemas"]["StudioPreviewResponse"];
export type ReviewLook = components["schemas"]["ReviewLook"];
export type ReviewLookInfo = components["schemas"]["ReviewLookInfo"];
export type ReviewLooks = components["schemas"]["ReviewLooksResponse"];
export type ReviewAppearance = components["schemas"]["StudioOutputAppearance"];
export type StudioRetentionInfo = components["schemas"]["StudioRetentionInfo"];
export type StudioConnectedTools = components["schemas"]["StudioConnectedTools"];
export type WorkspaceRetention = components["schemas"]["WorkspaceRetentionResponse"];
export type QueueFilters = components["schemas"]["QueueFilters"];
export type QueueReason = components["schemas"]["QueueReason"];
export type QueueChecksSummary = components["schemas"]["QueueChecksSummary"];
export type QueueItem = components["schemas"]["QueueItem"];
export type QueueViewInfo = components["schemas"]["QueueViewInfo"];
export type WorkspaceQueueResponse = components["schemas"]["WorkspaceQueueResponse"];
export type QueueViewListResponse = components["schemas"]["QueueViewListResponse"];
export type QueueViewResponse = components["schemas"]["QueueViewResponse"];
export type QueueViewDeleteResponse = components["schemas"]["QueueViewDeleteResponse"];
export type EgressSwitch = components["schemas"]["EgressSwitch"];
export type SovereigntyReport = components["schemas"]["SovereigntyReport"];
export type Problem = components["schemas"]["Problem"];
export type ConnectAgent = components["schemas"]["ConnectAgent"];
export type ConnectAgentListResponse = components["schemas"]["ConnectAgentListResponse"];
export type ConnectAgentCreateRequest = components["schemas"]["ConnectAgentCreateRequest"];
export type ConnectAgentCreateResponse = components["schemas"]["ConnectAgentCreateResponse"];
export type ConnectAgentRevokeResponse = components["schemas"]["ConnectAgentRevokeResponse"];

export interface PilotCompareSummary {
  cases: number;
  comparableCases: number;
  partialCases: number;
  notComparableCases: number;
  matchedAllExact: number;
  matchedAllAnchorVariant: number;
  matchedSome: number;
  missedAll: number;
  unexpectedAll: number;
  mixed: number;
  evidenceLossIssues: number;
  duplicateRows: number;
  engines: number;
  casesWithAdjudication: number;
  casesWithDisagreement: number;
  missingRationale: number;
}

export interface PilotCompareCostEngine {
  engine: string;
  casesIncluded: number;
  costKnown: number;
  costUnknown: number;
  costSum?: number;
  costAverage?: number;
  currency?: string;
  basis: string;
  execMsSum: number;
  execMsAverage: number;
  tokenInSum?: number;
  tokenOutSum?: number;
}

export interface PilotCompareCase {
  caseId: string;
  input: { status: string; documented: boolean; differences?: string[] };
  comparable: boolean;
  partial: boolean;
  reasons?: string[];
  engines: Array<{
    engine: string;
    resultState: string;
    opsStatus: string;
    scorable: boolean;
    scoreReason?: string;
    matched: number;
    missed: number;
    unexpected: number;
    costKnown: boolean;
    basis: string;
    execMs: number;
  }>;
  evidenceLoss?: Array<{ engine: string; kind: string; detail: string }>;
  findings: {
    groups: number;
    matchedAllExact: number;
    matchedAllAnchorVariant: number;
    matchedSome: number;
    missedAll: number;
    unexpectedAll: number;
    mixed: number;
  };
}

export interface PilotCompareReport {
  schemaVersion: number;
  kind: string;
  ledgers: string[];
  summary: PilotCompareSummary;
  cost: {
    comparable: boolean;
    reason?: string;
    basis?: string;
    engines: PilotCompareCostEngine[];
    excludedCases: number;
    limitations?: string[];
  };
  cases: PilotCompareCase[];
  limitations?: string[];
}

export class ApiProblemError extends Error {
  readonly status: number;
  readonly title: string;
  readonly detail: string;
  readonly instance: string;
  readonly problemType: string;

  constructor(problem: Problem) {
    super(`${problem.title}: ${problem.detail}`);
    this.name = "ApiProblemError";
    this.status = problem.status;
    this.title = problem.title;
    this.detail = problem.detail;
    this.instance = problem.instance ?? "";
    this.problemType = problem.type;
  }
}

const TOKEN_STORAGE_KEY = "diffotter-api-token";

export function getStoredToken(): string {
  try {
    return sessionStorage.getItem(TOKEN_STORAGE_KEY) ?? "";
  } catch {
    return "";
  }
}

export function setStoredToken(token: string): void {
  try {
    if (token.trim()) sessionStorage.setItem(TOKEN_STORAGE_KEY, token.trim());
    else sessionStorage.removeItem(TOKEN_STORAGE_KEY);
  } catch {
    // ignore storage errors
  }
}

function authHeaders(init?: HeadersInit): Headers {
  const headers = new Headers(init);
  const tok = getStoredToken();
  if (tok && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${tok}`);
  }
  return headers;
}

// readCSRFCookie reads the double-submit CSRF cookie set at OIDC login.
// The cookie is intentionally not HttpOnly so the SPA can echo it back in
// the X-CSRF-Token header for cookie-authenticated unsafe requests.
function readCSRFCookie(): string {
  if (typeof document === "undefined") return "";
  const match = document.cookie.match(/(?:^|;\s*)diffotter_csrf=([^;]*)/);
  return match?.[1] ? decodeURIComponent(match[1]) : "";
}

const CSRF_SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = authHeaders(init?.headers);
  if (init?.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  // Attach the double-submit CSRF token whenever the cookie is present on an
  // unsafe method. The server may fall back to session authentication even
  // when a stale bearer token is still stored (for example after revocation).
  const method = (init?.method ?? "GET").toUpperCase();
  if (!CSRF_SAFE_METHODS.has(method) && !headers.has("X-CSRF-Token")) {
    const csrf = readCSRFCookie();
    if (csrf) {
      headers.set("X-CSRF-Token", csrf);
    }
  }
  const resp = await fetch(path, { ...init, headers });
  if (!resp.ok) {
    if (resp.status === 401 && typeof window !== "undefined") {
      window.dispatchEvent(new Event("diffotter:unauthorized"));
    }
    const contentType = resp.headers.get("Content-Type") ?? "";
    if (contentType.includes("json")) {
      const payload = (await resp.json()) as Partial<Problem>;
      if (typeof payload.status === "number" && typeof payload.title === "string") {
        throw new ApiProblemError({
          type: payload.type ?? "about:blank",
          title: payload.title,
          status: payload.status,
          detail: payload.detail ?? resp.statusText,
          instance: payload.instance ?? path,
        });
      }
    }
    throw new ApiProblemError({
      type: "about:blank",
      title: resp.statusText || "Request Failed",
      status: resp.status,
      detail: `HTTP ${resp.status} for ${path}`,
      instance: path,
    });
  }
  if (resp.status === 204) {
    return undefined as T;
  }
  return (await resp.json()) as T;
}

function withQuery(path: string, params: Record<string, string | number | boolean | undefined>): string {
  const qs = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") {
      qs.set(key, String(value));
    }
  }
  const encoded = qs.toString();
  return encoded ? `${path}?${encoded}` : path;
}

export const api = {
  meta: () => request<ServerMeta>("/v1/meta"),
  me: () => request<MeResponse>("/v1/me"),
  oidcLogout: () => request<void>("/v1/auth/oidc/logout", { method: "POST" }),
  listInstallations: (workspace?: string) =>
    request<InstallationList>(withQuery("/v1/installations", { workspace })),
  listRepositories: (workspace?: string) =>
    request<RepositoryPage>(withQuery("/v1/repos", { workspace })),
  listPullRevisions: (
    owner: string,
    repo: string,
    opts?: { workspace?: string; state?: string; complete?: boolean; limit?: number },
  ) =>
    request<PullRequestRevisionPage>(
      withQuery(`/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls`, {
        workspace: opts?.workspace,
        state: opts?.state,
        complete: opts?.complete,
        limit: opts?.limit ?? 100,
      }),
    ),
  getSnapshot: (snapshotId: string, workspace?: string) =>
    request<Snapshot>(withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}`, { workspace })),
  getSnapshotSinceLastLook: (snapshotId: string, workspace?: string) =>
    request<SnapshotSinceResponse>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/since-last-look`, { workspace }),
    ),
  getSnapshotDiff: (snapshotId: string, workspace?: string) =>
    request<SnapshotDiff>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/diff`, { workspace }),
    ),
  listRuns: (snapshotId: string, workspace?: string) =>
    request<RunPage>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/runs`, { workspace, limit: 50 }),
    ),
  createRun: (snapshotId: string, workspace?: string) =>
    request<Run>(withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/runs`, { workspace }), {
      method: "POST",
    }),
  listFindings: (
    runId: string,
    opts?: { workspace?: string; suppressed?: boolean; severity?: string },
  ) =>
    request<FindingPage>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/findings`, {
        workspace: opts?.workspace,
        suppressed: opts?.suppressed,
        severity: opts?.severity,
        limit: 100,
      }),
    ),
  updateFindingDisposition: (
    findingId: string,
    body: {
      disposition: "open" | "accepted" | "dismissed" | "resolved";
      note?: string;
      actor?: string;
      expectedVersion?: number;
    },
    workspace?: string,
  ) =>
    request<Finding>(withQuery(`/v1/findings/${encodeURIComponent(findingId)}`, { workspace }), {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  listFindingAudits: (findingId: string, workspace?: string) =>
    request<FindingAuditList>(
      withQuery(`/v1/findings/${encodeURIComponent(findingId)}/audits`, { workspace }),
    ),
  listFileReviews: (snapshotId: string, workspace?: string) =>
    request<FileReviewList>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/file-reviews`, { workspace }),
    ),
  upsertFileReview: (
    snapshotId: string,
    body: { path: string; reviewed: boolean; contentDigest?: string; reviewer?: string },
    workspace?: string,
  ) =>
    request<FileReview>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/file-reviews`, { workspace }),
      { method: "PUT", body: JSON.stringify(body) },
    ),
  listReviewNotes: (snapshotId: string, workspace?: string) =>
    request<ReviewNoteList>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/notes`, { workspace }),
    ),
  createReviewNote: (
    snapshotId: string,
    body: {
      path: string;
      side: "old" | "new";
      startLine: number;
      endLine: number;
      author?: string;
      body: string;
    },
    workspace?: string,
  ) =>
    request<ReviewNote>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/notes`, { workspace }),
      { method: "POST", body: JSON.stringify(body) },
    ),
  updateReviewNote: (
    noteId: string,
    body: { body?: string; resolved?: boolean },
    workspace?: string,
  ) =>
    request<ReviewNote>(withQuery(`/v1/notes/${encodeURIComponent(noteId)}`, { workspace }), {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  createPublishPreview: (runId: string, actor = "reviewer", workspace?: string, policyJson?: string) =>
    request<PublishIntent>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/publish-preview`, { workspace }),
      { method: "POST", body: JSON.stringify({ actor, ...(policyJson?.trim() ? { policyJson } : {}) }) },
    ),
  listPublishIntents: (runId: string, workspace?: string) =>
    request<PublishIntentList>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/publish-intents`, { workspace }),
    ),
  rerunRunChecks: (runId: string, workspace?: string, policyJson?: string) =>
    request<ChecksRerunResponse>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/checks/rerun`, { workspace }),
      { method: "POST", body: JSON.stringify(policyJson?.trim() ? { policyJson } : {}) },
    ),
  ignoreRunCheck: (runId: string, checkId: string, reason: string, workspace?: string) =>
    request<CheckIgnoreResponse>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/checks/${encodeURIComponent(checkId)}/ignore`, { workspace }),
      { method: "POST", body: JSON.stringify({ reason }) },
    ),
  askRun: (runId: string, body: AskRequest, workspace?: string) =>
    request<AskResponse>(withQuery(`/v1/runs/${encodeURIComponent(runId)}/ask`, { workspace }), {
      method: "POST",
      body: JSON.stringify(body),
    }),
  listAnalyzers: () => request<AnalyzerList>("/v1/policy/analyzers"),
  validatePolicy: (body: { policyJson: string; testCategory?: string; testPath?: string }) =>
    request<PolicyValidateResponse>("/v1/policy/validate", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  getSnapshotSummary: (snapshotId: string, workspace?: string) =>
    request<SnapshotSummaryResponse>(
      withQuery(`/v1/snapshots/${encodeURIComponent(snapshotId)}/summary`, { workspace }),
    ),
  getWorkspaceDigest: (workspace?: string, from?: string, to?: string) =>
    request<WorkspaceDigest>(withQuery("/v1/workspace/digest", { workspace, from, to })),
  getWorkspaceSecurityPosture: (workspace?: string, from?: string, to?: string, repository?: string) =>
    request<SecurityPostureResponse>(withQuery("/v1/workspace/security-posture", { workspace, from, to, repository })),
  getRepoSecurityPosture: (owner: string, repo: string, workspace?: string, from?: string, to?: string) =>
    request<SecurityPostureResponse>(
      withQuery(`/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/security-posture`, { workspace, from, to }),
    ),
  listLearnedRules: (workspace?: string) =>
    request<LearnedRuleList>(withQuery("/v1/policy/learnings", { workspace })),
  createLearnedRule: (
    body: {
      repositoryId?: string;
      category: string;
      pathPattern?: string;
      reason: string;
      sourceFindingId?: string;
      proposedBy?: string;
    },
    workspace?: string,
  ) =>
    request<LearnedRule>(withQuery("/v1/policy/learnings", { workspace }), {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateLearnedRule: (
    ruleId: string,
    body: { status: "proposed" | "approved" | "revoked"; reviewedBy?: string },
    workspace?: string,
  ) =>
    request<LearnedRule>(withQuery(`/v1/policy/learnings/${encodeURIComponent(ruleId)}`, { workspace }), {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  explainPolicy: (layers: Array<{ scope: string; source?: string; policyJson: string }>) =>
    request<PolicyExplainResponse>("/v1/policy/explain", {
      method: "POST",
      body: JSON.stringify({ layers }),
    }),
  getPolicySuggestions: () => request<PolicySuggestionsResponse>("/v1/policy/suggestions"),
  applyPolicySuggestions: (confirm: boolean) =>
    request<PolicySuggestionsApplyResponse>("/v1/policy/suggestions/apply", {
      method: "POST",
      body: JSON.stringify({ confirm }),
    }),
  comparePilotLedgers: (ledgers: Array<{ name: string; content: string }>) =>
    request<PilotCompareReport>("/v1/pilot/compare", {
      method: "POST",
      body: JSON.stringify({ ledgers }),
    }),
  refreshLocal: (opts?: { mode?: "working_tree" | "staged" | "base"; baseRef?: string }) =>
    request<LocalRefreshResponse>("/v1/local/refresh", {
      method: "POST",
      body: opts ? JSON.stringify(opts) : undefined,
    }),
  reviewPatch: (body: { patch: string; policyJson?: string }) =>
    request<PatchReviewResponse>("/v1/review/patch", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  exportRunUrl: (runId: string, format: "sarif" | "markdown" | "json" | "prompt", workspace?: string) =>
    withQuery(`/v1/runs/${encodeURIComponent(runId)}/export`, { format, workspace }),
  downloadRunExport: async (runId: string, format: "sarif" | "markdown" | "json" | "prompt", workspace?: string) => {
    const url = withQuery(`/v1/runs/${encodeURIComponent(runId)}/export`, { format, workspace });
    const resp = await fetch(url, { headers: authHeaders() });
    if (!resp.ok) {
      throw new Error(`Export failed (HTTP ${resp.status})`);
    }
    const blob = await resp.blob();
    const ext = format === "sarif" ? "sarif.json" : format === "markdown" ? "md" : format === "prompt" ? "prompt.md" : "json";
    const objUrl = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = objUrl;
    a.download = `diffotter-${runId}.${ext}`;
    a.click();
    URL.revokeObjectURL(objUrl);
  },
  listDeliveries: (workState?: string) =>
    request<DeliveryList>(withQuery("/v1/deliveries", { workState })),
  updateRepository: (owner: string, repo: string, publishEnabled: boolean, workspace?: string) =>
    request<Repository>(
      withQuery(`/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, { workspace }),
      { method: "PATCH", body: JSON.stringify({ publishEnabled }) },
    ),
  getSetup: () => request<SetupConfig>("/v1/setup"),
  putSetup: (body: SetupConfigUpdate) =>
    request<SetupVerifyResponse>("/v1/setup", { method: "POST", body: JSON.stringify(body) }),
  verifySetup: () => request<SetupVerifyResponse>("/v1/setup/verify", { method: "POST" }),
  downloadRepoExport: async (owner: string, repo: string, workspace?: string) => {
    const url = withQuery(
      `/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/export`,
      { workspace },
    );
    const resp = await fetch(url, { headers: authHeaders() });
    if (!resp.ok) {
      throw new Error(`Repository export failed (HTTP ${resp.status})`);
    }
    const blob = await resp.blob();
    const objUrl = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = objUrl;
    a.download = `diffotter-repo-export-${owner}-${repo}.json`;
    a.click();
    URL.revokeObjectURL(objUrl);
  },
  deleteRepoData: (owner: string, repo: string, confirmRepo: string, workspace?: string) =>
    request<RepoDeleteResponse>(
      withQuery(`/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/data`, { workspace }),
      { method: "DELETE", body: JSON.stringify({ confirmRepo }) },
    ),
  pruneRetention: (olderThan: string, apply: boolean) =>
    request<RetentionPruneResponse>("/v1/admin/retention/prune", {
      method: "POST",
      body: JSON.stringify({ olderThan, apply }),
    }),
  getSovereignty: () => request<SovereigntyReport>("/v1/system/sovereignty"),
  getStudioSettings: (workspace: string, repository?: string) =>
    request<StudioSettings>(withQuery("/v1/settings/studio", { workspace, repository })),
  putStudioOverride: (body: { workspace: string; repository?: string; policyJson: string }) =>
    request<StudioOverrideResponse>("/v1/settings/studio", {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deleteStudioOverride: (workspace: string, repository?: string) =>
    request<StudioDeleteResponse>(withQuery("/v1/settings/studio", { workspace, repository }), {
      method: "DELETE",
    }),
  previewStudio: (body: { workspace: string; repository?: string; policyJson: string; runId?: string; example?: "findings" | "clean" | "partial" }) =>
    request<StudioPreviewResponse>("/v1/settings/studio/preview", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  getReviewLooks: (workspace: string) => request<ReviewLooks>(withQuery("/v1/settings/looks", { workspace })),
  saveReviewLook: (body: { workspace: string; name: string; appearance: ReviewAppearance }) =>
    request<ReviewLookInfo>("/v1/settings/looks", { method: "POST", body: JSON.stringify(body) }),
  deleteReviewLook: (id: string, workspace: string) =>
    request<{ deleted: boolean }>(withQuery(`/v1/settings/looks/${encodeURIComponent(id)}`, { workspace }), { method: "DELETE" }),
  getWorkspaceRetention: (workspace?: string) =>
    request<WorkspaceRetention>(withQuery("/v1/workspace/retention", { workspace })),
  getWorkspaceQueue: (
    workspace?: string,
    opts?: {
      state?: string;
      minRiskLevel?: number;
      riskLevel?: number;
      repository?: string;
      authorAssociation?: string;
      asOf?: string;
      view?: string;
    },
  ) =>
    request<WorkspaceQueueResponse>(
      withQuery("/v1/workspace/queue", {
        workspace,
        state: opts?.state,
        minRiskLevel: opts?.minRiskLevel,
        riskLevel: opts?.riskLevel,
        repository: opts?.repository,
        authorAssociation: opts?.authorAssociation,
        asOf: opts?.asOf,
        view: opts?.view,
      }),
    ),
  listQueueViews: (workspace?: string) =>
    request<QueueViewListResponse>(withQuery("/v1/workspace/queue/views", { workspace })),
  createQueueView: (workspace: string, body: { name: string; filters?: QueueFilters }) =>
    request<QueueViewResponse>(withQuery("/v1/workspace/queue/views", { workspace }), {
      method: "POST",
      body: JSON.stringify(body),
    }),
  deleteQueueView: (workspace: string, viewId: string) =>
    request<QueueViewDeleteResponse>(
      withQuery(`/v1/workspace/queue/views/${encodeURIComponent(viewId)}`, { workspace }),
      { method: "DELETE" },
    ),
  setWorkspaceRetention: (workspace: string, retentionDays: number | null) =>
    request<WorkspaceRetention>(withQuery("/v1/workspace/retention", { workspace }), {
      method: "PUT",
      body: JSON.stringify({ retentionDays }),
    }),
  publishRun: (
    runId: string,
    body: { mode: "advisory_check" | "review_comment"; confirmHeadSha: string; actor?: string },
    workspace?: string,
  ) =>
    request<PublishIntent>(
      withQuery(`/v1/runs/${encodeURIComponent(runId)}/publish`, { workspace }),
      { method: "POST", body: JSON.stringify(body) },
    ),
  listConnectAgents: (workspace?: string) =>
    request<ConnectAgentListResponse>(withQuery("/v1/connect/agents", { workspace })),
  createConnectAgent: (body: ConnectAgentCreateRequest) =>
    request<ConnectAgentCreateResponse>("/v1/connect/agents", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  revokeConnectAgent: (agentId: string, confirm: boolean, workspace?: string) =>
    request<ConnectAgentRevokeResponse>(
      withQuery(`/v1/connect/agents/${encodeURIComponent(agentId)}`, { confirm, workspace }),
      { method: "DELETE" },
    ),
};
