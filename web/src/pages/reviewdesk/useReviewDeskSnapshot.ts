import { useCallback, useEffect, useMemo, useState, type Dispatch, type SetStateAction } from "react";
import {
  api,
  type FileReview,
  type Finding,
  type PublishIntent,
  type ReviewNote,
  type Run,
  type SnapshotDiff,
  type SnapshotSinceResponse,
  type SnapshotSummaryResponse,
  type SuppressedFinding,
} from "@/api/client";
import { useEventStream } from "@/lib/useEventStream";
import type { ReviewDeskNotify } from "./helpers";

export interface UseReviewDeskSnapshotParams {
  snapshotId: string;
  workspace: string;
  localMode: boolean;
  localAutoRefresh: boolean;
  onNotify: ReviewDeskNotify;
  onRefreshRevisions?: () => void;
}

export interface ReviewDeskSnapshotState {
  diff: SnapshotDiff | null;
  summary: SnapshotSummaryResponse | null;
  since: SnapshotSinceResponse | null;
  runs: Run[];
  setRuns: Dispatch<SetStateAction<Run[]>>;
  selectedRunId: string;
  setSelectedRunId: Dispatch<SetStateAction<string>>;
  findings: Finding[];
  setFindings: Dispatch<SetStateAction<Finding[]>>;
  suppressed: SuppressedFinding[];
  fileReviews: FileReview[];
  setFileReviews: Dispatch<SetStateAction<FileReview[]>>;
  notes: ReviewNote[];
  setNotes: Dispatch<SetStateAction<ReviewNote[]>>;
  publishIntents: PublishIntent[];
  setPublishIntents: Dispatch<SetStateAction<PublishIntent[]>>;
  selectedFile: string;
  setSelectedFile: Dispatch<SetStateAction<string>>;
  loading: boolean;
  /** Run id whose findings/notes have finished loading into this snapshot state. */
  loadedRunId: string;
  error: string | null;
  activeRun: Run | null;
  checksBusy: boolean;
  checkError: string | null;
  confirmRerun: boolean;
  setConfirmRerun: Dispatch<SetStateAction<boolean>>;
  ignoreReasons: Record<string, string>;
  setIgnoreReasons: Dispatch<SetStateAction<Record<string, string>>>;
  loadSnapshot: (silent?: boolean) => Promise<void>;
  loadRunDetails: (runId: string) => Promise<void>;
  handleRerunChecks: () => Promise<void>;
  handleIgnoreCheck: (checkId: string) => Promise<void>;
}

export function useReviewDeskSnapshot({
  snapshotId,
  workspace,
  localMode,
  localAutoRefresh,
  onNotify,
  onRefreshRevisions,
}: UseReviewDeskSnapshotParams): ReviewDeskSnapshotState {
  const [diff, setDiff] = useState<SnapshotDiff | null>(null);
  const [summary, setSummary] = useState<SnapshotSummaryResponse | null>(null);
  const [since, setSince] = useState<SnapshotSinceResponse | null>(null);
  const [runs, setRuns] = useState<Run[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string>("");
  const [findings, setFindings] = useState<Finding[]>([]);
  const [suppressed, setSuppressed] = useState<SuppressedFinding[]>([]);
  const [fileReviews, setFileReviews] = useState<FileReview[]>([]);
  const [notes, setNotes] = useState<ReviewNote[]>([]);
  const [publishIntents, setPublishIntents] = useState<PublishIntent[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadedRunId, setLoadedRunId] = useState<string>("");
  const [error, setError] = useState<string | null>(null);
  const [checksBusy, setChecksBusy] = useState(false);
  const [checkError, setCheckError] = useState<string | null>(null);
  const [confirmRerun, setConfirmRerun] = useState(false);
  const [ignoreReasons, setIgnoreReasons] = useState<Record<string, string>>({});
  const [selectedFile, setSelectedFile] = useState<string>("");

  const loadSnapshot = useCallback(async (silent = false) => {
    if (!silent) {
      setLoading(true);
      setError(null);
    }
    try {
      const [diffRes, runsRes, frRes, notesRes, sumRes, sinceRes] = await Promise.all([
        api.getSnapshotDiff(snapshotId, workspace),
        api.listRuns(snapshotId, workspace),
        api.listFileReviews(snapshotId, workspace),
        api.listReviewNotes(snapshotId, workspace),
        api.getSnapshotSummary(snapshotId, workspace).catch(() => null),
        api.getSnapshotSinceLastLook(snapshotId, workspace).catch(() => null),
      ]);
      setDiff(diffRes);
      setSummary(sumRes);
      setSince(sinceRes);
      setRuns(runsRes.runs);
      setFileReviews(frRes.fileReviews);
      setNotes(notesRes.notes);
      const firstFile = diffRes.files[0]?.path ?? "";
      setSelectedFile((prev) =>
        prev && diffRes.files.some((f) => f.path === prev) ? prev : firstFile,
      );
      const newestRun = runsRes.runs[0]?.id ?? "";
      setSelectedRunId((prev) =>
        prev && runsRes.runs.some((r) => r.id === prev) ? prev : newestRun,
      );
    } catch (err) {
      if (!silent) setError(err instanceof Error ? err.message : "Failed to load snapshot");
    } finally {
      if (!silent) setLoading(false);
    }
  }, [snapshotId, workspace]);

  useEffect(() => {
    void loadSnapshot();
  }, [loadSnapshot]);

  const loadRunDetails = useCallback(async (runId: string) => {
    if (!runId) {
      setFindings([]);
      setSuppressed([]);
      setPublishIntents([]);
      setLoadedRunId("");
      return;
    }
    try {
      const [fp, pi] = await Promise.all([
        api.listFindings(runId, { workspace, suppressed: true }),
        api.listPublishIntents(runId, workspace),
      ]);
      setFindings(fp.findings);
      setSuppressed(fp.suppressed ?? []);
      setPublishIntents(pi.intents);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to load run findings", "error");
    } finally {
      setLoadedRunId(runId);
    }
  }, [workspace, onNotify]);

  useEffect(() => {
    void loadRunDetails(selectedRunId);
  }, [selectedRunId, loadRunDetails]);

  const activeRun = useMemo(
    () => runs.find((r) => r.id === selectedRunId) ?? runs[0] ?? null,
    [runs, selectedRunId],
  );

  const handleRerunChecks = useCallback(async () => {
    if (!activeRun) return;
    setChecksBusy(true);
    setCheckError(null);
    try {
      await api.rerunRunChecks(activeRun.id, workspace);
      setConfirmRerun(false);
      await loadSnapshot(true);
    } catch (err) {
      setCheckError(err instanceof Error ? err.message : "Failed to re-run checks");
    } finally {
      setChecksBusy(false);
    }
  }, [activeRun, workspace, loadSnapshot]);

  const handleIgnoreCheck = useCallback(
    async (checkId: string) => {
      if (!activeRun) return;
      const reason = (ignoreReasons[checkId] ?? "").trim();
      if (!reason) {
        setCheckError("A reason is required to ignore a check.");
        return;
      }
      setChecksBusy(true);
      setCheckError(null);
      try {
        await api.ignoreRunCheck(activeRun.id, checkId, reason, workspace);
        setIgnoreReasons((prev) => ({ ...prev, [checkId]: "" }));
        await loadSnapshot(true);
      } catch (err) {
        setCheckError(err instanceof Error ? err.message : "Failed to ignore check");
      } finally {
        setChecksBusy(false);
      }
    },
    [activeRun, workspace, ignoreReasons, loadSnapshot],
  );

  // Live invalidation stream while a run is pending or local auto-refresh is on.
  useEventStream({
    workspace,
    active: activeRun?.state === "pending" || Boolean(localMode && localAutoRefresh),
    watch: Boolean(localMode && localAutoRefresh),
    onEvent: (event) => {
      if (event.type === "local.checkout.changed" || event.type === "snapshot.captured") {
        onRefreshRevisions?.();
      }
      const relevant =
        !event.snapshotId ||
        event.snapshotId === snapshotId ||
        event.type === "local.checkout.changed" ||
        event.type === "snapshot.captured" ||
        event.runId === activeRun?.id;
      if (relevant) {
        void loadSnapshot(true);
        if (selectedRunId) void loadRunDetails(selectedRunId);
      }
    },
    onFallback: () => {
      void loadSnapshot(true);
      if (selectedRunId) void loadRunDetails(selectedRunId);
    },
  });

  return {
    diff,
    summary,
    since,
    runs,
    setRuns,
    selectedRunId,
    setSelectedRunId,
    findings,
    setFindings,
    suppressed,
    fileReviews,
    setFileReviews,
    notes,
    setNotes,
    publishIntents,
    setPublishIntents,
    selectedFile,
    setSelectedFile,
    loading,
    loadedRunId,
    error,
    activeRun,
    checksBusy,
    checkError,
    confirmRerun,
    setConfirmRerun,
    ignoreReasons,
    setIgnoreReasons,
    loadSnapshot,
    loadRunDetails,
    handleRerunChecks,
    handleIgnoreCheck,
  };
}
