import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type Dispatch,
  type RefObject,
  type SetStateAction,
} from "react";
import {
  api,
  ApiProblemError,
  type DiffFile,
  type Finding,
  type FindingAudit,
  type SnapshotSinceResponse,
} from "@/api/client";
import type { Decision } from "@/components/Deck";
import type { DiffMode, ReviewAnchor } from "@/components/diff/model";
import { buildEditorUrl, type EditorPrefs } from "@/lib/editorLinks";
import { bySeverity, isDecided, plural } from "@/lib/verdict";
import type { DeskSheetName } from "./DeskSheet";
import type {
  BatchDisposition,
  CreateNoteInput,
  FindingDisposition,
  ReviewDeskNotify,
  TourItem,
} from "./helpers";
import { useReviewDeskNavigation } from "./useReviewDeskNavigation";
import type { ReviewDeskSnapshotState } from "./useReviewDeskSnapshot";

export interface UseReviewDeskControllerParams {
  snapshot: ReviewDeskSnapshotState;
  snapshotId: string;
  workspace: string;
  canReview: boolean;
  canOperate: boolean;
  onNotify: ReviewDeskNotify;
  target?: { file?: string; finding?: string };
  localRoot?: string;
  editorPref: EditorPrefs;
  setDiffMode: (mode: DiffMode) => void;
  setFocusMode: Dispatch<SetStateAction<boolean>>;
  /** Sidebar order (patch or impact), shared with next-unread navigation. */
  orderedFiles: DiffFile[];
}

export interface ReviewDeskController {
  sheet: DeskSheetName | null;
  setSheet: Dispatch<SetStateAction<DeskSheetName | null>>;
  deckOpen: boolean;
  setDeckOpen: Dispatch<SetStateAction<boolean>>;
  selectedFindingId: string | null;
  setSelectedFindingId: Dispatch<SetStateAction<string | null>>;
  highlightedAnchor: ReviewAnchor | null;
  showSuppressed: boolean;
  setShowSuppressed: Dispatch<SetStateAction<boolean>>;
  severityFilter: string;
  setSeverityFilter: Dispatch<SetStateAction<string>>;
  categoryFilter: string;
  setCategoryFilter: Dispatch<SetStateAction<string>>;
  dispositionDraft: FindingDisposition;
  setDispositionDraft: Dispatch<SetStateAction<FindingDisposition>>;
  dispositionNote: string;
  setDispositionNote: Dispatch<SetStateAction<string>>;
  savingDisp: boolean;
  audits: FindingAudit[];
  showAudits: boolean;
  setShowAudits: Dispatch<SetStateAction<boolean>>;
  rerunning: boolean;
  previewLoading: boolean;
  previewPolicyJSON: string;
  setPreviewPolicyJSON: Dispatch<SetStateAction<string>>;
  publishingMode: string | null;
  copiedKey: string | null;
  batchScope: "filter" | "file";
  setBatchScope: Dispatch<SetStateAction<"filter" | "file">>;
  batchConfirm: BatchDisposition | null;
  setBatchConfirm: Dispatch<SetStateAction<BatchDisposition | null>>;
  batchBusy: boolean;
  diffRef: RefObject<HTMLElement | null>;
  navSlide: string;
  selectedFinding: Finding | null;
  findingCategories: string[];
  filteredFindings: Finding[];
  reviewedMap: Map<string, boolean>;
  textFiles: DiffFile[];
  reviewedCount: number;
  since: SnapshotSinceResponse | null;
  changedSince: Set<string>;
  unchangedPrior: Set<string>;
  findingsByFile: Map<string, Finding[]>;
  currentFileObj: DiffFile | null;
  batchCandidates: Finding[];
  editorUrl: string | null;
  tourItems: TourItem[];
  tourAt: number;
  tourItem: TourItem | undefined;
  skipped: Map<string, string>;
  jumpToFinding: (finding: Finding) => void;
  showFindingWhy: (finding: Finding) => void;
  openAskFindingCitation: (findingId: string) => void;
  openAskFileCitation: (path: string, side: "old" | "new", startLine: number, endLine: number) => void;
  saveDisposition: () => Promise<void>;
  decideFinding: (findingId: string, disposition: Decision | "open", quiet?: boolean) => Promise<boolean>;
  toggleFileReviewed: (path: string) => Promise<void>;
  markFolderReviewed: (files: DiffFile[], dir: string) => Promise<void>;
  carryOverUnchanged: () => Promise<void>;
  readAndAdvance: (path: string) => Promise<void>;
  openFile: (path: string) => void;
  selectFile: (path: string) => void;
  handleCreateNote: (input: CreateNoteInput) => Promise<void>;
  handleToggleNoteResolved: (noteId: string, resolved: boolean) => Promise<void>;
  handleRerun: () => Promise<void>;
  handleGeneratePublishPreview: () => Promise<void>;
  handlePublishLive: (mode: "advisory_check" | "review_comment") => Promise<void>;
  handleDownloadExport: (fmt: "sarif" | "markdown" | "json" | "prompt") => Promise<void>;
  copyText: (key: string, text: string) => Promise<void>;
  downloadTextFile: (filename: string, text: string) => void;
  applyBatchDisposition: (disposition: BatchDisposition) => Promise<void>;
  proposeLearnedRule: () => Promise<void>;
  goToStep: (step: number) => void;
}

export function useReviewDeskController({
  snapshot,
  snapshotId,
  workspace,
  canReview,
  canOperate,
  onNotify,
  target,
  localRoot,
  editorPref,
  setDiffMode,
  setFocusMode,
  orderedFiles,
}: UseReviewDeskControllerParams): ReviewDeskController {
  const {
    diff,
    summary,
    since,
    setRuns,
    selectedRunId,
    setSelectedRunId,
    findings,
    setFindings,
    suppressed,
    fileReviews,
    setFileReviews,
    setNotes,
    setPublishIntents,
    selectedFile,
    setSelectedFile,
    activeRun,
    loadRunDetails,
  } = snapshot;

  const [sheet, setSheet] = useState<DeskSheetName | null>(null);
  const [deckOpen, setDeckOpen] = useState(false);
  const [selectedFindingId, setSelectedFindingId] = useState<string | null>(null);
  const [highlightedAnchor, setHighlightedAnchor] = useState<ReviewAnchor | null>(null);
  const [showSuppressed, setShowSuppressed] = useState(false);
  const [severityFilter, setSeverityFilter] = useState<string>("all");
  const [categoryFilter, setCategoryFilter] = useState<string>("all");
  const [dispositionDraft, setDispositionDraft] = useState<FindingDisposition>("open");
  const [dispositionNote, setDispositionNote] = useState("");
  const [savingDisp, setSavingDisp] = useState(false);
  const [audits, setAudits] = useState<FindingAudit[]>([]);
  const [showAudits, setShowAudits] = useState(false);
  const [rerunning, setRerunning] = useState(false);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewPolicyJSON, setPreviewPolicyJSON] = useState("");
  const [publishingMode, setPublishingMode] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [batchScope, setBatchScope] = useState<"filter" | "file">("filter");
  const [batchConfirm, setBatchConfirm] = useState<BatchDisposition | null>(null);
  const [batchBusy, setBatchBusy] = useState(false);
  const [tourIdx, setTourIdx] = useState(0);
  const diffRef = useRef<HTMLElement>(null);

  const selectedFinding = useMemo(
    () => findings.find((f) => f.id === selectedFindingId) ?? null,
    [findings, selectedFindingId],
  );

  useEffect(() => {
    if (!selectedFinding) {
      setAudits([]);
      setShowAudits(false);
      return;
    }
    setDispositionDraft(
      (selectedFinding.disposition as FindingDisposition) || "open",
    );
    setDispositionNote(selectedFinding.dispositionNote ?? "");
    void api
      .listFindingAudits(selectedFinding.id, workspace)
      .then((res) => setAudits(res.audits))
      .catch(() => setAudits([]));
  }, [selectedFinding, workspace]);

  const findingCategories = useMemo(
    () => Array.from(new Set(findings.map((f) => f.category).filter(Boolean))).sort(),
    [findings],
  );

  const filteredFindings = useMemo(() => {
    return findings
      .filter(
        (f) =>
          (severityFilter === "all" || f.severity === severityFilter) &&
          (categoryFilter === "all" || f.category === categoryFilter),
      )
      .sort(bySeverity);
  }, [findings, severityFilter, categoryFilter]);

  const reviewedMap = useMemo(() => {
    const map = new Map<string, boolean>();
    for (const fr of fileReviews) {
      map.set(fr.path, fr.reviewed);
    }
    return map;
  }, [fileReviews]);

  const textFiles = useMemo(() => diff?.files.filter((f) => !f.binary) ?? [], [diff]);
  const reviewedCount = textFiles.filter((f) => reviewedMap.get(f.path)).length;

  const changedSince = useMemo(
    () =>
      new Set(
        (summary?.priorReviewedFiles ?? [])
          .filter((f) => !f.sameDigest && !reviewedMap.get(f.path))
          .map((f) => f.path),
      ),
    [summary, reviewedMap],
  );

  const unchangedPrior = useMemo(
    () =>
      new Set(
        (summary?.priorReviewedFiles ?? [])
          .filter((f) => f.sameDigest && !reviewedMap.get(f.path))
          .map((f) => f.path),
      ),
    [summary, reviewedMap],
  );

  const findingsByFile = useMemo(() => {
    const map = new Map<string, Finding[]>();
    for (const f of findings) {
      const path = f.evidence[0]?.path;
      if (!path) continue;
      map.set(path, [...(map.get(path) ?? []), f]);
    }
    return map;
  }, [findings]);

  async function proposeLearnedRule() {
    if (!selectedFinding || !canReview) return;
    const evPath = selectedFinding.evidence[0]?.path ?? "";
    try {
      const rule = await api.createLearnedRule(
        {
          category: selectedFinding.category,
          pathPattern: evPath,
          reason: dispositionNote.trim() || `Proposed from dismissed finding ${selectedFinding.id}`,
          sourceFindingId: selectedFinding.id,
          proposedBy: "reviewer",
        },
        workspace,
      );
      onNotify(`Proposed rule ${rule.id}. Approve it on the Policy page.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to propose learned rule", "error");
    }
  }

  function jumpToFinding(f: Finding) {
    setSelectedFindingId(f.id);
    const ev = f.evidence[0];
    if (!ev) return;
    setSelectedFile(ev.path);
    setHighlightedAnchor({
      path: ev.path,
      side: ev.side,
      startLine: ev.startLine,
      endLine: ev.endLine,
    });
    setSheet(null);
    setDeckOpen(false);
    requestAnimationFrame(() => {
      const el = document.getElementById(`diff-${ev.side}-${ev.startLine}`);
      el?.scrollIntoView({ behavior: "smooth", block: "center" });
    });
  }

  /** Citation navigation from the grounded Q&A drawer (R30-16). */
  function showFindingWhy(f: Finding) {
    const ev = f.evidence[0];
    setSelectedFindingId(f.id);
    if (ev) {
      setSelectedFile(ev.path);
      setHighlightedAnchor({
        path: ev.path,
        side: ev.side,
        startLine: ev.startLine,
        endLine: ev.endLine,
      });
      requestAnimationFrame(() => {
        const line = document.getElementById(`diff-${ev.side}-${ev.startLine}`);
        line?.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
    if (window.matchMedia("(width < 64rem)").matches) {
      setSheet("evidence");
    }
    setDeckOpen(false);
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        const why = document.querySelector<HTMLElement>('[data-testid="finding-why"]');
        why?.scrollIntoView({ block: "nearest" });
        why?.focus({ preventScroll: true });
      });
    });
  }

  function openAskFindingCitation(findingId: string) {
    const f =
      findings.find((x) => x.id === findingId) ??
      suppressed.map((s) => s.finding).find((x) => x.id === findingId);
    if (f) {
      jumpToFinding(f);
    } else {
      setSelectedFindingId(findingId);
    }
  }

  function openAskFileCitation(path: string, side: "old" | "new", startLine: number, endLine: number) {
    setSheet(null);
    setDeckOpen(false);
    selectFile(path);
    if (startLine > 0) {
      setHighlightedAnchor({ path, side, startLine, endLine: Math.max(endLine, startLine) });
      requestAnimationFrame(() => {
        const el = document.getElementById(`diff-${side}-${startLine}`);
        el?.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
  }

  async function saveDisposition() {
    if (!selectedFinding || !canReview) return;
    setSavingDisp(true);
    try {
      const updated = await api.updateFindingDisposition(
        selectedFinding.id,
        {
          disposition: dispositionDraft,
          note: dispositionNote.trim(),
          actor: "reviewer",
          expectedVersion: selectedFinding.version ?? 1,
        },
        workspace,
      );
      setFindings((prev) => prev.map((f) => (f.id === updated.id ? updated : f)));
      const auditRes = await api.listFindingAudits(updated.id, workspace);
      setAudits(auditRes.audits);
      setShowAudits(true);
      onNotify(`Saved as ${updated.disposition}`, "ok");
    } catch (err) {
      if (err instanceof ApiProblemError && err.status === 409) {
        onNotify("Someone else changed this finding first. Showing their version.", "error");
        void loadRunDetails(selectedRunId);
      } else {
        onNotify(err instanceof Error ? err.message : "Failed to save disposition", "error");
      }
    } finally {
      setSavingDisp(false);
    }
  }

  async function decideFinding(findingId: string, disposition: Decision | "open", quiet = false): Promise<boolean> {
    if (!canReview) return false;
    const targetFinding = findings.find((f) => f.id === findingId);
    if (!targetFinding) return false;
    try {
      const updated = await api.updateFindingDisposition(
        targetFinding.id,
        {
          disposition,
          note: disposition === "open" ? "Decision undone" : `Inline triage: ${disposition}`,
          actor: "reviewer",
          expectedVersion: targetFinding.version ?? 1,
        },
        workspace,
      );
      setFindings((prev) => prev.map((f) => (f.id === updated.id ? updated : f)));
      if (selectedFindingId === updated.id) {
        setDispositionDraft(disposition);
        const auditRes = await api.listFindingAudits(updated.id, workspace);
        setAudits(auditRes.audits);
      }
      if (!quiet) onNotify(`Marked finding ${disposition}`, "ok");
      return true;
    } catch (err) {
      if (err instanceof ApiProblemError && err.status === 409) {
        onNotify("Someone else changed this finding first. Showing their version.", "error");
        void loadRunDetails(selectedRunId);
      } else {
        onNotify(err instanceof Error ? err.message : "Failed to update disposition", "error");
      }
      return false;
    }
  }

  async function toggleFileReviewed(path: string) {
    if (!canReview) return;
    const next = !reviewedMap.get(path);
    const fileDigest = diff?.files.find((f) => f.path === path)?.contentDigest ?? diff?.patchDigest;
    try {
      const saved = await api.upsertFileReview(
        snapshotId,
        { path, reviewed: next, contentDigest: fileDigest, reviewer: "reviewer" },
        workspace,
      );
      setFileReviews((prev) => {
        const others = prev.filter((fr) => fr.path !== path);
        return [...others, saved];
      });
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update file review", "error");
    }
  }

  async function markFolderReviewed(files: DiffFile[], dir: string) {
    if (!canReview) return;
    const targets = files.filter((f) => !f.binary && !reviewedMap.get(f.path));
    if (targets.length === 0) return;
    try {
      const saved = await Promise.all(
        targets.map((f) =>
          api.upsertFileReview(
            snapshotId,
            { path: f.path, reviewed: true, contentDigest: f.contentDigest ?? diff?.patchDigest, reviewer: "reviewer" },
            workspace,
          ),
        ),
      );
      setFileReviews((prev) => {
        const updated = new Set(saved.map((fr) => fr.path));
        return [...prev.filter((fr) => !updated.has(fr.path)), ...saved];
      });
      onNotify(`Marked ${plural(saved.length, "file")} read in ${dir}`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to mark folder read", "error");
    }
  }

  async function carryOverUnchanged() {
    const paths = [...unchangedPrior];
    if (paths.length === 0) return;
    try {
      const saved = await Promise.all(
        paths.map((path) =>
          api.upsertFileReview(
            snapshotId,
            {
              path,
              reviewed: true,
              contentDigest: diff?.files.find((f) => f.path === path)?.contentDigest ?? diff?.patchDigest,
              reviewer: "reviewer",
            },
            workspace,
          ),
        ),
      );
      setFileReviews((prev) => {
        const updated = new Set(saved.map((fr) => fr.path));
        return [...prev.filter((fr) => !updated.has(fr.path)), ...saved];
      });
      onNotify(`Marked ${saved.length} unchanged ${saved.length === 1 ? "file" : "files"} read`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to carry over file reviews", "error");
    }
  }

  /** Marks a file read, then moves to the next one that is not. */
  async function readAndAdvance(path: string) {
    if (!canReview) return;
    const wasRead = reviewedMap.get(path);
    await toggleFileReviewed(path);
    if (wasRead) return;
    const order = orderedFiles.filter((f) => !f.binary);
    const list = order.length > 0 ? order : textFiles;
    const from = list.findIndex((f) => f.path === path);
    const next =
      from < 0
        ? list.find((f) => !reviewedMap.get(f.path) && f.path !== path)
        : [...list.slice(from + 1), ...list.slice(0, from)].find((f) => !reviewedMap.get(f.path));
    if (next) openFile(next.path);
  }

  /** Opens a file from its first line, unless that is already on screen. */
  function openFile(path: string) {
    setSelectedFile(path);
    requestAnimationFrame(() => {
      const el = diffRef.current;
      if (el && el.getBoundingClientRect().top < 100) el.scrollIntoView({ block: "start" });
    });
  }

  async function handleCreateNote(input: CreateNoteInput) {
    if (!canReview) return;
    const created = await api.createReviewNote(
      snapshotId,
      { ...input, author: "reviewer" },
      workspace,
    );
    setNotes((prev) => [...prev, created]);
    onNotify(`Note saved on line ${input.startLine}`, "ok");
  }

  async function handleToggleNoteResolved(noteId: string, resolved: boolean) {
    if (!canReview) return;
    const updated = await api.updateReviewNote(noteId, { resolved }, workspace);
    setNotes((prev) => prev.map((n) => (n.id === updated.id ? updated : n)));
  }

  async function handleRerun(mode: "full" | "quick_checks" = "full") {
    if (!canReview) return;
    setRerunning(true);
    try {
      const run = await api.createRun(snapshotId, workspace, { mode });
      setRuns((prev) => [run, ...prev]);
      setSelectedRunId(run.id);
      onNotify(
        mode === "full"
          ? "Full review started with current providers"
          : "Quick deterministic checks started",
        "ok",
      );
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to trigger review", "error");
    } finally {
      setRerunning(false);
    }
  }

  async function handleGeneratePublishPreview() {
    if (!activeRun || !canReview) return;
    setPreviewLoading(true);
    try {
      const intent = await api.createPublishPreview(activeRun.id, "reviewer", workspace, previewPolicyJSON);
      setPublishIntents((prev) => [intent, ...prev]);
      onNotify("Preview saved. Nothing was posted.", "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Preview unavailable", "error");
    } finally {
      setPreviewLoading(false);
    }
  }

  async function handlePublishLive(mode: "advisory_check" | "review_comment") {
    if (!activeRun || !diff || !canOperate) return;
    setPublishingMode(mode);
    try {
      const intent = await api.publishRun(
        activeRun.id,
        { mode, confirmHeadSha: diff.head, actor: "reviewer" },
        workspace,
      );
      setPublishIntents((prev) => [intent, ...prev]);
      if (intent.state === "pending") {
        onNotify("Publication pending; another request owns the GitHub write.", "ok");
      } else if (intent.state === "unknown") {
        onNotify("Publication outcome unknown; the next attempt reconciles the GitHub marker before writing.", "error");
      } else if (intent.state === "published") {
        onNotify(intent.reconciled ? "Reconciled existing GitHub output." : "Published to GitHub.", "ok");
      } else {
        onNotify(`Publication state: ${intent.state}.`, "error");
      }
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Publish blocked", "error");
    } finally {
      setPublishingMode(null);
    }
  }

  async function handleDownloadExport(fmt: "sarif" | "markdown" | "json" | "prompt") {
    if (!activeRun) return;
    try {
      await api.downloadRunExport(activeRun.id, fmt, workspace);
      onNotify(`Downloaded ${fmt === "prompt" ? "agent prompt" : fmt.toUpperCase()}`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Download failed", "error");
    }
  }

  async function copyText(key: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((prev) => (prev === key ? null : prev)), 1500);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  function downloadTextFile(filename: string, text: string) {
    try {
      const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onNotify(`Downloaded ${filename}`, "ok");
    } catch {
      onNotify("Download failed", "error");
    }
  }

  const currentFileObj = useMemo(
    () => diff?.files.find((f) => f.path === selectedFile) ?? diff?.files[0] ?? null,
    [diff, selectedFile],
  );

  const batchCandidates = useMemo(() => {
    const openFindings = filteredFindings.filter((f) => (f.disposition ?? "open") === "open");
    if (batchScope === "file" && currentFileObj) {
      return openFindings.filter((f) => f.evidence[0]?.path === currentFileObj.path);
    }
    return openFindings;
  }, [filteredFindings, batchScope, currentFileObj]);

  useEffect(() => {
    setBatchConfirm(null);
  }, [batchScope, severityFilter, categoryFilter, selectedFile]);

  async function applyBatchDisposition(disposition: BatchDisposition) {
    if (!canReview || batchCandidates.length === 0) return;
    setBatchBusy(true);
    const targets = batchCandidates;
    const updated: Finding[] = [];
    let failed = 0;
    for (const targetFinding of targets) {
      try {
        const next = await api.updateFindingDisposition(
          targetFinding.id,
          {
            disposition,
            note: `Batch triage: ${disposition}`,
            actor: "reviewer",
            expectedVersion: targetFinding.version ?? 1,
          },
          workspace,
        );
        updated.push(next);
      } catch {
        failed++;
      }
    }
    if (updated.length > 0) {
      const byId = new Map(updated.map((u) => [u.id, u]));
      setFindings((prev) => prev.map((f) => byId.get(f.id) ?? f));
      if (selectedFindingId && byId.has(selectedFindingId)) {
        setDispositionDraft(disposition);
        void api
          .listFindingAudits(selectedFindingId, workspace)
          .then((res) => setAudits(res.audits))
          .catch(() => undefined);
      }
    }
    setBatchConfirm(null);
    setBatchBusy(false);
    if (failed > 0) {
      onNotify(`Batch triaged ${updated.length} findings; ${failed} failed`, "error");
    } else {
      onNotify(`Marked ${updated.length} ${updated.length === 1 ? "finding" : "findings"} ${disposition}`, "ok");
    }
  }

  // "Open in editor" (local mode only): built from the checkout root and the
  // repository-relative path; null hides the action when the root is absent
  // or the path would leave the checkout.
  const editorUrl = useMemo(() => {
    if (!localRoot || !currentFileObj) return null;
    const firstHunk = currentFileObj.hunks[0];
    const line =
      firstHunk && firstHunk.newStart > 0
        ? firstHunk.newStart
        : firstHunk && firstHunk.oldStart > 0
          ? firstHunk.oldStart
          : 1;
    return buildEditorUrl(editorPref, localRoot, currentFileObj.path, line, 1);
  }, [localRoot, currentFileObj, editorPref]);

  const tourItems = useMemo(() => {
    const items: TourItem[] = [];
    for (const f of [...findings].filter((x) => !isDecided(x)).sort(bySeverity)) {
      items.push({
        label: `Decide on this ${f.severity === "info" ? "note" : f.severity}`,
        detail: f.message,
        finding: f,
        filePath: f.evidence[0]?.path,
      });
    }
    for (const file of textFiles) {
      if (!reviewedMap.get(file.path)) {
        items.push({
          label: "Read this file",
          detail: file.path,
          filePath: file.path,
        });
      }
    }
    return items;
  }, [findings, textFiles, reviewedMap]);

  const skipped = useMemo(
    () => new Map((activeRun?.coverage?.skipped ?? []).map((sk) => [sk.path, sk.reason])),
    [activeRun],
  );

  const tourAt = Math.min(tourIdx, tourItems.length - 1);
  const tourItem = tourItems[tourAt];

  function goToStep(step: number) {
    setTourIdx(step);
    const item = tourItems[step];
    if (item?.finding) jumpToFinding(item.finding);
    else if (item?.filePath) setSelectedFile(item.filePath);
  }

  function selectFile(path: string) {
    setSheet(null);
    openFile(path);
  }

  const navSlide = useReviewDeskNavigation({
    diff,
    findings,
    filteredFindings,
    selectedFile,
    setSelectedFile,
    selectedFindingId,
    selectedFinding,
    reviewedMap,
    openFile,
    jumpToFinding,
    showFindingWhy,
    readAndAdvance,
    setDeckOpen,
    setDispositionDraft,
    setDiffMode,
    setFocusMode,
    target,
    snapshotId,
    orderedFiles,
  });

  return {
    sheet,
    setSheet,
    deckOpen,
    setDeckOpen,
    selectedFindingId,
    setSelectedFindingId,
    highlightedAnchor,
    showSuppressed,
    setShowSuppressed,
    severityFilter,
    setSeverityFilter,
    categoryFilter,
    setCategoryFilter,
    dispositionDraft,
    setDispositionDraft,
    dispositionNote,
    setDispositionNote,
    savingDisp,
    audits,
    showAudits,
    setShowAudits,
    rerunning,
    previewLoading,
    previewPolicyJSON,
    setPreviewPolicyJSON,
    publishingMode,
    copiedKey,
    batchScope,
    setBatchScope,
    batchConfirm,
    setBatchConfirm,
    batchBusy,
    diffRef,
    navSlide,
    since,
    selectedFinding,
    findingCategories,
    filteredFindings,
    reviewedMap,
    textFiles,
    reviewedCount,
    changedSince,
    unchangedPrior,
    findingsByFile,
    currentFileObj,
    batchCandidates,
    editorUrl,
    tourItems,
    tourAt,
    tourItem,
    skipped,
    jumpToFinding,
    showFindingWhy,
    openAskFindingCitation,
    openAskFileCitation,
    saveDisposition,
    decideFinding,
    toggleFileReviewed,
    markFolderReviewed,
    carryOverUnchanged,
    readAndAdvance,
    openFile,
    selectFile,
    handleCreateNote,
    handleToggleNoteResolved,
    handleRerun,
    handleGeneratePublishPreview,
    handlePublishLive,
    handleDownloadExport,
    copyText,
    downloadTextFile,
    applyBatchDisposition,
    proposeLearnedRule,
    goToStep,
  };
}
