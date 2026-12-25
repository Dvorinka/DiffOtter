import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, Check, ChevronDown, ChevronRight, Copy, Download, Ellipsis, ExternalLink, Info, Link2, List, Maximize2, Minimize2, RotateCw, Search, X } from "lucide-react";
import {
  api,
  ApiProblemError,
  type FileReview,
  type FinishingTouchRecipe,
  type Finding,
  type FindingAudit,
  type Installation,
  type PublishIntent,
  type PullRequestRevision,
  type Repository,
  type ReviewNote,
  type Run,
  type SnapshotDiff,
  type SnapshotSummaryResponse,
  type SuppressedFinding,
} from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogDescription, DialogHeader, DialogTitle, SheetContent } from "@/components/ui/dialog";
import { Alert, Input, SelectField, Skeleton, Textarea } from "@/components/ui/primitives";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ChangeFlowDiagram } from "@/components/ChangeFlowDiagram";
import { ChangeStackPane } from "@/components/ChangeStackPane";
import { AskDrawer } from "@/components/AskDrawer";
import { Current, CurrentLegend, PatchGlyph, RiverBank } from "@/components/Current";
import { Deck, type Decision } from "@/components/Deck";
import { DiffViewer } from "@/components/DiffViewer";
import { EmptyState, Segmented } from "@/components/Page";
import { Churn, DispositionBadge, RiskMeter, SeverityBadge } from "@/components/StatusBadges";
import { useDisplayPrefs } from "@/lib/prefs";
import { buildEditorUrl } from "@/lib/editorLinks";
import { useNarrow } from "@/lib/useNarrow";
import { asSentence, cn, formatTimestamp, shortSha, stateLabel } from "@/lib/utils";
import { bySeverity, describeRun, isDecided, isSettled, plural } from "@/lib/verdict";

function publishIntentLabel(state: string, isLatest: boolean): string {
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

interface ReviewDeskPageProps {
  repoFullName: string;
  snapshotId: string;
  /** From a deep link: open on this file or finding. */
  target?: { file?: string; finding?: string };
  allRevisions: PullRequestRevision[];
  workspace: string;
  onBack: () => void;
  onSelectSnapshot: (snapshotId: string) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenPolicy?: () => void;
  localMode?: boolean;
  /** Absolute checkout root from /v1/meta; only present in local mode on loopback. */
  localRoot?: string;
  publishGloballyEnabled?: boolean;
  repoPublishEnabled?: boolean;
  autoPublishMode?: string;
  installations?: Installation[];
  repoObj?: Repository;
  canReview?: boolean;
  canOperate?: boolean;
}

export function ReviewDeskPage({
  repoFullName,
  snapshotId,
  target,
  allRevisions,
  workspace,
  onBack,
  onSelectSnapshot,
  onNotify,
  onOpenPolicy,
  localMode = false,
  localRoot,
  publishGloballyEnabled = false,
  repoPublishEnabled = false,
  autoPublishMode,
  installations = [],
  repoObj,
  canReview = true,
  canOperate = true,
}: ReviewDeskPageProps): React.ReactElement {
  const narrow = useNarrow();
  const [diff, setDiff] = useState<SnapshotDiff | null>(null);
  const [summary, setSummary] = useState<SnapshotSummaryResponse | null>(null);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [focusMode, setFocusMode] = useState(false);
  const [walkthroughTab, setWalkthroughTab] = useState<"summary" | "flow" | "stack" | null>(null);
  const [stackLayer, setStackLayer] = useState<string>("");
  const [explainOpen, setExplainOpen] = useState(false);
  const [subsystemFilter, setSubsystemFilter] = useState<string>("");
  const [runs, setRuns] = useState<Run[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string>("");
  const [findings, setFindings] = useState<Finding[]>([]);
  const [suppressed, setSuppressed] = useState<SuppressedFinding[]>([]);
  const [fileReviews, setFileReviews] = useState<FileReview[]>([]);
  const [notes, setNotes] = useState<ReviewNote[]>([]);
  const [publishIntents, setPublishIntents] = useState<PublishIntent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [selectedFile, setSelectedFile] = useState<string>("");
  const [fileQuery, setFileQuery] = useState<string>("");
  const [hideReviewed, setHideReviewed] = useState<boolean>(false);
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(new Set());
  const [prefs, updatePrefs] = useDisplayPrefs();
  const diffMode = prefs.diffMode;
  const setDiffMode = useCallback((mode: "unified" | "split") => updatePrefs({ diffMode: mode }), [updatePrefs]);
  const [inspectorTab, setInspectorTab] = useState<"findings" | "tour" | "run">("findings");
  /** Below the desktop layout the rails become sheets. */
  const [sheet, setSheet] = useState<"files" | "evidence" | "about" | null>(null);
  const [deckOpen, setDeckOpen] = useState(false);
  const [nav, setNav] = useState({ path: "", slide: "" });
  const diffRef = useRef<HTMLElement>(null);
  const swipe = useRef<{ x: number; y: number } | null>(null);
  const landed = useRef("");
  const [showSuppressed, setShowSuppressed] = useState(false);
  const [severityFilter, setSeverityFilter] = useState<string>("all");
  const [selectedFindingId, setSelectedFindingId] = useState<string | null>(null);
  const [highlightedAnchor, setHighlightedAnchor] = useState<{
    path: string;
    side: "old" | "new";
    startLine: number;
    endLine: number;
  } | null>(null);
  const [tourIdx, setTourIdx] = useState(0);

  const [dispositionDraft, setDispositionDraft] = useState<"open" | "accepted" | "dismissed" | "resolved">("open");
  const [dispositionNote, setDispositionNote] = useState("");
  const [savingDisp, setSavingDisp] = useState(false);
  const [audits, setAudits] = useState<FindingAudit[]>([]);
  const [showAudits, setShowAudits] = useState(false);

  const [rerunning, setRerunning] = useState(false);
  const [askOpen, setAskOpen] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewPolicyJSON, setPreviewPolicyJSON] = useState("");
  const [publishingMode, setPublishingMode] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [checksBusy, setChecksBusy] = useState(false);
  const [checkError, setCheckError] = useState<string | null>(null);
  const [confirmRerun, setConfirmRerun] = useState(false);
  const [ignoreReasons, setIgnoreReasons] = useState<Record<string, string>>({});

  const revisionMeta = useMemo(
    () => allRevisions.find((r) => r.snapshotId === snapshotId),
    [allRevisions, snapshotId],
  );

  const siblingRevisions = useMemo(() => {
    if (!revisionMeta) return [];
    return [...allRevisions]
      .filter((r) => r.pullRequestNumber === revisionMeta.pullRequestNumber)
      .sort((a, b) => Date.parse(b.createdAt ?? "") - Date.parse(a.createdAt ?? ""));
  }, [allRevisions, revisionMeta]);

  const latestSibling = siblingRevisions[0];
  const isHistorical = Boolean(latestSibling && latestSibling.snapshotId !== snapshotId);

  const loadSnapshot = useCallback(async (silent = false) => {
    if (!silent) {
      setLoading(true);
      setError(null);
    }
    try {
      const [diffRes, runsRes, frRes, notesRes, sumRes] = await Promise.all([
        api.getSnapshotDiff(snapshotId, workspace),
        api.listRuns(snapshotId, workspace),
        api.listFileReviews(snapshotId, workspace),
        api.listReviewNotes(snapshotId, workspace),
        api.getSnapshotSummary(snapshotId, workspace).catch(() => null),
      ]);
      setDiff(diffRes);
      setSummary(sumRes);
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

  // Auto-poll silently while the active run is still pending and the tab is visible.
  useEffect(() => {
    if (activeRun?.state !== "pending") return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadSnapshot(true);
    }, 4000);
    return () => window.clearInterval(timer);
  }, [activeRun?.state, loadSnapshot]);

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
      (selectedFinding.disposition as "open" | "accepted" | "dismissed" | "resolved") || "open",
    );
    setDispositionNote(selectedFinding.dispositionNote ?? "");
    void api
      .listFindingAudits(selectedFinding.id, workspace)
      .then((res) => setAudits(res.audits))
      .catch(() => setAudits([]));
  }, [selectedFinding, workspace]);

  const filteredFindings = useMemo(() => {
    return findings.filter((f) => severityFilter === "all" || f.severity === severityFilter).sort(bySeverity);
  }, [findings, severityFilter]);

  const reviewedMap = useMemo(() => {
    const map = new Map<string, boolean>();
    for (const fr of fileReviews) {
      map.set(fr.path, fr.reviewed);
    }
    return map;
  }, [fileReviews]);

  const textFiles = useMemo(() => diff?.files.filter((f) => !f.binary) ?? [], [diff]);
  const reviewedCount = textFiles.filter((f) => reviewedMap.get(f.path)).length;

  const groupedFiles = useMemo(() => {
    const q = fileQuery.trim().toLowerCase();
    const groups = new Map<string, typeof diff extends null ? never[] : NonNullable<typeof diff>["files"]>();
    for (const f of diff?.files ?? []) {
      if (hideReviewed && !f.binary && reviewedMap.get(f.path)) continue;
      if (q && !f.path.toLowerCase().includes(q)) continue;
      const parts = f.path.split("/");
      const subName = parts.length <= 1 ? "root" : parts.length === 2 ? (parts[0] ?? "root") : `${parts[0]}/${parts[1]}`;
      if (subsystemFilter && subName !== subsystemFilter) continue;
      const slash = f.path.lastIndexOf("/");
      const key = slash >= 0 ? f.path.slice(0, slash) : "Top level";
      const arr = groups.get(key) ?? [];
      arr.push(f);
      groups.set(key, arr);
    }
    // Patch order, the same order the river runs in.
    return Array.from(groups.entries());
  }, [diff, fileQuery, hideReviewed, reviewedMap, subsystemFilter]);

  function toggleDir(dir: string) {
    setCollapsedDirs((prev) => {
      const next = new Set(prev);
      if (next.has(dir)) next.delete(dir);
      else next.add(dir);
      return next;
    });
  }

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

  // Review Desk power keyboard shortcuts.
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT")) {
        return;
      }
      if (document.querySelector("[role=dialog]")) return;
      if (!diff || diff.files.length === 0) return;
      const fileIdx = diff.files.findIndex((f) => f.path === selectedFile);
      if (e.key === "]") {
        e.preventDefault();
        const next = diff.files[(fileIdx + 1) % diff.files.length];
        if (next) openFile(next.path);
      } else if (e.key === "[") {
        e.preventDefault();
        const prev = diff.files[(fileIdx - 1 + diff.files.length) % diff.files.length];
        if (prev) openFile(prev.path);
      } else if (e.key === "t" && findings.some((f) => !isDecided(f))) {
        e.preventDefault();
        setDeckOpen(true);
      } else if (e.key === "n" && filteredFindings.length > 0) {
        e.preventDefault();
        const fi = filteredFindings.findIndex((f) => f.id === selectedFindingId);
        const next = filteredFindings[(fi + 1) % filteredFindings.length];
        if (next) jumpToFinding(next);
      } else if (e.key === "p" && filteredFindings.length > 0) {
        e.preventDefault();
        const fi = filteredFindings.findIndex((f) => f.id === selectedFindingId);
        const prev = filteredFindings[(fi - 1 + filteredFindings.length) % filteredFindings.length];
        if (prev) jumpToFinding(prev);
      } else if (e.key === "v" && selectedFile) {
        const fileObj = diff.files.find((f) => f.path === selectedFile);
        if (fileObj && !fileObj.binary) {
          e.preventDefault();
          void readAndAdvance(selectedFile);
        }
      } else if (e.key === "u") {
        e.preventDefault();
        setDiffMode("unified");
      } else if (e.key === "s") {
        e.preventDefault();
        setDiffMode("split");
      } else if (e.key === "f") {
        e.preventDefault();
        setFocusMode((prev) => !prev);
      } else if (selectedFinding && e.key === "a") {
        setDispositionDraft("accepted");
      } else if (selectedFinding && e.key === "d") {
        setDispositionDraft("dismissed");
      } else if (selectedFinding && e.key === "x") {
        setDispositionDraft("resolved");
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [diff, selectedFile, filteredFindings, selectedFindingId, selectedFinding, reviewedMap]);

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

  const findingsByFile = useMemo(() => {
    const map = new Map<string, Finding[]>();
    for (const f of findings) {
      const path = f.evidence[0]?.path;
      if (!path) continue;
      map.set(path, [...(map.get(path) ?? []), f]);
    }
    return map;
  }, [findings]);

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
    const target = findings.find((f) => f.id === findingId);
    if (!target) return false;
    try {
      const updated = await api.updateFindingDisposition(
        target.id,
        {
          disposition,
          note: disposition === "open" ? "Decision undone" : `Inline triage: ${disposition}`,
          actor: "reviewer",
          expectedVersion: target.version ?? 1,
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
    const from = textFiles.findIndex((f) => f.path === path);
    const next = [...textFiles.slice(from + 1), ...textFiles.slice(0, from)].find((f) => !reviewedMap.get(f.path));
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

  async function handleCreateNote(input: {
    path: string;
    side: "old" | "new";
    startLine: number;
    endLine: number;
    body: string;
  }) {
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

  async function handleRerun() {
    if (!canReview) return;
    setRerunning(true);
    try {
      const run = await api.createRun(snapshotId, workspace);
      setRuns((prev) => [run, ...prev]);
      setSelectedRunId(run.id);
      onNotify("Run started", "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to trigger rerun", "error");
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
    return buildEditorUrl(prefs.editor, localRoot, currentFileObj.path, line, 1);
  }, [localRoot, currentFileObj, prefs.editor]);

  const tourItems = useMemo(() => {
    const items: Array<{ label: string; detail: string; finding?: Finding; filePath?: string }> = [];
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

  // A deep link lands once per target, after its file or finding has loaded.
  useEffect(() => {
    if (!diff || !(target?.file || target?.finding)) return;
    const key = `${snapshotId} ${target.file ?? ""} ${target.finding ?? ""}`;
    if (landed.current === key) return;
    const finding = findings.find((f) => f.id === target.finding);
    if (finding) {
      landed.current = key;
      jumpToFinding(finding);
    } else if (target.file && diff.files.some((f) => f.path === target.file)) {
      landed.current = key;
      setSelectedFile(target.file);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [diff, findings, target, snapshotId]);

  if (diff && selectedFile !== nav.path) {
    const at = (path: string) => diff.files.findIndex((f) => f.path === path);
    const was = at(nav.path);
    setNav({ path: selectedFile, slide: was < 0 ? "" : at(selectedFile) > was ? "from-right" : "from-left" });
  }

  if (loading) {
    return (
      <div className="flex flex-col gap-5" data-testid="desk-loading" aria-label="Loading patch">
        <Skeleton className="h-7 w-64" />
        <Skeleton className="h-7 w-full" />
        <div className="grid grid-cols-1 gap-3 lg:grid-cols-[248px_minmax(0,1fr)_320px]">
          <Skeleton className="hidden h-96 rounded-[14px] lg:block" />
          <Skeleton className="h-96 rounded-[14px]" />
          <Skeleton className="hidden h-96 rounded-[14px] lg:block" />
        </div>
      </div>
    );
  }

  if (error || !diff) {
    return (
      <Alert variant="danger">
        <p className="font-semibold">This snapshot did not open</p>
        <p className="text-[13px] text-ink-muted">{error || "It may have been removed."}</p>
        <div className="flex gap-2 pt-2">
          <Button size="sm" onClick={() => void loadSnapshot()}>
            Try again
          </Button>
          <Button variant="outline" size="sm" onClick={onBack}>
            Back to inbox
          </Button>
        </div>
      </Alert>
    );
  }

  const canPreviewPublish = Boolean(diff.complete && activeRun?.state === "completed");
  const activeInst = installations.find((i) => i.id === repoObj?.installationId);
  const canWriteChecks = activeInst?.permissions?.checks === "write";
  const canWritePRs = activeInst?.permissions?.pull_requests === "write";
  const title = !revisionMeta
    ? "Snapshot"
    : localMode
      ? revisionMeta.prTitle || "Local changes"
      : revisionMeta.prTitle || `Pull request #${revisionMeta.pullRequestNumber}`;
  const unread = textFiles.filter((f) => !reviewedMap.get(f.path));
  const unreadLines = unread.reduce((n, f) => n + f.added + f.deleted, 0);
  const line = describeRun({
    state: activeRun?.state,
    verdict: activeRun?.verdict,
    complete: diff.complete,
    reason: activeRun?.incompleteReasons?.[0] ?? diff.incompleteReasons?.[0],
    findings,
    unread: diff.files.length > 0 ? unread.length : undefined,
  });
  const open = findings.filter((f) => !isDecided(f));
  const fileAt = currentFileObj ? diff.files.indexOf(currentFileObj) : -1;
  const isRead = Boolean(currentFileObj && reviewedMap.get(currentFileObj.path));
  const nextUnread = [...diff.files.slice(fileAt + 1), ...diff.files.slice(0, Math.max(0, fileAt))].find(
    (f) => !f.binary && !reviewedMap.get(f.path),
  );
  const riverClear = textFiles.length > 0 && unread.length === 0 && open.length === 0;

  /** The one thing to do now. It sits under the thumb on a phone. */
  const step: { label: string; hint?: string; testId?: string; busy?: boolean; action: () => void } =
    isHistorical && latestSibling
      ? { label: "Go to latest", hint: "This is an older commit", action: () => onSelectSnapshot(latestSibling.snapshotId) }
      : activeRun?.state === "pending"
        ? { label: "Check again", hint: "The run has not finished", action: () => void loadSnapshot() }
        : !canReview
          ? nextUnread
            ? { label: "Next to read", hint: nextUnread.path.split("/").pop(), action: () => openFile(nextUnread.path) }
            : { label: "Findings", hint: "Read-only access", action: () => setSheet("evidence") }
          : !diff.complete || diff.files.length === 0 || activeRun?.state === "failed"
            ? { label: rerunning ? "Starting" : "Run again", busy: rerunning, action: () => void handleRerun() }
            : currentFileObj && !currentFileObj.binary && !isRead
              ? {
                  label: "Mark as read",
                  hint: nextUnread ? `then ${nextUnread.path.split("/").pop()}` : "the last one",
                  testId: "dock-mark-read",
                  action: () => void readAndAdvance(currentFileObj.path),
                }
              : nextUnread
                ? { label: "Next to read", hint: nextUnread.path.split("/").pop(), action: () => openFile(nextUnread.path) }
                : open.length > 0
                  ? { label: `Decide ${plural(open.length, "finding")}`, hint: "Every file is read", action: () => setDeckOpen(true) }
                  : { label: "Preview comment", hint: "All read and decided", action: () => setPreviewOpen(true) };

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

  const dispositionEditor = selectedFinding ? (
    <div className="flex flex-col gap-2 px-4 pb-4" data-testid="disposition-editor">
      <SelectField
        aria-label="Decision"
        data-testid="disposition-select"
        value={dispositionDraft}
        onChange={(e) => setDispositionDraft(e.target.value as typeof dispositionDraft)}
        wrapperClassName="w-full"
      >
        <option value="open">Open</option>
        <option value="accepted">Accept: this is a real problem</option>
        <option value="dismissed">Dismiss: not worth acting on</option>
        <option value="resolved">Resolve: already fixed</option>
      </SelectField>
      <Textarea
        data-testid="disposition-note"
        aria-label="Reason"
        value={dispositionNote}
        onChange={(e) => setDispositionNote(e.target.value)}
        placeholder="Why? This stays in the history."
        className="min-h-14 text-[13px]"
      />
      <div className="flex items-center justify-between gap-2">
        {canReview ? (
          <Button size="sm" data-testid="disposition-save-btn" disabled={savingDisp} onClick={() => void saveDisposition()}>
            {savingDisp ? "Saving" : "Save decision"}
          </Button>
        ) : (
          <span className="text-[13px] text-ink-subtle">Read-only access</span>
        )}
        {sheet ? (
          <Button size="sm" variant="outline" onClick={() => jumpToFinding(selectedFinding)}>
            Show in the diff
          </Button>
        ) : null}
        {audits.length > 0 ? (
          <Button size="sm" variant="ghost" aria-expanded={showAudits} onClick={() => setShowAudits((v) => !v)}>
            History ({audits.length})
          </Button>
        ) : null}
      </div>
      {dispositionDraft === "dismissed" ? (
        <div className="flex flex-col items-start gap-1.5 border-t border-line pt-2.5">
          <p className="text-[13px] text-ink-muted">
            {canReview ? "Seeing this often? Suggest a rule so it stops coming up." : "Only reviewers can suggest rules."}
          </p>
          <div className="flex gap-2">
            {canReview ? (
              <Button size="sm" variant="outline" data-testid="propose-learned-rule-btn" onClick={() => void proposeLearnedRule()}>
                Suggest a rule
              </Button>
            ) : null}
            {onOpenPolicy ? (
              <Button size="sm" variant="ghost" onClick={onOpenPolicy}>
                See rules
              </Button>
            ) : null}
          </div>
        </div>
      ) : null}
      {showAudits && audits.length > 0 ? (
        <ol className="flex flex-col gap-2 border-t border-line pt-2.5 text-[13px]" data-testid="audit-list">
          {audits.map((a) => (
            <li key={a.id} className="text-ink-muted">
              <span className="font-medium text-ink">{a.actor}</span>
              {!a.verified ? <span className="ml-1 text-[11px] text-ink-subtle">(unverified)</span> : null} changed {a.previousDisposition} to{" "}
              <span className="font-medium text-ink">{a.newDisposition}</span>
              {a.note ? <span className="block text-ink-subtle">{a.note}</span> : null}
            </li>
          ))}
        </ol>
      ) : null}
    </div>
  ) : null;

  const filesPane = (
    <>
          <div className="flex flex-col gap-2 border-b border-line p-3">
            <div className="relative">
              <Search className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-subtle" />
              <Input
                value={fileQuery}
                onChange={(e) => setFileQuery(e.target.value)}
                placeholder="Filter files"
                aria-label="Filter files"
                className="h-8 pl-8 pr-8 text-[13px]"
                data-testid="file-filter-input"
              />
              {fileQuery ? (
                <button
                  type="button"
                  aria-label="Clear file filter"
                  data-testid="file-filter-clear"
                  onClick={() => setFileQuery("")}
                  className="absolute right-1.5 top-1/2 -translate-y-1/2 cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
                >
                  <X className="size-3.5" />
                </button>
              ) : null}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="flex cursor-pointer select-none items-center gap-2 text-[13px] text-ink-muted">
                <input
                  type="checkbox"
                  checked={hideReviewed}
                  onChange={(e) => setHideReviewed(e.target.checked)}
                  className="size-3.5 accent-ink"
                />
                Only unread
              </label>
              {unchangedPrior.size > 0 ? (
                <button
                  type="button"
                  data-testid="carry-over-reviewed-btn"
                  onClick={() => void carryOverUnchanged()}
                  className="cursor-pointer rounded-md px-1.5 py-0.5 text-[11px] font-medium text-ok hover:bg-surface-hover"
                >
                  Carry over {unchangedPrior.size} unchanged
                </button>
              ) : null}
            </div>
            {subsystemFilter ? (
              <button
                type="button"
                onClick={() => setSubsystemFilter("")}
                className="flex cursor-pointer items-center justify-between gap-2 rounded-md bg-surface-inset px-2 py-1 text-left text-[13px] text-ink"
              >
                <span className="truncate">In {subsystemFilter}</span>
                <X className="size-3.5 shrink-0 text-ink-subtle" aria-label="Clear" />
              </button>
            ) : null}
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
            {diff.files.length === 0 ? (
              <p className="px-2 py-3 text-[13px] text-ink-muted">No files were captured.</p>
            ) : groupedFiles.length === 0 ? (
              <p className="px-2 py-3 text-[13px] text-ink-muted">
                {hideReviewed && !fileQuery ? "Every file is read." : "No file matches."}
              </p>
            ) : (
              groupedFiles.map(([dir, files]) => {
                const dirCollapsed = collapsedDirs.has(dir);
                return (
                  <div key={dir} className="pb-1">
                    <button
                      type="button"
                      aria-expanded={!dirCollapsed}
                      onClick={() => toggleDir(dir)}
                      className="flex w-full cursor-pointer items-center gap-1 px-1.5 py-1 text-left text-xs text-ink-subtle hover:text-ink"
                    >
                      {dirCollapsed ? <ChevronRight className="size-3.5 shrink-0" /> : <ChevronDown className="size-3.5 shrink-0" />}
                      <span className="truncate" title={dir}>{dir}</span>
                    </button>
                    {dirCollapsed
                      ? null
                      : files.map((file) => {
                          const isActive = currentFileObj?.path === file.path;
                          const live = (findingsByFile.get(file.path) ?? []).filter((f) => !isDecided(f)).sort(bySeverity);
                          const reviewed = Boolean(reviewedMap.get(file.path));
                          const unchecked = file.binary || skipped.has(file.path);
                          return (
                            <div
                              key={file.path}
                              className={cn(
                                "flex items-center gap-2.5 rounded-lg px-2 py-1.5",
                                isActive ? "bg-surface-hover shadow-[inset_2px_0_0_var(--ink)]" : "hover:bg-surface-hover",
                              )}
                            >
                              {file.binary ? (
                                <span className="hatched size-3.5 shrink-0 rounded-[3px]" title="Not checked" />
                              ) : (
                                <input
                                  type="checkbox"
                                  checked={reviewed}
                                  onChange={() => void toggleFileReviewed(file.path)}
                                  aria-label={`${file.path} is read`}
                                  data-testid={`file-reviewed-${file.path}`}
                                  className="size-3.5 shrink-0 cursor-pointer accent-ink"
                                />
                              )}
                              <button
                                type="button"
                                data-testid={`file-select-${file.path}`}
                                onClick={() => selectFile(file.path)}
                                aria-current={isActive ? "true" : undefined}
                                className="flex min-w-0 flex-1 cursor-pointer flex-col text-left"
                              >
                                <span className="flex items-center gap-1.5">
                                  <span
                                    title={file.path}
                                    className={cn(
                                      "truncate text-[13px] font-medium",
                                      reviewed ? "text-ink-subtle" : "text-ink",
                                      file.status === "deleted" && "line-through",
                                    )}
                                  >
                                    {file.path.split("/").pop()}
                                  </span>
                                  {changedSince.has(file.path) ? (
                                    <span className="size-1.5 shrink-0 rounded-full bg-amber-brand" title="Changed since you last read it" />
                                  ) : unchangedPrior.has(file.path) && !reviewed ? (
                                    <span className="shrink-0 text-[11px] text-ok" title="Reviewed on an earlier commit with identical diff">
                                      Same
                                    </span>
                                  ) : null}
                                </span>
                                <span className="text-xs text-ink-subtle">
                                  {unchecked ? (
                                    "Not checked"
                                  ) : (
                                    <Churn added={file.added} deleted={file.deleted} />
                                  )}
                                </span>
                              </button>
                              {live[0] ? (
                                <span className={cn("patch", `patch-${live[0].severity}`)} title={plural(live.length, "finding")}>
                                  <PatchGlyph />
                                  {live.length > 1 ? live.length : null}
                                </span>
                              ) : null}
                            </div>
                          );
                        })}
                  </div>
                );
              })
            )}
          </div>
    </>
  );

  const evidencePane = (
    <>
          <Tabs
            value={inspectorTab}
            onValueChange={(v) => setInspectorTab(v as typeof inspectorTab)}
            className="flex min-h-0 flex-1 flex-col"
          >
            <div className="border-b border-line p-3">
              <TabsList className="grid w-full grid-cols-3">
                <TabsTrigger value="findings" data-testid="inspector-tab-findings">Findings</TabsTrigger>
                <TabsTrigger value="tour" data-testid="inspector-tab-tour">Guide</TabsTrigger>
                <TabsTrigger value="run" data-testid="inspector-tab-run">Run</TabsTrigger>
              </TabsList>
            </div>

            <TabsContent value="findings" className="min-h-0 flex-1 overflow-y-auto">
              {findings.length > 0 ? (
                <div className="px-4 pt-3">
                  <SelectField
                    aria-label="Filter findings by severity"
                    value={severityFilter}
                    onChange={(e) => setSeverityFilter(e.target.value)}
                    className="h-7 border-transparent bg-transparent pl-0 text-ink-subtle hover:bg-transparent"
                  >
                    <option value="all">All severities</option>
                    <option value="error">Errors only</option>
                    <option value="warning">Warnings only</option>
                    <option value="info">Notes only</option>
                  </SelectField>
                </div>
              ) : null}

              {filteredFindings.length === 0 ? (
                <p className="px-4 py-8 text-center text-sm text-ink-muted">
                  {findings.length > 0
                    ? "None at this severity."
                    : activeRun?.state === "completed"
                      ? "This run found nothing."
                      : activeRun?.state === "pending"
                        ? "Nothing yet. The run is still going."
                        : "No findings. The run did not complete."}
                </p>
              ) : (
                <ul className="divide-y divide-line">
                  {filteredFindings.map((f) => {
                    const active = f.id === selectedFindingId;
                    const ev = f.evidence[0];
                    return (
                      <li key={f.id} className={cn(active && "bg-surface-inset shadow-[inset_2px_0_0_var(--ink)]")}>
                        <button
                          type="button"
                          data-testid={`finding-card-${f.id}`}
                          aria-expanded={active}
                          onClick={() => (sheet ? setSelectedFindingId(active ? null : f.id) : jumpToFinding(f))}
                          className={cn(
                            "flex w-full cursor-pointer flex-col gap-1 px-4 py-3 text-left",
                            !active && "hover:bg-surface-hover",
                          )}
                        >
                          <span className="flex w-full items-center justify-between gap-2">
                            <SeverityBadge severity={f.severity} />
                            <DispositionBadge disposition={f.disposition} />
                          </span>
                          <span className={cn("text-[13.5px] leading-snug", isSettled(f) ? "text-ink-subtle" : "text-ink")}>
                            {f.message}
                          </span>
                          <span className="max-w-full truncate font-mono text-xs text-ink-subtle" title={ev?.path}>
                            {ev?.path.split("/").pop()}:{ev?.startLine}
                          </span>
                        </button>
                        {active && f.suggestions && f.suggestions.length > 0 ? (
                          <div className="flex flex-col gap-2 border-t border-line px-4 py-3" data-testid={`suggestions-${f.id}`}>
                            {f.suggestions.map((sug, si) => (
                              <div key={si} className="flex flex-col gap-1.5">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="text-[13px] font-medium text-ink">{sug.title}</span>
                                  <Button
                                    size="sm"
                                    variant="ghost"
                                    data-testid={`copy-suggestion-${f.id}-${si}`}
                                    aria-label={`Copy suggestion diff: ${sug.title}`}
                                    onClick={() => void copyText(`sug-${f.id}-${si}`, sug.diff)}
                                  >
                                    {copiedKey === `sug-${f.id}-${si}` ? (
                                      <Check className="size-3.5 text-ok" />
                                    ) : (
                                      <Copy className="size-3.5" />
                                    )}
                                    {copiedKey === `sug-${f.id}-${si}` ? "Copied" : "Copy diff"}
                                  </Button>
                                </div>
                                <p className="text-[12.5px] text-ink-muted">{sug.summary}</p>
                                <pre
                                  className="overflow-x-auto rounded-md border border-line bg-surface-inset p-2.5 font-mono text-[12px] leading-relaxed text-ink"
                                  data-testid={`suggestion-diff-${f.id}-${si}`}
                                  aria-label={`Suggestion diff for ${sug.path} line ${sug.startLine}`}
                                ><code>{sug.diff}</code></pre>
                                <p className="text-[11.5px] text-ink-subtle">
                                  Copy this diff and apply it manually to {sug.path} (line {sug.startLine}). DiffOtter never applies it automatically.
                                </p>
                              </div>
                            ))}
                          </div>
                        ) : null}
                        {active ? dispositionEditor : null}
                      </li>
                    );
                  })}
                </ul>
              )}

              {suppressed.length > 0 ? (
                <div className="border-t border-line px-4 py-3">
                  <button
                    type="button"
                    aria-expanded={showSuppressed}
                    onClick={() => setShowSuppressed((v) => !v)}
                    className="flex cursor-pointer items-center gap-1 text-[13px] text-ink-subtle hover:text-ink"
                  >
                    {showSuppressed ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
                    {suppressed.length} hidden by policy
                  </button>
                  {showSuppressed ? (
                    <ul className="flex flex-col gap-3 pt-3">
                      {suppressed.map((sf) => (
                        <li key={sf.finding.id} className="flex flex-col gap-0.5 text-[13px]">
                          <SeverityBadge severity={sf.finding.severity} />
                          <span className="text-ink-muted">{sf.finding.message}</span>
                          <span className="text-ink-subtle">Hidden because: {sf.reason || "a policy rule matched"}</span>
                        </li>
                      ))}
                    </ul>
                  ) : null}
                </div>
              ) : null}
            </TabsContent>

            <TabsContent value="tour" className="min-h-0 flex-1 overflow-y-auto p-4">
              {!tourItem ? (
                <div className="flex flex-col items-center gap-2 py-8 text-center">
                  <p className="text-[15px] font-semibold text-ink">{diff.files.length > 0 ? "All read and decided" : "Nothing to walk through"}</p>
                  {diff.files.length > 0 ? <p className="text-sm text-ink-muted">Nothing here is waiting on you.</p> : null}
                </div>
              ) : (
                <div className="flex flex-col gap-3">
                  <p className="text-[13px] tabular-nums text-ink-subtle">
                    Step {tourAt + 1} of {tourItems.length}, worst first
                  </p>
                  <div>
                    <p className="text-[15px] font-semibold text-ink">{tourItem.label}</p>
                    <p className={cn("text-sm text-ink-muted", !tourItem.finding && "break-all font-mono text-[12.5px]")}>{tourItem.detail}</p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button size="sm" onClick={() => goToStep(tourAt)}>Show me</Button>
                    <Button size="sm" variant="outline" disabled={tourAt <= 0} onClick={() => goToStep(tourAt - 1)}>
                      Back
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      data-testid="tour-next-btn"
                      disabled={tourAt >= tourItems.length - 1}
                      onClick={() => goToStep(tourAt + 1)}
                    >
                      Next
                    </Button>
                  </div>
                </div>
              )}
            </TabsContent>

            <TabsContent value="run" className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4 text-[13px]">
              {activeRun ? (
                <>
                  {runs.length > 1 ? (
                    <SelectField
                      aria-label="Run"
                      value={selectedRunId}
                      onChange={(e) => setSelectedRunId(e.target.value)}
                      wrapperClassName="w-full"
                    >
                      {runs.map((r, i) => (
                        <option key={r.id} value={r.id}>
                          {i === 0 ? "Latest run" : `Run ${runs.length - i}`}, {stateLabel(r.state).toLowerCase()}
                        </option>
                      ))}
                    </SelectField>
                  ) : null}
                  <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-2">
                    <dt className="text-ink-subtle">Outcome</dt>
                    <dd className="text-ink">{stateLabel(activeRun.state)}</dd>
                    <dt className="text-ink-subtle">Started</dt>
                    <dd className="text-ink">{formatTimestamp(activeRun.createdAt)}</dd>
                    <dt className="text-ink-subtle">Policy</dt>
                    <dd className="text-ink">{activeRun.policySource || "built-in"}</dd>
                    <dt className="text-ink-subtle">Engine</dt>
                    <dd className="break-words text-ink">{activeRun.usage?.basis ?? "unknown"}</dd>
                    {activeRun.usage?.provider ? (
                      <>
                        <dt className="text-ink-subtle">Provider</dt>
                        <dd className="break-all font-mono text-xs text-ink">{activeRun.usage.provider}</dd>
                      </>
                    ) : null}
                    {activeRun.usage?.usageKnown ? (
                      <>
                        <dt className="text-ink-subtle">Tokens</dt>
                        <dd className="tabular-nums text-ink">
                          {activeRun.usage.inputTokens ?? 0} in / {activeRun.usage.outputTokens ?? 0} out
                        </dd>
                      </>
                    ) : null}
                    <dt className="text-ink-subtle">Cost</dt>
                    <dd className="tabular-nums text-ink">
                      {activeRun.usage?.costKnown && typeof activeRun.usage.costUsd === "number"
                        ? `$${activeRun.usage.costUsd.toFixed(4)}`
                        : "Not known"}
                    </dd>
                    <dt className="text-ink-subtle">Run ID</dt>
                    <dd className="break-all font-mono text-xs text-ink">{activeRun.id}</dd>
                  </dl>
                  {activeRun.usage?.unknownCostReason ? (
                    <p className="text-ink-muted">Cost not known. {asSentence(activeRun.usage.unknownCostReason)}</p>
                  ) : null}
                  {activeRun.incompleteReasons?.length ? (
                    <div>
                      <p className="font-semibold text-ink">Why it did not finish</p>
                      {activeRun.incompleteReasons.map((r) => (
                        <p key={r} className="text-ink-muted">{asSentence(r)}</p>
                      ))}
                    </div>
                  ) : null}
                  {skipped.size > 0 ? (
                    <div className="flex flex-col gap-1.5">
                      <p className="font-semibold text-ink">Not checked</p>
                      {[...skipped].map(([path, reason]) => (
                        <p key={path} className="text-ink-muted">
                          <span className="block break-all font-mono text-xs text-ink">{path}</span>
                          {asSentence(reason)}
                        </p>
                      ))}
                    </div>
                  ) : null}
                </>
              ) : (
                <p className="py-6 text-center text-sm text-ink-muted">No run yet.</p>
              )}
            </TabsContent>
          </Tabs>
    </>
  );

  const detailsPane = (
    <>
          <dl className="flex flex-wrap gap-x-8 gap-y-3 text-[13px]">
            <div>
              <dt className="text-ink-subtle">Repository</dt>
              <dd className="text-ink">{repoFullName}</dd>
            </div>
            <div>
              <dt className="text-ink-subtle">Commits</dt>
              <dd>
                <button
                  type="button"
                  onClick={() => void copyText("sha", `${diff.base}..${diff.head}`)}
                  className="inline-flex cursor-pointer items-center gap-1.5 font-mono text-[12.5px] text-ink"
                  title="Copy commit range"
                >
                  {shortSha(diff.base)}..{shortSha(diff.head)}
                  {copiedKey === "sha" ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5 text-ink-subtle" />}
                </button>
              </dd>
            </div>
            <div>
              <dt className="text-ink-subtle">Policy</dt>
              <dd className="break-all text-ink">
                {activeRun?.policySource || "built-in"}{" "}
                <span className="font-mono text-[12.5px] text-ink-subtle">{activeRun?.policyRevision ?? "unknown"}</span>
              </dd>
            </div>
            {activeRun?.coverage ? (
              <div>
                <dt className="text-ink-subtle">Checked</dt>
                <dd className="tabular-nums text-ink">
                  {activeRun.coverage.filesAnalyzed} of {plural(activeRun.coverage.filesSeen, "file")}
                </dd>
              </div>
            ) : null}
            <div>
              <dt className="text-ink-subtle">Cost</dt>
              <dd className="text-ink">{activeRun?.usage?.costKnown ? "Known" : "Not known"}</dd>
            </div>
          </dl>
          <div className="flex flex-wrap items-center gap-1.5">
            {activeRun ? (
              <div className="flex flex-wrap items-center gap-1.5" data-testid="export-controls">
                <span className="text-[13px] text-ink-subtle">Download</span>
                {(["sarif", "markdown", "json", "prompt"] as const).map((fmt) => (
                  <Button
                    key={fmt}
                    variant="outline"
                    size="sm"
                    data-testid={`export-${fmt}-btn`}
                    onClick={() => void handleDownloadExport(fmt)}
                  >
                    {fmt === "markdown" ? "Markdown" : fmt === "prompt" ? "Agent prompt" : fmt.toUpperCase()}
                  </Button>
                ))}
              </div>
            ) : null}
            <Button
              variant="outline"
              size="sm"
              data-testid="copy-cli-btn"
              onClick={() =>
                void copyText("cli", `diffotter status ${activeRun?.id ?? "<run-id>"} --api-url ${window.location.origin}`)
              }
            >
              {copiedKey === "cli" ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
              {copiedKey === "cli" ? "Copied" : "Copy command"}
            </Button>
            <Button
              variant="outline"
              size="sm"
              data-testid="copy-link-btn"
              title="A link that opens this patch on the file you are reading"
              onClick={() => {
                const at = selectedFindingId ? { finding: selectedFindingId } : currentFileObj ? { file: currentFileObj.path } : {};
                const query = new URLSearchParams(at as Record<string, string>).toString();
                const url = `${window.location.origin}${window.location.pathname}#/desk/${encodeURIComponent(snapshotId)}`;
                void copyText("link", query ? `${url}?${query}` : url);
              }}
            >
              {copiedKey === "link" ? <Check className="size-3.5 text-ok" /> : <Link2 className="size-3.5" />}
              {copiedKey === "link" ? "Copied" : "Copy link"}
            </Button>
          </div>
    </>
  );

  const dockSlot = document.getElementById("dock");

  const preReviewPane =
    !summary ? null : (
      <section
        className="panel flex flex-col gap-3 p-4"
        aria-label="Merge risk and pre-merge checks"
        data-testid="pre-review-panel"
      >
        <h3 className="text-sm font-semibold text-ink">Merge risk</h3>
        {summary.mergeRisk ? (
          <div className="flex flex-col gap-1 text-[13px]">
            <p className="font-medium text-ink" data-testid="merge-risk-level">
              Level {summary.mergeRisk.level} ({summary.mergeRisk.levelName}), score {summary.mergeRisk.score}
            </p>
            <ul className="flex flex-col gap-0.5 text-ink-muted">
              {(summary.mergeRisk.reasons ?? []).map((reason, i) => (
                <li key={i}>{reason}</li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="text-[13px] text-ink-muted">No stored merge-risk rating for this snapshot yet.</p>
        )}
        <h3 className="text-sm font-semibold text-ink">Pre-merge checks</h3>
        {(summary.preMergeChecks ?? []).length === 0 ? (
          <p className="text-[13px] text-ink-muted" data-testid="pre-merge-checks-empty">
            No configured pre-merge checks for this run.
          </p>
        ) : (
          <ul className="flex flex-col gap-2" data-testid="pre-merge-checks">
            {(summary.preMergeChecks ?? []).map((check) => (
              <li
                key={check.id}
                className="flex flex-col gap-1.5 rounded-lg border border-line p-2.5"
                data-testid={`pre-merge-check-${check.id}`}
              >
                <div className="flex flex-wrap items-center gap-2 text-[13px]">
                  <span className="font-semibold text-ink">{check.title}</span>
                  <span className="text-ink-muted">
                    [{check.status}] mode {check.mode}
                  </span>
                  {check.ignored ? (
                    <span className="text-ink-muted" data-testid={`pre-merge-check-${check.id}-ignored`}>
                      (ignored by {check.ignored.actor}: {check.ignored.reason})
                    </span>
                  ) : null}
                </div>
                <p className="text-[13px] text-ink-muted">{check.detail}</p>
                {canOperate && activeRun && !check.ignored ? (
                  <div className="flex flex-wrap items-center gap-2">
                    <Input
                      aria-label={`Ignore reason for ${check.title}`}
                      value={ignoreReasons[check.id] ?? ""}
                      onChange={(e) =>
                        setIgnoreReasons((prev) => ({ ...prev, [check.id]: e.target.value }))
                      }
                      placeholder="Reason for ignoring this check"
                      className="max-w-sm"
                      data-testid={`ignore-reason-${check.id}`}
                    />
                    <Button
                      type="button"
                      disabled={checksBusy || !(ignoreReasons[check.id] ?? "").trim()}
                      onClick={() => void handleIgnoreCheck(check.id)}
                      data-testid={`ignore-check-${check.id}`}
                    >
                      Ignore check
                    </Button>
                  </div>
                ) : null}
              </li>
            ))}
          </ul>
        )}
        {canOperate && activeRun ? (
          <div className="flex flex-wrap items-center gap-2">
            {confirmRerun ? (
              <>
                <Button
                  type="button"
                  disabled={checksBusy}
                  onClick={() => void handleRerunChecks()}
                  data-testid="confirm-rerun-checks"
                >
                  Confirm re-run
                </Button>
                <Button type="button" onClick={() => setConfirmRerun(false)} data-testid="cancel-rerun-checks">
                  Cancel
                </Button>
              </>
            ) : (
              <Button
                type="button"
                disabled={checksBusy}
                onClick={() => setConfirmRerun(true)}
                data-testid="rerun-checks"
              >
                Re-run checks
              </Button>
            )}
            <span className="text-[12px] text-ink-muted">
              Recomputes deterministic risk and checks from stored facts. Never publishes or merges.
            </span>
          </div>
        ) : null}
        {checkError ? (
          <p role="alert" className="text-[13px] text-danger" data-testid="checks-error">
            {checkError}
          </p>
        ) : null}
        <div aria-live="polite" className="sr-only">
          {checksBusy ? "Updating merge risk and pre-merge checks" : ""}
        </div>
      </section>
    );

  const finishingTouches = activeRun?.finishingTouches ?? [];
  const finishingTouchesPane =
    finishingTouches.length === 0 ? null : (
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
              onCopy={(key, text) => void copyText(key, text)}
              onDownload={(filename, text) => downloadTextFile(filename, text)}
            />
          ))}
        </ul>
        <div aria-live="polite" className="sr-only" data-testid="finishing-touches-live">
          {copiedKey?.startsWith("ft-") ? "Copied to clipboard" : ""}
        </div>
      </section>
    );

  const walkthroughPane =
    !summary ? null : walkthroughTab === "flow" ? (
            <ChangeFlowDiagram
              title={title}
              baseSha={diff.base}
              headSha={diff.head}
              riskLevel={summary.riskLevel}
              riskScore={summary.riskScore}
              files={diff.files}
              findings={findings}
              selectedFile={currentFileObj?.path}
              onSelectSubsystem={(sub) => {
                setSubsystemFilter((prev) => (prev === sub ? "" : sub));
                setSheet((cur) => (cur ? "files" : null));
              }}
              onSelectFile={(path) => {
                const first = findingsByFile.get(path)?.[0];
                if (first) jumpToFinding(first);
                else selectFile(path);
              }}
            />
          ) : walkthroughTab === "stack" ? (
            <ChangeStackPane
              stack={summary.changeStack}
              selectedLayer={stackLayer}
              onSelectLayer={setStackLayer}
              explainOpen={explainOpen}
              onToggleExplain={() => setExplainOpen((v) => !v)}
            />
          ) : walkthroughTab === "summary" ? (
            <div className="flex flex-col gap-4">
              <div className="panel grid gap-x-10 gap-y-5 p-4 md:grid-cols-[3fr_2fr]">
                <div className="flex max-w-[72ch] flex-col gap-1.5">
                  {summary.walkthrough.map((text, i) => (
                    <p key={i} className="text-sm text-ink-muted">{text}</p>
                  ))}
                </div>
                {summary.riskSignals.length > 0 ? (
                  <dl className="flex flex-col gap-2 text-[13px]">
                    {summary.riskSignals.map((sig) => (
                      <div key={sig.kind}>
                        <dt className="font-semibold text-ink">{sig.title}</dt>
                        <dd className="text-ink-muted">{sig.detail}</dd>
                      </div>
                    ))}
                  </dl>
                ) : null}
              </div>
              {preReviewPane}
              {finishingTouchesPane}
            </div>
          ) : null;

  const walkthroughTabs = (
            <Segmented
              label="About this patch"
              value={walkthroughTab}
              onChange={(v) => setWalkthroughTab((cur) => (cur === v ? null : v))}
              options={[
                { value: "summary", label: "What changed", testId: "walkthrough-tab-summary" },
                { value: "flow", label: "Change flow", testId: "walkthrough-tab-flow" },
                { value: "stack", label: "Change stack", testId: "walkthrough-tab-stack" },
              ]}
            />
  );

  return (
    <div className="flex flex-col" data-testid="review-desk">
      {/* What am I looking at */}
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="flex w-full min-w-0 flex-col gap-1 lg:w-auto">
          <div className="flex items-center gap-x-3 gap-y-1 sm:flex-wrap">
            <Button
              variant="ghost"
              size="icon"
              className="-ml-2 size-8"
              onClick={onBack}
              data-testid="desk-back-btn"
              aria-label="Back to inbox"
              title="Back to inbox"
            >
              <ArrowLeft className="size-[18px]" />
            </Button>
            <h1 className="-ml-2 truncate text-[22px] font-semibold leading-tight tracking-[-0.02em] text-ink max-sm:text-[17px]">
              {!localMode && revisionMeta ? `#${revisionMeta.pullRequestNumber} ` : ""}
              {title}
            </h1>
            {revisionMeta?.prAuthor && !localMode ? (
              <span className="hidden text-xs text-ink-subtle sm:inline">@{revisionMeta.prAuthor}</span>
            ) : null}
            {revisionMeta?.headRef && !localMode ? (
              <span className="hidden font-mono text-xs text-ink-subtle md:inline">
                {revisionMeta.headRef}{revisionMeta.baseRef ? ` -> ${revisionMeta.baseRef}` : ""}
              </span>
            ) : null}
            {revisionMeta?.prUrl ? (
              <a
                href={revisionMeta.prUrl}
                target="_blank"
                rel="noreferrer"
                aria-label="Open pull request on GitHub"
                className="hidden items-center text-ink-subtle hover:text-ink sm:inline-flex"
              >
                <ExternalLink className="size-3.5" />
              </a>
            ) : null}
            {siblingRevisions.length > 1 ? (
              <SelectField
                aria-label="Commit"
                value={snapshotId}
                onChange={(e) => onSelectSnapshot(e.target.value)}
                wrapperClassName="max-sm:w-[104px] max-sm:shrink-0"
                className="h-7 truncate font-mono text-xs"
              >
                {siblingRevisions.map((r, i) => (
                  <option key={r.snapshotId} value={r.snapshotId}>
                    {shortSha(r.head).slice(0, 8)}
                    {i === 0 && !narrow ? " (latest)" : ""}
                  </option>
                ))}
              </SelectField>
            ) : (
              <span className="font-mono text-xs text-ink-subtle">{shortSha(diff.head).slice(0, 8)}</span>
            )}
            <Button
              variant="ghost"
              size="icon"
              className="-mr-2 ml-auto lg:hidden"
              data-testid="desk-more-btn"
              aria-label="About this patch, run again, downloads"
              onClick={() => setSheet("about")}
            >
              <Ellipsis className="size-5" />
            </Button>
          </div>
          <p
            className="max-w-[80ch] text-[15px] leading-normal text-ink-muted max-sm:text-[19px] max-sm:leading-snug max-sm:tracking-[-0.01em]"
            data-testid="desk-verdict"
          >
            <strong className="font-semibold text-ink">{line.headline}</strong> {line.detail}
          </p>
        </div>

        <div className="hidden flex-wrap items-center gap-1.5 lg:flex">
          <Button
            variant="ghost"
            size="sm"
            data-testid="desk-details-toggle"
            aria-expanded={detailsOpen}
            onClick={() => setDetailsOpen((o) => !o)}
          >
            <Info className="hidden size-4 sm:block" />
            Details
          </Button>
          <Button
            variant="ghost"
            size="sm"
            className="hidden lg:inline-flex"
            data-testid="focus-mode-btn"
            aria-pressed={focusMode}
            onClick={() => setFocusMode((prev) => !prev)}
            title="Only the river and the diff (f)"
          >
            {focusMode ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
            {focusMode ? "Leave focus" : "Focus"}
          </Button>
          <Button
            variant="outline"
            size="sm"
            data-testid="ask-open-btn"
            aria-haspopup="dialog"
            aria-expanded={askOpen}
            disabled={!activeRun}
            title={activeRun ? "Ask a grounded question about this exact reviewed commit" : "No review run is stored for this snapshot"}
            onClick={() => setAskOpen(true)}
          >
            Ask
          </Button>
          {canReview ? (
            <>
              <Button variant={canPreviewPublish || activeRun?.state === "pending" ? "outline" : "default"} size="sm" data-testid="rerun-btn" disabled={rerunning} onClick={() => void handleRerun()}>
                <RotateCw className={cn("size-3.5", rerunning && "animate-spin")} />
                {rerunning ? "Starting" : "Run again"}
              </Button>
              <Button
                variant={canPreviewPublish && open.length === 0 ? "default" : "outline"}
                size="sm"
                data-testid="publish-preview-btn"
                onClick={() => setPreviewOpen(true)}
              >
                Preview comment
              </Button>
              {open.length > 0 ? (
                <Button size="sm" data-testid="desk-decide-btn" title="One finding at a time (t)" onClick={() => setDeckOpen(true)}>
                  Decide {plural(open.length, "finding")}
                </Button>
              ) : null}
            </>
          ) : (
            <span className="text-[13px] text-ink-subtle" data-testid="read-only-badge">Read-only access</span>
          )}
        </div>
      </div>

      {detailsOpen ? (
        <div data-testid="desk-details-panel" className="panel mt-3 flex flex-wrap items-end justify-between gap-x-8 gap-y-4 p-4">
          {detailsPane}
        </div>
      ) : null}

      {isHistorical && latestSibling ? (
        <Alert variant="amber" className="mt-3 hidden flex-row flex-wrap items-center justify-between gap-2 py-2 lg:flex">
          <span className="text-[13px]">This is an older commit. A newer one is ready to read.</span>
          <Button size="sm" onClick={() => onSelectSnapshot(latestSibling.snapshotId)}>
            Go to latest
          </Button>
        </Alert>
      ) : null}

      {/* The river stays in view while the diff scrolls under it */}
      {diff.files.length > 0 ? (
        <div className={cn("sticky top-0 z-20 -mx-1.5 bg-canvas px-1.5 pb-2 pt-4 max-sm:-mx-4 max-sm:px-4", riverClear && "river-clear")}>
          <div className="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
            <span className="text-[13px] text-ink-subtle">
              <span className="font-semibold tabular-nums text-ink" data-testid="file-review-progress">
                {reviewedCount} of {textFiles.length} read
              </span>
              {unreadLines > 0 ? `, ${plural(unreadLines, "changed line")} to go` : null}
            </span>
            <div className="hidden sm:block">
              <CurrentLegend
                unread={unread.length > 0}
                read={reviewedCount > 0}
                skipped={skipped.size > 0 || diff.files.some((f) => f.binary)}
                changed={changedSince.size > 0}
              />
            </div>
          </div>
          <Current
            key={snapshotId}
            files={diff.files}
            findings={findings}
            reviewed={reviewedMap}
            skipped={skipped}
            changedSince={changedSince}
            selectedPath={currentFileObj?.path}
            selectedFindingId={selectedFindingId}
            onSelectFile={selectFile}
            onSelectFinding={jumpToFinding}
          />
        </div>
      ) : null}

      {riverClear ? (
        <div
          data-testid="river-clear-banner"
          className="panel mt-2 flex flex-wrap items-center justify-between gap-2 border-ok/35 px-4 py-2.5 text-sm"
        >
          <p className="text-ink-muted">
            <strong className="font-semibold text-ink">All read and decided.</strong>
            {findings.length > 0 ? ` ${findings.length} ${findings.length === 1 ? "finding" : "findings"} settled.` : ""}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" onClick={() => setPreviewOpen(true)}>
              Preview comment
            </Button>
            {activeRun ? (
              <Button size="sm" variant="outline" onClick={() => void handleDownloadExport("prompt")}>
                Agent prompt
              </Button>
            ) : null}
          </div>
        </div>
      ) : null}

      {summary && diff.files.length > 0 && !focusMode ? (
        <div className="mb-3 mt-1 hidden flex-col gap-3 lg:flex" data-testid="walkthrough-summary">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            {walkthroughTabs}
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px] text-ink-subtle">
              <RiskMeter score={summary.riskScore} level={summary.riskLevel} />
              <span className="hidden sm:inline">
                {plural(summary.codeFilesChanged, "code file")}, {plural(summary.testFilesChanged, "test file")}
              </span>
              <Churn added={summary.totalAdded} deleted={summary.totalDeleted} />
            </div>
          </div>

          {walkthroughPane}
          {revisionMeta?.issueContext && revisionMeta.issueContext.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-surface-inset px-3 py-2 text-[12.5px]" data-testid="linked-issues">
              <span className="font-semibold text-ink">Linked issues</span>
              {revisionMeta.issueContext.map((issue) => {
                const safeHref = issue.htmlUrl?.startsWith("https://") ? issue.htmlUrl : undefined;
                return (
                  <span
                    key={issue.number}
                    className="inline-flex flex-wrap items-center gap-1.5 rounded-md border border-line bg-surface px-2 py-0.5 text-ink"
                  >
                    {safeHref ? (
                      <a
                        href={safeHref}
                        target="_blank"
                        rel="noreferrer"
                        className="font-mono font-medium underline-offset-2 hover:underline"
                      >
                        #{issue.number}
                      </a>
                    ) : (
                      <span className="font-mono font-medium">#{issue.number}</span>
                    )}
                    <span className="max-w-[28ch] truncate text-ink-muted" title={issue.title}>
                      {issue.title}
                    </span>
                    <span className="rounded bg-surface-inset px-1.5 py-0.5 text-[11px] text-ink-subtle">
                      {issue.state}
                    </span>
                    {issue.labels?.map((lbl) => (
                      <span key={lbl} className="rounded border border-line px-1.5 py-0.5 text-[11px] text-ink-subtle">
                        {lbl}
                      </span>
                    ))}
                  </span>
                );
              })}
            </div>
          ) : null}
        </div>
      ) : null}

      <div
        className={cn(
          "grid grid-cols-1 items-start gap-3",
          !focusMode && "lg:grid-cols-[212px_minmax(0,1fr)_284px] xl:grid-cols-[248px_minmax(0,1fr)_336px]",
          diff.files.length === 0 ? "mt-4" : "max-lg:mt-1",
        )}
      >
        {/* Files */}
        <aside
          aria-label="Files"
          className={cn(
            "panel min-w-0 flex-col overflow-hidden lg:sticky lg:max-h-[calc(100dvh-180px)]",
            diff.files.length > 0 ? "lg:top-[112px]" : "lg:top-4",
            focusMode ? "hidden" : "hidden lg:flex",
          )}
        >
          {filesPane}
        </aside>

        {/* Diff */}
        <section
          ref={diffRef}
          aria-label="Diff"
          className="min-w-0 scroll-mt-[112px]"
          onTouchStart={(e) => {
            const t = e.touches[0];
            // Leave sideways drags to code that scrolls sideways.
            const scrolls = (e.target as HTMLElement).closest("pre");
            swipe.current = t && !(scrolls && scrolls.scrollWidth > scrolls.clientWidth) ? { x: t.clientX, y: t.clientY } : null;
          }}
          onTouchEnd={(e) => {
            const from = swipe.current;
            const t = e.changedTouches[0];
            swipe.current = null;
            if (!from || !t) return;
            const dx = t.clientX - from.x;
            if (Math.abs(dx) < 72 || Math.abs(dx) < 2 * Math.abs(t.clientY - from.y)) return;
            const to = diff.files[fileAt + (dx < 0 ? 1 : -1)];
            if (to) openFile(to.path);
          }}
        >
          {!diff.complete ? (
            <div className="panel flex flex-col items-center gap-3 px-6 py-14 text-center" data-testid="diff-unavailable">
              <span className="hatched block h-4 w-40 rounded-[5px]" aria-hidden="true" />
              <h2 className="text-base font-semibold text-ink">
                {activeRun?.state === "pending" ? "The patch is still being fetched" : "There is no full patch to read"}
              </h2>
              <p className="max-w-[52ch] text-sm text-ink-muted">
                {activeRun?.state === "pending"
                  ? "It opens here once the capture is complete. Where it is now:"
                  : "DiffOtter never treats a partial capture as a clean review. Here is what stopped it:"}
              </p>
              {diff.incompleteReasons?.map((reason) => (
                <p key={reason} className="max-w-[60ch] text-sm font-medium text-ink">{asSentence(reason)}</p>
              ))}
            </div>
          ) : currentFileObj ? (
            <div key={currentFileObj.path} className={nav.slide}>
              <DiffViewer
                key={currentFileObj.path}
                file={currentFileObj}
                findings={findings}
                notes={notes}
                mode={diffMode}
                onModeChange={setDiffMode}
                highlightedAnchor={highlightedAnchor}
                selectedFindingId={selectedFindingId}
                reviewed={Boolean(reviewedMap.get(currentFileObj.path))}
                changedSince={changedSince.has(currentFileObj.path)}
                readOnly={!canReview}
                onToggleReviewed={canReview ? () => void readAndAdvance(currentFileObj.path) : undefined}
                onSelectFinding={(id) => {
                  setSelectedFindingId(id);
                  setInspectorTab("findings");
                }}
                onQuickDisposition={canReview ? async (id, to) => void (await decideFinding(id, to)) : undefined}
                onCreateNote={canReview ? handleCreateNote : undefined}
                onToggleNoteResolved={canReview ? handleToggleNoteResolved : undefined}
                editorUrl={editorUrl}
              />
              {nextUnread ? (
                <button
                  type="button"
                  data-testid="desk-next-file"
                  onClick={() => (canReview && !isRead && !currentFileObj.binary ? void readAndAdvance(currentFileObj.path) : openFile(nextUnread.path))}
                  className="mt-3 hidden w-full cursor-pointer items-center justify-between gap-4 rounded-[14px] border border-line px-4 py-3 text-left hover:border-line-strong hover:bg-surface lg:flex"
                >
                  <span className="min-w-0">
                    <span className="block text-sm font-semibold text-ink">
                      {canReview && !isRead && !currentFileObj.binary ? "Mark as read and go on" : "Next to read"}
                    </span>
                    <span className="block truncate font-mono text-xs text-ink-subtle">{nextUnread.path}</span>
                  </span>
                  <Churn added={nextUnread.added} deleted={nextUnread.deleted} className="text-[13px]" />
                </button>
              ) : null}
            </div>
          ) : (
            <div className="panel">
              {activeRun?.state === "failed" ? (
                <EmptyState title="No patch to show">The run failed and stored no files.</EmptyState>
              ) : (
                <EmptyState title="Nothing changed">The capture is complete and has no files in it.</EmptyState>
              )}
            </div>
          )}
        </section>

        {/* Evidence */}
        <aside
          aria-label="Evidence"
          className={cn(
            "panel min-w-0 flex-col overflow-hidden lg:sticky lg:max-h-[calc(100dvh-180px)]",
            diff.files.length > 0 ? "lg:top-[112px]" : "lg:top-4",
            focusMode ? "hidden" : "hidden lg:flex",
          )}
        >
          {evidencePane}
        </aside>
      </div>

      {dockSlot
        ? createPortal(
            <div className="flex items-stretch gap-2 border-t border-line bg-surface px-3 pb-[max(0.5rem,env(safe-area-inset-bottom))] pt-2" data-testid="desk-dock">
              <button
                type="button"
                data-testid="dock-files"
                disabled={diff.files.length === 0}
                onClick={() => setSheet("files")}
                className="flex h-13 w-[68px] shrink-0 cursor-pointer flex-col items-center justify-center gap-1 rounded-xl text-xs font-medium text-ink-muted active:bg-surface-hover disabled:opacity-40"
              >
                <span className="flex h-4 items-center gap-1.5 text-[13px] font-semibold tabular-nums text-ink">
                  <List className="size-4" />
                  {fileAt + 1}/{diff.files.length}
                </span>
                Files
              </button>
              <button
                type="button"
                data-testid={step.testId ?? "dock-step"}
                disabled={step.busy}
                onClick={step.action}
                className="press-scale flex h-13 min-w-0 flex-1 cursor-pointer flex-col items-center justify-center rounded-xl bg-ink px-3 text-surface disabled:opacity-50"
              >
                <span className="text-[15px] font-semibold leading-tight">{step.label}</span>
                {step.hint ? <span className="max-w-full truncate text-xs opacity-75">{step.hint}</span> : null}
              </button>
              <button
                type="button"
                data-testid="dock-decide"
                aria-label={open.length > 0 && canReview ? `Decide ${plural(open.length, "finding")}` : "Findings and run"}
                onClick={() => (open.length > 0 && canReview ? setDeckOpen(true) : setSheet("evidence"))}
                className="flex h-13 w-[68px] shrink-0 cursor-pointer flex-col items-center justify-center gap-1 rounded-xl text-xs font-medium text-ink-muted active:bg-surface-hover"
              >
                <span className={cn("patch !h-4", open[0] ? `patch-${[...open].sort(bySeverity)[0]?.severity}` : "patch-settled")}>
                  <PatchGlyph />
                  {open.length > 0 ? <span className="text-[11px]">{open.length}</span> : null}
                </span>
                {open.length > 0 ? "Decide" : "Findings"}
              </button>
            </div>,
            dockSlot,
          )
        : null}

      {canReview ? (
        <Deck
          open={deckOpen}
          onOpenChange={setDeckOpen}
          findings={findings}
          files={diff.files}
          onDecide={(id, to) => decideFinding(id, to, true)}
          onShow={jumpToFinding}
          next={
            unread[0]
              ? {
                  label: `Read ${unread[0].path.split("/").pop()}`,
                  action: () => {
                    setDeckOpen(false);
                    if (unread[0]) openFile(unread[0].path);
                  },
                }
              : {
                  label: "Preview comment",
                  action: () => {
                    setDeckOpen(false);
                    setPreviewOpen(true);
                  },
                }
          }
        />
      ) : null}

      <Dialog open={sheet !== null} onOpenChange={(o) => (o ? undefined : setSheet(null))}>
        <SheetContent side="right" className="gap-0 p-0" data-testid={sheet ? `desk-sheet-${sheet}` : undefined}>
          {sheet === "files" ? (
            <>
              <DialogHeader className="border-b border-line px-4 pb-3 pt-6">
                <DialogTitle>Files</DialogTitle>
                <DialogDescription>
                  {reviewedCount} of {textFiles.length} read. Taller means more lines changed.
                </DialogDescription>
              </DialogHeader>
              <RiverBank
                files={diff.files}
                findings={findings}
                reviewed={reviewedMap}
                skipped={skipped}
                changedSince={changedSince}
                selectedPath={currentFileObj?.path}
                onSelectFile={selectFile}
                onToggleRead={canReview ? (path) => void toggleFileReviewed(path) : undefined}
              />
            </>
          ) : sheet === "evidence" ? (
            <>
              <DialogHeader className="px-4 pb-0 pt-6">
                <DialogTitle>Findings and run</DialogTitle>
                <DialogDescription className="sr-only">Every finding, a guided walk, and facts about the run</DialogDescription>
              </DialogHeader>
              {evidencePane}
            </>
          ) : sheet === "about" ? (
            <>
              <DialogHeader className="border-b border-line px-4 pb-3 pt-6">
                <DialogTitle>{title}</DialogTitle>
                <DialogDescription>
                  {summary && diff.files.length > 0
                    ? `${plural(summary.codeFilesChanged, "code file")}, ${plural(summary.testFilesChanged, "test file")}${unreadLines > 0 ? `, ${plural(unreadLines, "changed line")} to read` : ""}`
                    : line.headline}
                </DialogDescription>
              </DialogHeader>
              <div className="flex flex-col gap-5 overflow-y-auto p-4">
                <div className="grid grid-cols-2 gap-2">
                  {canReview ? (
                    <>
                      <Button variant="outline" disabled={rerunning} onClick={() => void handleRerun()}>
                        <RotateCw className={cn("size-4", rerunning && "animate-spin")} />
                        {rerunning ? "Starting" : "Run again"}
                      </Button>
                      <Button
                        variant="outline"
                        onClick={() => {
                          setSheet(null);
                          setPreviewOpen(true);
                        }}
                      >
                        Preview comment
                      </Button>
                    </>
                  ) : null}
                  <Button
                    variant="outline"
                    className="col-span-2"
                    data-testid="about-ask-btn"
                    disabled={!activeRun}
                    onClick={() => {
                      setSheet(null);
                      setAskOpen(true);
                    }}
                  >
                    Ask about this review
                  </Button>
                  <Button variant="outline" className={canReview ? "col-span-2" : "col-span-2"} data-testid="about-evidence" onClick={() => setSheet("evidence")}>
                    All findings and run facts
                  </Button>
                </div>
                {summary && diff.files.length > 0 ? (
                  <section className="flex flex-col gap-3">
                    <div className="flex items-center justify-between gap-3">
                      <RiskMeter score={summary.riskScore} level={summary.riskLevel} />
                      <Churn added={summary.totalAdded} deleted={summary.totalDeleted} className="text-[13px]" />
                    </div>
                    {walkthroughTabs}
                    {walkthroughPane}
                  </section>
                ) : null}
                <section className="flex flex-col gap-4 border-t border-line pt-4">{detailsPane}</section>
              </div>
            </>
          ) : null}
        </SheetContent>
      </Dialog>

      <Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
        <SheetContent side="right" data-testid="publish-preview-sheet" className="gap-5">
          <DialogHeader className="pb-0">
            <DialogTitle>Preview the GitHub comment</DialogTitle>
            <DialogDescription className="text-sm">
              See exactly what DiffOtter would say on commit <span className="font-mono text-xs">{shortSha(diff.head).slice(0, 8)}</span>.
              {publishGloballyEnabled
                ? " Live publishing is enabled globally; repository opt-in and write scopes are still enforced."
                : " Shadow mode is on, so nothing is posted and publishing stays disabled."}
            </DialogDescription>
          </DialogHeader>

          <dl className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-[10px] border border-line bg-surface-inset p-3 text-xs">
            <dt className="text-ink-subtle">Global guard</dt>
            <dd className={publishGloballyEnabled ? "font-medium text-ok" : "text-ink-muted"}>
              {publishGloballyEnabled ? "Opted in" : "Shadow (blocked)"}
            </dd>
            <dt className="text-ink-subtle">Repository opt-in</dt>
            <dd className={repoPublishEnabled ? "font-medium text-ok" : "text-ink-muted"}>
              {repoPublishEnabled ? "Enabled" : "Disabled"}
            </dd>
            {autoPublishMode ? (
              <>
                <dt className="text-ink-subtle">Auto-publish</dt>
                <dd className="font-mono text-ink-muted">{autoPublishMode}</dd>
              </>
            ) : null}
            <dt className="text-ink-subtle">Checks / PR scope</dt>
            <dd className="text-ink-muted">
              {canWriteChecks ? "checks:write" : "checks:read"} / {canWritePRs ? "pr:write" : "pr:read"}
            </dd>
            <dt className="text-ink-subtle">Snapshot ready</dt>
            <dd className={canPreviewPublish ? "font-medium text-ok" : "text-danger"}>
              {canPreviewPublish ? "Complete & matched" : "Incomplete"}
            </dd>
          </dl>

          {canPreviewPublish ? null : (
            <Alert variant="amber">
              <p className="text-[13px]">A preview needs a complete capture and a completed run. This snapshot does not have both.</p>
            </Alert>
          )}
          <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
            Output policy JSON (optional)
            <Textarea
              data-testid="preview-policy-json"
              aria-label="Output policy JSON"
              value={previewPolicyJSON}
              onChange={(e) => setPreviewPolicyJSON(e.target.value)}
              placeholder='{"schemaVersion":1,"output":{"sections":{"summary":true}}}'
              className="min-h-24 font-mono text-[12px] font-normal leading-relaxed"
              spellCheck={false}
            />
          </label>
          <div className="flex flex-wrap gap-2">
            <Button
              data-testid="generate-preview-btn"
              disabled={!canReview || !canPreviewPublish || previewLoading}
              onClick={() => void handleGeneratePublishPreview()}
            >
              {previewLoading ? "Writing" : publishIntents.length > 0 ? "Write a new preview" : "Write a preview"}
            </Button>
            <Button
              variant="outline"
              data-testid="publish-check-btn"
              disabled={!canOperate || !publishGloballyEnabled || !repoPublishEnabled || !canPreviewPublish || !canWriteChecks || Boolean(publishingMode)}
              onClick={() => void handlePublishLive("advisory_check")}
            >
              {publishingMode === "advisory_check" ? "Publishing" : "Publish check"}
            </Button>
            <Button
              variant="outline"
              data-testid="publish-review-btn"
              disabled={!canOperate || !publishGloballyEnabled || !repoPublishEnabled || !canPreviewPublish || !canWritePRs || Boolean(publishingMode)}
              onClick={() => void handlePublishLive("review_comment")}
            >
              {publishingMode === "review_comment" ? "Publishing" : "Publish review"}
            </Button>
          </div>

          {publishIntents.length === 0 ? (
            canPreviewPublish ? <p className="text-sm text-ink-muted">No previews for this run yet.</p> : null
          ) : (
            publishIntents.map((pi, i) => (
              <article key={pi.id} data-testid={`publish-intent-${pi.id}`} data-publish-state={pi.state} className="flex flex-col gap-2">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="text-sm font-semibold text-ink">
                    {publishIntentLabel(pi.state, i === 0)}{" "}
                    <span className="font-normal text-ink-subtle">
                      with {plural(pi.inlineCount, "line comment")}
                    </span>
                  </h3>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void copyText(`pi-${pi.id}`, pi.summaryBody)}
                  >
                    {copiedKey === `pi-${pi.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                    {copiedKey === `pi-${pi.id}` ? "Copied" : "Copy"}
                  </Button>
                </div>
                {pi.lastError ? (
                  <p className="m-0 text-xs font-medium text-ink-muted" role="status">
                    {pi.lastError}
                  </p>
                ) : null}
                <p className="m-0 text-xs text-ink-muted" data-testid={`publish-intent-exact-label-${pi.id}`}>
                  Exact markdown as it would be posted, shown unmodified:
                </p>
                <pre
                  data-testid={`publish-intent-body-${pi.id}`}
                  className="m-0 whitespace-pre-wrap break-words rounded-[10px] border border-line bg-surface-inset p-3.5 font-mono text-xs leading-relaxed text-ink"
                >
                  {pi.summaryBody}
                </pre>
                {pi.externalUrl ? (
                  <a
                    href={pi.externalUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-ink-muted underline underline-offset-4 hover:text-ink"
                  >
                    View on GitHub <ExternalLink className="size-3" />
                  </a>
                ) : null}
              </article>
            ))
          )}
        </SheetContent>
      </Dialog>

      <AskDrawer
        open={askOpen}
        onOpenChange={setAskOpen}
        runId={activeRun?.id ?? ""}
        snapshotId={snapshotId}
        headSha={diff.head}
        baseSha={diff.base}
        workspace={workspace}
        onSelectFinding={openAskFindingCitation}
        onSelectFile={openAskFileCitation}
      />
    </div>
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
}) {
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
