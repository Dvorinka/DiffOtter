import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  type Finding,
  type Installation,
  type PullRequestRevision,
  type Repository,
} from "@/api/client";
import { Alert, Skeleton } from "@/components/ui/primitives";
import { Button } from "@/components/ui/button";
import { AskDrawer } from "@/components/AskDrawer";
import { Deck } from "@/components/Deck";
import { Churn, RiskMeter } from "@/components/StatusBadges";
import { useDisplayPrefs } from "@/lib/prefs";
import { useNarrow } from "@/lib/useNarrow";
import { cn } from "@/lib/utils";
import { describeRun, isDecided, plural } from "@/lib/verdict";
import { DeskDock } from "./reviewdesk/DeskDock";
import { DeskHeader, HistoricalAlert } from "./reviewdesk/DeskHeader";
import { DeskSheet } from "./reviewdesk/DeskSheet";
import { DetailsPane } from "./reviewdesk/DetailsPane";
import { DiffPane } from "./reviewdesk/DiffPane";
import { DispositionEditor } from "./reviewdesk/DispositionEditor";
import { EvidencePane, InspectorRail } from "./reviewdesk/EvidencePane";
import { FilesPane } from "./reviewdesk/FilesPane";
import { FinishingTouchesPane } from "./reviewdesk/FinishingTouches";
import { PreReviewPanel } from "./reviewdesk/PreReviewPanel";
import { PublishPreviewSheet } from "./reviewdesk/PublishPreviewSheet";
import { RiverSection } from "./reviewdesk/RiverSection";
import { SinceLastLook } from "./reviewdesk/SinceLastLook";
import {
  isLargeReview,
  nextUnreadInOrder,
  orderReviewFiles,
  reviewProgress,
  type FileCategoryFilter,
  type FileSortMode,
} from "./reviewdesk/reviewFiles";
import { useReviewDeskController } from "./reviewdesk/useReviewDeskController";
import { useReviewDeskSnapshot } from "./reviewdesk/useReviewDeskSnapshot";
import {
  LinkedIssues,
  WalkthroughPane,
  WalkthroughTabs,
} from "./reviewdesk/Walkthrough";

interface ReviewDeskPageProps {
  repoFullName: string;
  snapshotId: string;
  /** From a deep link: open on this file or finding. */
  target?: { file?: string; finding?: string };
  allRevisions: PullRequestRevision[];
  workspace: string;
  onBack: () => void;
  onSelectSnapshot: (snapshotId: string) => void;
  onFilesLoaded?: (paths: string[]) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenPolicy?: () => void;
  localMode?: boolean;
  localCaptureMode?: "working_tree" | "staged" | "base";
  onSwitchLocalMode?: (mode: "working_tree" | "staged" | "base") => void;
  localAutoRefresh?: boolean;
  localStatePersistError?: string;
  onRefreshRevisions?: () => void;
  /** Absolute checkout root from /v1/meta; only present in local mode on loopback. */
  localRoot?: string;
  localStatePersisted?: boolean;
  publishGloballyEnabled?: boolean;
  repoPublishEnabled?: boolean;
  autoPublishMode?: string;
  installations?: Installation[];
  repoObj?: Repository;
  canReview?: boolean;
  canOperate?: boolean;
  workMode?: "overview" | "triage";
}

export function ReviewDeskPage({
  repoFullName,
  snapshotId,
  target,
  allRevisions,
  workspace,
  onBack,
  onSelectSnapshot,
  onFilesLoaded,
  onNotify,
  onOpenPolicy,
  localMode = false,
  localCaptureMode = "working_tree",
  onSwitchLocalMode,
  localAutoRefresh = false,
  localStatePersistError,
  onRefreshRevisions,
  localRoot,
  localStatePersisted = false,
  publishGloballyEnabled = false,
  repoPublishEnabled = false,
  autoPublishMode,
  installations = [],
  repoObj,
  canReview = true,
  canOperate = true,
  workMode = "overview",
}: ReviewDeskPageProps): React.ReactElement {
  const narrow = useNarrow();
  const [prefs, updatePrefs] = useDisplayPrefs();
  const diffMode = prefs.diffMode;
  const setDiffMode = useCallback((mode: "unified" | "split") => updatePrefs({ diffMode: mode }), [updatePrefs]);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [focusMode, setFocusMode] = useState(false);
  const [walkthroughTab, setWalkthroughTab] = useState<"summary" | "flow" | "stack" | null>(null);
  const [stackLayer, setStackLayer] = useState<string>("");
  const [explainOpen, setExplainOpen] = useState(false);
  const [subsystemFilter, setSubsystemFilter] = useState<string>("");
  const [inspectorTab, setInspectorTab] = useState<"findings" | "tour" | "run">("findings");
  const [previewOpen, setPreviewOpen] = useState(false);
  const [askOpen, setAskOpen] = useState(false);
  const [fileQuery, setFileQuery] = useState<string>("");
  const [hideReviewed, setHideReviewed] = useState<boolean>(false);
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(new Set());
  const [fileSort, setFileSort] = useState<FileSortMode | null>(null);
  const [fileCategoryFilter, setFileCategoryFilter] = useState<FileCategoryFilter>("all");
  const [showLowSignal, setShowLowSignal] = useState<boolean | null>(null);
  const [evidenceCollapsed, setEvidenceCollapsed] = useState<boolean>(false);

  const revisionMeta = useMemo(
    () => allRevisions.find((r) => r.snapshotId === snapshotId),
    [allRevisions, snapshotId],
  );

  const siblingRevisions = useMemo(() => {
    if (!revisionMeta) return [];
    return [...allRevisions]
      .filter(
        (r) =>
          r.pullRequestNumber === revisionMeta.pullRequestNumber &&
          r.repositoryId === revisionMeta.repositoryId,
      )
      .sort((a, b) => Date.parse(b.createdAt ?? "") - Date.parse(a.createdAt ?? ""));
  }, [allRevisions, revisionMeta]);

  const latestSibling = siblingRevisions[0];
  const isHistorical = Boolean(latestSibling && latestSibling.snapshotId !== snapshotId);

  const snapshot = useReviewDeskSnapshot({
    snapshotId,
    workspace,
    localMode,
    localAutoRefresh,
    onNotify,
    onRefreshRevisions,
  });

  const {
    diff,
    summary,
    since,
    runs,
    selectedRunId,
    setSelectedRunId,
    findings,
    notes,
    suppressed,
    publishIntents,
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
    handleRerunChecks,
    handleIgnoreCheck,
  } = snapshot;

  const diffFiles = useMemo(() => diff?.files ?? [], [diff]);
  const largeReview = useMemo(() => isLargeReview(diffFiles), [diffFiles]);
  const findingsByFileForOrder = useMemo(() => {
    const map = new Map<string, Finding[]>();
    for (const finding of findings) {
      const path = finding.evidence[0]?.path;
      if (!path) continue;
      map.set(path, [...(map.get(path) ?? []), finding]);
    }
    return map;
  }, [findings]);
  const sortMode: FileSortMode = fileSort ?? (largeReview ? "impact" : "patch");
  const visibleLowSignal = showLowSignal ?? !largeReview;
  const orderedInfos = useMemo(
    () => orderReviewFiles(diffFiles, findingsByFileForOrder, sortMode),
    [diffFiles, findingsByFileForOrder, sortMode],
  );
  const orderedFiles = useMemo(() => orderedInfos.map((info) => info.file), [orderedInfos]);

  const currentRevisionIndex = siblingRevisions.findIndex((r) => r.snapshotId === snapshotId);
  const previousHead =
    (since?.previousHead && since.previousHead.trim()) ||
    (currentRevisionIndex >= 0 ? siblingRevisions[currentRevisionIndex + 1]?.head : undefined);
  const latestHead = latestSibling?.head;

  const {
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
  } = useReviewDeskController({
    snapshot,
    snapshotId,
    workspace,
    canReview,
    canOperate,
    onNotify,
    target,
    localRoot,
    editorPref: prefs.editor,
    setDiffMode,
    setFocusMode,
    orderedFiles,
  });

  useEffect(() => {
    onFilesLoaded?.(diff?.files.map((f) => f.path) ?? []);
  }, [diff, onFilesLoaded]);

  // On a large review, start at the most important file instead of leaving the
  // patch-order first file selected while the list is sorted by impact.
  const autoPick = useRef<{ snapshotId: string; path: string }>({ snapshotId: "", path: "" });
  const runDetailsReady = selectedRunId === loadedRunId;
  useEffect(() => {
    if (!largeReview || loading || !runDetailsReady || error || !diff) return;
    if (target?.file || target?.finding) return;
    const firstOrdered = orderedFiles[0];
    if (!firstOrdered || !currentFileObj) return;
    const prior = autoPick.current.snapshotId === snapshotId ? autoPick.current.path : "";
    const isDefault = currentFileObj.path === diff.files[0]?.path;
    const isAuto = Boolean(prior) && currentFileObj.path === prior;
    if ((isDefault || isAuto) && firstOrdered.path !== currentFileObj.path) {
      autoPick.current = { snapshotId, path: firstOrdered.path };
      selectFile(firstOrdered.path);
    }
  }, [largeReview, loading, runDetailsReady, error, diff, orderedFiles, currentFileObj, target, selectFile, snapshotId]);

  if (loading) {
    return (
      <div className="flex flex-col gap-5" data-testid="desk-loading" role="status" aria-label="Loading patch">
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
            Back to overview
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
  const nextUnread =
    nextUnreadInOrder(orderedFiles, reviewedMap, currentFileObj?.path) ??
    nextUnreadInOrder(diff.files, reviewedMap, currentFileObj?.path);
  const progress = reviewProgress(diff.files, reviewedMap);
  const unreadInfos = orderedInfos.filter((info) => !info.file.binary && !reviewedMap.get(info.file.path));
  const importantUnread = unreadInfos.filter((info) => !info.lowSignal);
  const priorityFiles = (importantUnread.length > 0 ? importantUnread : unreadInfos).slice(0, 5);
  const riverClear = textFiles.length > 0 && unread.length === 0 && open.length === 0;

  const triageActive = canReview && workMode === "triage";
  const blockStep = !diff.complete || diff.files.length === 0 || activeRun?.state === "failed";
  const canMarkCurrent = Boolean(canReview && !blockStep && currentFileObj && !currentFileObj.binary && !isRead);
  /** The one thing to do now. It sits under the thumb on a phone. */
  const step: { label: string; hint?: string; testId?: string; busy?: boolean; action: () => void } =
    isHistorical && latestSibling
      ? { label: "Go to latest", hint: "This is an older commit", action: () => onSelectSnapshot(latestSibling.snapshotId) }
      : activeRun?.state === "pending"
        ? { label: "Check again", hint: "The run has not finished", action: () => void loadSnapshot() }
        : blockStep
          ? {
              label: rerunning ? "Starting" : triageActive ? "Run again" : "Review again",
              busy: rerunning,
              action: () => void handleRerun(),
            }
          : !canReview
            ? nextUnread
              ? { label: "Next file", hint: nextUnread.path.split("/").pop(), action: () => openFile(nextUnread.path) }
              : { label: "Findings", hint: "Read-only access", action: () => setSheet("evidence") }
            : canMarkCurrent && currentFileObj
              ? {
                  label: "Mark as read",
                  hint: nextUnread ? `then ${nextUnread.path.split("/").pop()}` : "the last one",
                  testId: "dock-mark-read",
                  action: () => void readAndAdvance(currentFileObj.path),
                }
              : nextUnread
                ? { label: "Next unread", hint: nextUnread.path.split("/").pop(), action: () => openFile(nextUnread.path) }
                : triageActive && open.length > 0
                  ? { label: `Decide ${plural(open.length, "finding")}`, hint: "Every file is read", action: () => setDeckOpen(true) }
                  : { label: "Preview comment", hint: triageActive ? "All read and decided" : "Watch mode", action: () => setPreviewOpen(true) };

  const dispositionEditor = selectedFinding && triageActive ? (
    <DispositionEditor
      selectedFinding={selectedFinding}
      canReview={canReview}
      dispositionDraft={dispositionDraft}
      onDispositionDraftChange={setDispositionDraft}
      dispositionNote={dispositionNote}
      onDispositionNoteChange={setDispositionNote}
      savingDisp={savingDisp}
      onSaveDisposition={saveDisposition}
      sheetOpen={sheet !== null}
      onJumpToFinding={jumpToFinding}
      audits={audits}
      showAudits={showAudits}
      onToggleAudits={() => setShowAudits((v) => !v)}
      onProposeLearnedRule={proposeLearnedRule}
      onOpenPolicy={onOpenPolicy}
    />
  ) : null;

  const evidencePane = (
    <EvidencePane
      inspectorTab={inspectorTab}
      onInspectorTabChange={setInspectorTab}
      findings={findings}
      filteredFindings={filteredFindings}
      findingCategories={findingCategories}
      severityFilter={severityFilter}
      onSeverityFilterChange={setSeverityFilter}
      categoryFilter={categoryFilter}
      onCategoryFilterChange={setCategoryFilter}
      batchCandidates={batchCandidates}
      batchScope={batchScope}
      onBatchScopeChange={setBatchScope}
      currentFileObj={currentFileObj}
      canReview={canReview}
      triageActive={triageActive}
      batchConfirm={batchConfirm}
      onBatchConfirmChange={setBatchConfirm}
      batchBusy={batchBusy}
      onApplyBatchDisposition={applyBatchDisposition}
      selectedFindingId={selectedFindingId}
      onSelectedFindingIdChange={setSelectedFindingId}
      sheetOpen={sheet !== null}
      onJumpToFinding={jumpToFinding}
      copiedKey={copiedKey}
      onCopyText={copyText}
      suppressed={suppressed}
      showSuppressed={showSuppressed}
      onToggleSuppressed={() => setShowSuppressed((v) => !v)}
      activeRun={activeRun}
      runs={runs}
      selectedRunId={selectedRunId}
      onSelectedRunIdChange={setSelectedRunId}
      skipped={skipped}
      tourItems={tourItems}
      tourAt={tourAt}
      tourItem={tourItem}
      onGoToStep={goToStep}
      diffFilesLength={diff.files.length}
      dispositionEditor={dispositionEditor}
      onCollapse={() => setEvidenceCollapsed(true)}
      priorityFiles={priorityFiles}
      onSelectFile={selectFile}
      progress={progress}
      largeReview={largeReview}
    />
  );

  const detailsPane = (
    <DetailsPane
      repoFullName={repoFullName}
      diff={diff}
      activeRun={activeRun}
      copiedKey={copiedKey}
      onCopyText={copyText}
      onDownloadExport={handleDownloadExport}
      snapshotId={snapshotId}
      selectedFindingId={selectedFindingId}
      currentFileObj={currentFileObj}
    />
  );

  const preReviewPane = !summary ? null : (
    <PreReviewPanel
      summary={summary}
      activeRun={activeRun}
      canOperate={canOperate}
      ignoreReasons={ignoreReasons}
      onIgnoreReasonChange={(checkId, value) =>
        setIgnoreReasons((prev) => ({ ...prev, [checkId]: value }))
      }
      checksBusy={checksBusy}
      onIgnoreCheck={handleIgnoreCheck}
      confirmRerun={confirmRerun}
      onConfirmRerunChange={setConfirmRerun}
      onRerunChecks={handleRerunChecks}
      checkError={checkError}
    />
  );

  const finishingTouches = activeRun?.finishingTouches ?? [];
  const finishingTouchesPane = (
    <FinishingTouchesPane
      finishingTouches={finishingTouches}
      copiedKey={copiedKey}
      onCopy={(key, text) => void copyText(key, text)}
      onDownload={(filename, text) => downloadTextFile(filename, text)}
    />
  );

  const walkthroughPane = (
    <WalkthroughPane
      summary={summary}
      walkthroughTab={walkthroughTab}
      title={title}
      diff={diff}
      findings={findings}
      currentFileObj={currentFileObj}
      findingsByFile={findingsByFile}
      onSelectSubsystem={(sub) => {
        setSubsystemFilter((prev) => (prev === sub ? "" : sub));
        setSheet((cur) => (cur ? "files" : null));
      }}
      onSelectFile={selectFile}
      onJumpToFinding={jumpToFinding}
      stackLayer={stackLayer}
      onSelectLayer={setStackLayer}
      explainOpen={explainOpen}
      onToggleExplain={() => setExplainOpen((v) => !v)}
      preReviewPane={preReviewPane}
      finishingTouchesPane={finishingTouchesPane}
    />
  );

  const walkthroughTabs = (
    <WalkthroughTabs
      walkthroughTab={walkthroughTab}
      onWalkthroughTabChange={(v) => setWalkthroughTab((cur) => (cur === v ? null : v))}
    />
  );

  const dockSlot = document.getElementById("dock");

  return (
    <div className="flex flex-col" data-testid="review-desk">
      {/* What am I looking at */}
      <DeskHeader
        narrow={narrow}
        revisionMeta={revisionMeta}
        localMode={localMode}
        title={title}
        snapshotId={snapshotId}
        siblingRevisions={siblingRevisions}
        onSelectSnapshot={onSelectSnapshot}
        onBack={onBack}
        diffHead={diff.head}
        line={line}
        detailsOpen={detailsOpen}
        onToggleDetails={() => setDetailsOpen((o) => !o)}
        focusMode={focusMode}
        onToggleFocusMode={() => setFocusMode((prev) => !prev)}
        askOpen={askOpen}
        onOpenAsk={() => setAskOpen(true)}
        activeRun={activeRun}
        canReview={canReview}
        canPreviewPublish={canPreviewPublish}
        rerunning={rerunning}
        onRerun={handleRerun}
        workMode={workMode}
        onCopyForAgent={() => {
          const text = findings
            .filter((f) => !f.suppressed && (f.disposition === "open" || !f.disposition))
            .map((f) => {
              const ev = f.evidence?.[0];
              const loc = ev ? `${ev.path}:${ev.startLine}` : "unanchored";
              return `[${f.severity.toUpperCase()}] ${f.category} (${loc})\n${f.message}`;
            })
            .join("\n\n");
          const bundle = `# DiffOtter Findings (${repoFullName} / ${snapshotId})\n\n${text || "No open findings."}`;
          void navigator.clipboard?.writeText(bundle).then(
            () => onNotify("Copied open findings for your coding agent.", "ok"),
            () => onNotify("Clipboard unavailable in this browser.", "error"),
          );
        }}
        openCount={open.length}
        onOpenPreview={() => setPreviewOpen(true)}
        onOpenDeck={() => setDeckOpen(true)}
        onOpenAboutSheet={() => setSheet("about")}
      />

      {detailsOpen ? (
        <div data-testid="desk-details-panel" className="panel mt-3 flex flex-wrap items-end justify-between gap-x-8 gap-y-4 p-4">
          {detailsPane}
        </div>
      ) : null}

      <HistoricalAlert
        isHistorical={isHistorical}
        latestSibling={latestSibling}
        onSelectSnapshot={onSelectSnapshot}
      />

      <SinceLastLook since={since} onSelectFile={selectFile} />

      {(() => {
        const fixedList = findings.filter((f) => (f as { lifecycleState?: string }).lifecycleState === "fixed");
        if (fixedList.length === 0) return null;
        return (
          <details className="panel mt-3 px-4 py-2.5 text-[13px]" data-testid="desk-fixed-on-the-way">
            <summary className="cursor-pointer font-medium text-ok">
              Fixed on the way ({fixedList.length})
            </summary>
            <ul className="mt-2 divide-y divide-line">
              {fixedList.map((f) => (
                <li key={f.id} className="py-1.5 text-ink-muted">
                  <span className="font-mono text-xs text-ink-subtle">{f.category}</span>: {f.message}
                </li>
              ))}
            </ul>
          </details>
        );
      })()}

      {/* The river stays in view while the diff scrolls under it */}
      <RiverSection
        snapshotId={snapshotId}
        diff={diff}
        findings={findings}
        reviewedMap={reviewedMap}
        skipped={skipped}
        changedSince={changedSince}
        selectedPath={currentFileObj?.path}
        selectedFindingId={selectedFindingId}
        onSelectFile={selectFile}
        onSelectFinding={jumpToFinding}
        reviewedCount={reviewedCount}
        textFiles={textFiles}
        unread={unread}
        localStatePersisted={localStatePersisted}
        localStatePersistError={localStatePersistError}
        riverClear={riverClear}
        activeRun={activeRun}
        onPreviewComment={() => setPreviewOpen(true)}
        onDownloadPrompt={() => handleDownloadExport("prompt")}
        isLarge={largeReview}
        orderedFiles={orderedInfos}
        currentFileObj={currentFileObj}
        isRead={isRead}
        canReview={canReview}
        onReadAndAdvance={readAndAdvance}
      />

      {summary && diff.files.length > 0 && !focusMode ? (
        <div className="mb-3 mt-1 hidden flex-col gap-3 lg:flex" data-testid="walkthrough-summary">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            {walkthroughTabs}
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px] text-ink-subtle">
              <RiskMeter score={summary.riskScore} level={summary.riskLevel} />
              {!largeReview ? (
                <>
                  <span className="hidden sm:inline">
                    {plural(summary.codeFilesChanged, "code file")}, {plural(summary.testFilesChanged, "test file")}
                  </span>
                  <Churn added={summary.totalAdded} deleted={summary.totalDeleted} />
                </>
              ) : null}
            </div>
          </div>

          {walkthroughPane}
          <LinkedIssues issueContext={revisionMeta?.issueContext} />
        </div>
      ) : null}

      <div
        className={cn(
          "grid grid-cols-1 items-start gap-3",
          !focusMode &&
            (evidenceCollapsed
              ? largeReview
                ? "lg:grid-cols-[248px_minmax(0,1fr)_52px] xl:grid-cols-[288px_minmax(0,1fr)_52px]"
                : "lg:grid-cols-[232px_minmax(0,1fr)_52px] xl:grid-cols-[264px_minmax(0,1fr)_52px]"
              : largeReview
                ? "lg:grid-cols-[248px_minmax(0,1fr)_308px] xl:grid-cols-[288px_minmax(0,1fr)_336px]"
                : "lg:grid-cols-[232px_minmax(0,1fr)_292px] xl:grid-cols-[264px_minmax(0,1fr)_320px]"),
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
          <FilesPane
            files={orderedInfos}
            totalFiles={diff.files.length}
            currentFileObj={currentFileObj}
            unchangedPrior={unchangedPrior}
            changedSince={changedSince}
            onCarryOverUnchanged={carryOverUnchanged}
            subsystemFilter={subsystemFilter}
            onClearSubsystemFilter={() => setSubsystemFilter("")}
            reviewedMap={reviewedMap}
            skipped={skipped}
            onSelectFile={selectFile}
            canReview={canReview}
            onToggleFileReviewed={toggleFileReviewed}
            onMarkFolderReviewed={markFolderReviewed}
            fileQuery={fileQuery}
            onFileQueryChange={setFileQuery}
            hideReviewed={hideReviewed}
            onHideReviewedChange={setHideReviewed}
            categoryFilter={fileCategoryFilter}
            onCategoryFilterChange={setFileCategoryFilter}
            showLowSignal={visibleLowSignal}
            onShowLowSignalChange={setShowLowSignal}
            sortMode={sortMode}
            onSortModeChange={setFileSort}
            collapsedDirs={collapsedDirs}
            onCollapsedDirsChange={setCollapsedDirs}
          />
        </aside>

        {/* Diff */}
        <DiffPane
          sectionRef={diffRef}
          diff={diff}
          currentFileObj={currentFileObj}
          activeRun={activeRun}
          navSlide={navSlide}
          fileAt={fileAt}
          openFile={openFile}
          localMode={localMode}
          localCaptureMode={localCaptureMode}
          onSwitchLocalMode={onSwitchLocalMode}
          findings={findings}
          notes={notes}
          diffMode={diffMode}
          onModeChange={setDiffMode}
          highlightedAnchor={highlightedAnchor}
          selectedFindingId={selectedFindingId}
          onSelectFinding={(id) => {
            setSelectedFindingId(id);
            setInspectorTab("findings");
          }}
          reviewed={isRead}
          changedSince={currentFileObj ? changedSince.has(currentFileObj.path) : false}
          canReview={triageActive}
          nextUnread={nextUnread}
          isRead={isRead}
          onReadAndAdvance={readAndAdvance}
          onToggleReviewed={canReview && currentFileObj ? () => void readAndAdvance(currentFileObj.path) : undefined}
          onQuickDisposition={triageActive ? async (id, to) => void (await decideFinding(id, to)) : undefined}
          onCreateNote={triageActive ? handleCreateNote : undefined}
          onToggleNoteResolved={triageActive ? handleToggleNoteResolved : undefined}
          editorUrl={editorUrl}
        />

        {/* Evidence */}
        <aside
          aria-label="Evidence"
          data-evidence-collapsed={evidenceCollapsed ? "true" : "false"}
          className={cn(
            "panel min-w-0 flex-col overflow-hidden lg:sticky lg:max-h-[calc(100dvh-180px)]",
            diff.files.length > 0 ? "lg:top-[112px]" : "lg:top-4",
            focusMode ? "hidden" : "hidden lg:flex",
          )}
        >
          {evidenceCollapsed ? (
            <InspectorRail
              onExpand={() => setEvidenceCollapsed(false)}
              onSelectTab={(tab) => {
                setInspectorTab(tab);
                setEvidenceCollapsed(false);
              }}
              findingsCount={findings.length}
            />
          ) : (
            evidencePane
          )}
        </aside>
      </div>

      <DeskDock
        dockSlot={dockSlot}
        diffFilesLength={diff.files.length}
        fileAt={fileAt}
        step={step}
        open={open}
        canReview={canReview}
        triageActive={triageActive}
        onOpenFiles={() => setSheet("files")}
        onOpenEvidence={() => setSheet("evidence")}
        onOpenDeck={() => setDeckOpen(true)}
      />

      {triageActive ? (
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

      <DeskSheet
        sheet={sheet}
        onSheetChange={setSheet}
        diff={diff}
        findings={findings}
        reviewedMap={reviewedMap}
        skipped={skipped}
        changedSince={changedSince}
        currentFileObj={currentFileObj}
        onSelectFile={selectFile}
        canReview={canReview}
        onToggleFileReviewed={toggleFileReviewed}
        reviewedCount={reviewedCount}
        textFilesCount={textFiles.length}
        title={title}
        summary={summary}
        unreadLines={unreadLines}
        line={line}
        activeRun={activeRun}
        rerunning={rerunning}
        onRerun={handleRerun}
        onOpenPreview={() => setPreviewOpen(true)}
        onOpenAsk={() => setAskOpen(true)}
        evidencePane={evidencePane}
        walkthroughTabs={walkthroughTabs}
        walkthroughPane={walkthroughPane}
        detailsPane={detailsPane}
      />

      <PublishPreviewSheet
        previewOpen={previewOpen}
        onPreviewOpenChange={setPreviewOpen}
        diffHead={diff.head}
        publishGloballyEnabled={publishGloballyEnabled}
        repoPublishEnabled={repoPublishEnabled}
        autoPublishMode={autoPublishMode}
        canWriteChecks={canWriteChecks}
        canWritePRs={canWritePRs}
        canPreviewPublish={canPreviewPublish}
        previewPolicyJSON={previewPolicyJSON}
        onPreviewPolicyJSONChange={setPreviewPolicyJSON}
        canReview={canReview}
        canOperate={canOperate}
        previewLoading={previewLoading}
        publishingMode={publishingMode}
        publishIntents={publishIntents}
        copiedKey={copiedKey}
        onCopyText={copyText}
        onGeneratePreview={handleGeneratePublishPreview}
        onPublishLive={handlePublishLive}
        previousHead={previousHead}
        latestHead={latestHead}
        snapshotComplete={diff.complete}
        activeRunState={activeRun?.state}
        runIncompleteReasons={activeRun?.incompleteReasons}
        snapshotIncompleteReasons={diff.incompleteReasons}
      />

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
