import React from "react";
import {
  Activity,
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  ListChecks,
  PanelRightClose,
  PanelRightOpen,
} from "lucide-react";
import type { DiffFile, Finding, Run, SuppressedFinding } from "@/api/client";
import { Churn, DispositionBadge, SeverityBadge } from "@/components/StatusBadges";
import { Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { SelectField } from "@/components/ui/primitives";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Tooltip } from "@/components/ui/tooltip";
import { asSentence, cn, formatTimestamp, stateLabel } from "@/lib/utils";
import { isSettled, plural } from "@/lib/verdict";
import type { BatchDisposition, TourItem } from "./helpers";
import { formatCount, type ReviewFileInfo, type ReviewProgress } from "./reviewFiles";

export interface EvidencePaneProps {
  inspectorTab: "findings" | "tour" | "run";
  onInspectorTabChange: (tab: "findings" | "tour" | "run") => void;
  findings: Finding[];
  filteredFindings: Finding[];
  findingCategories: string[];
  severityFilter: string;
  onSeverityFilterChange: (value: string) => void;
  categoryFilter: string;
  onCategoryFilterChange: (value: string) => void;
  batchCandidates: Finding[];
  batchScope: "filter" | "file";
  onBatchScopeChange: (scope: "filter" | "file") => void;
  currentFileObj: DiffFile | null;
  canReview: boolean;
  triageActive?: boolean;
  batchConfirm: BatchDisposition | null;
  onBatchConfirmChange: (value: BatchDisposition | null) => void;
  batchBusy: boolean;
  onApplyBatchDisposition: (disposition: BatchDisposition) => void | Promise<void>;
  selectedFindingId: string | null;
  onSelectedFindingIdChange: (id: string | null) => void;
  sheetOpen: boolean;
  onJumpToFinding: (finding: Finding) => void;
  copiedKey: string | null;
  onCopyText: (key: string, text: string) => void | Promise<void>;
  suppressed: SuppressedFinding[];
  showSuppressed: boolean;
  onToggleSuppressed: () => void;
  activeRun: Run | null;
  runs: Run[];
  selectedRunId: string;
  onSelectedRunIdChange: (id: string) => void;
  skipped: Map<string, string>;
  tourItems: TourItem[];
  tourAt: number;
  tourItem: TourItem | undefined;
  onGoToStep: (step: number) => void;
  diffFilesLength: number;
  dispositionEditor: React.ReactNode;
  onCollapse: () => void;
  priorityFiles: ReviewFileInfo[];
  onSelectFile: (path: string) => void;
  progress: ReviewProgress;
  largeReview: boolean;
}

export function EvidencePane({
  inspectorTab,
  onInspectorTabChange,
  findings,
  filteredFindings,
  findingCategories,
  severityFilter,
  onSeverityFilterChange,
  categoryFilter,
  onCategoryFilterChange,
  batchCandidates,
  batchScope,
  onBatchScopeChange,
  currentFileObj,
  canReview,
  triageActive = true,
  batchConfirm,
  onBatchConfirmChange,
  batchBusy,
  onApplyBatchDisposition,
  selectedFindingId,
  onSelectedFindingIdChange,
  sheetOpen,
  onJumpToFinding,
  copiedKey,
  onCopyText,
  suppressed,
  showSuppressed,
  onToggleSuppressed,
  activeRun,
  runs,
  selectedRunId,
  onSelectedRunIdChange,
  skipped,
  tourItems,
  tourAt,
  tourItem,
  onGoToStep,
  diffFilesLength,
  dispositionEditor,
  onCollapse,
  priorityFiles,
  onSelectFile,
  progress,
  largeReview,
}: EvidencePaneProps): React.ReactElement {
  return (
    <>
      <Tabs
        value={inspectorTab}
        onValueChange={(v) => onInspectorTabChange(v as "findings" | "tour" | "run")}
        className="flex min-h-0 flex-1 flex-col"
      >
        <div className="flex items-center gap-1.5 border-b border-line p-2.5">
          <TabsList className="grid min-w-0 flex-1 grid-cols-3">
            <TabsTrigger value="findings" data-testid="inspector-tab-findings" className="px-2 text-[12.5px]">
              Findings{findings.length > 0 ? ` ${findings.length}` : ""}
            </TabsTrigger>
            <TabsTrigger value="tour" data-testid="inspector-tab-tour" className="px-2 text-[12.5px]">Guide</TabsTrigger>
            <TabsTrigger value="run" data-testid="inspector-tab-run" className="px-2 text-[12.5px]">Run</TabsTrigger>
          </TabsList>
          <Tooltip content="Collapse panel" side="left">
            <button
              type="button"
              data-testid="evidence-collapse-btn"
              aria-label="Collapse findings panel"
              onClick={onCollapse}
              className="inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg text-ink-subtle hover:bg-surface-hover hover:text-ink"
            >
              <PanelRightClose className="size-4" />
            </button>
          </Tooltip>
        </div>

        <TabsContent value="findings" className="min-h-0 flex-1 overflow-y-auto">
          {findings.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2 px-4 pt-3">
              <SelectField
                aria-label="Filter findings by severity"
                value={severityFilter}
                onChange={(e) => onSeverityFilterChange(e.target.value)}
                className="h-7 border-transparent bg-transparent pl-0 text-ink-subtle hover:bg-transparent"
              >
                <option value="all">All severities</option>
                <option value="error">Errors only</option>
                <option value="warning">Warnings only</option>
                <option value="info">Notes only</option>
              </SelectField>
              {findingCategories.length > 1 ? (
                <SelectField
                  aria-label="Filter findings by category"
                  data-testid="finding-category-filter"
                  value={categoryFilter}
                  onChange={(e) => onCategoryFilterChange(e.target.value)}
                  className="h-7 border-transparent bg-transparent pl-0 text-ink-subtle hover:bg-transparent"
                >
                  <option value="all">All categories</option>
                  {findingCategories.map((cat) => (
                    <option key={cat} value={cat}>{cat}</option>
                  ))}
                </SelectField>
              ) : null}
            </div>
          ) : null}

          {findings.length > 0 && triageActive ? (
            <div
              className="mx-4 mb-3 flex flex-col gap-2 rounded-[10px] border border-line bg-surface-inset p-3"
              data-testid="batch-triage-bar"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[13px] text-ink-muted" data-testid="batch-triage-count">
                  <strong className="font-semibold text-ink">{batchCandidates.length}</strong> open{" "}
                  {plural(batchCandidates.length, "finding")} in{" "}
                  {batchScope === "file" && currentFileObj ? currentFileObj.path.split("/").pop() : "this filter"}
                </span>
                {currentFileObj ? (
                  <Segmented
                    label="Batch scope"
                    value={batchScope}
                    onChange={(value) => onBatchScopeChange(value)}
                    options={[
                      { value: "filter", label: "Filter", testId: "batch-scope-filter" },
                      { value: "file", label: "This file", testId: "batch-scope-file" },
                    ]}
                  />
                ) : null}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {(["accepted", "dismissed", "resolved"] as const).map((value) => (
                  <Button
                    key={value}
                    size="sm"
                    variant="outline"
                    data-testid={`batch-${value}-btn`}
                    disabled={!canReview || batchCandidates.length === 0 || batchBusy}
                    onClick={() => onBatchConfirmChange(value)}
                  >
                    {value === "accepted" ? "Accept" : value === "dismissed" ? "Dismiss" : "Resolve"}
                    {batchCandidates.length > 0 ? ` ${batchCandidates.length}` : ""}
                  </Button>
                ))}
              </div>
              {!canReview ? (
                <p className="text-xs text-ink-subtle">Read-only access: batch triage is disabled.</p>
              ) : null}
              {batchConfirm ? (
                <div className="flex flex-col gap-2 border-t border-line pt-2" data-testid="batch-confirm-panel">
                  <p className="text-[13px] text-ink">
                    Set {batchCandidates.length} open {plural(batchCandidates.length, "finding")} to{" "}
                    <strong>{batchConfirm}</strong>? Each change is saved and recorded in the audit history.
                  </p>
                  <div className="flex flex-wrap gap-1.5">
                    <Button
                      size="sm"
                      data-testid="batch-confirm-btn"
                      disabled={batchBusy || !canReview || batchCandidates.length === 0}
                      onClick={() => {
                        if (batchConfirm) void onApplyBatchDisposition(batchConfirm);
                      }}
                    >
                      {batchBusy ? "Saving" : `Confirm ${batchConfirm}`}
                    </Button>
                    <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => onBatchConfirmChange(null)}>
                      Cancel
                    </Button>
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}

          {filteredFindings.length === 0 ? (
            <div className="flex flex-col gap-3 p-4" data-testid="findings-empty">
              <div className="rounded-lg border border-line bg-surface-inset p-3">
                <p className="text-[13.5px] font-semibold leading-snug text-ink">
                  {findings.length > 0
                    ? "No findings match the active filters."
                    : activeRun?.state === "completed"
                      ? "No findings in this run."
                      : activeRun?.state === "pending"
                        ? "The run is still going."
                        : "No findings yet."}
                </p>
                <p className="mt-1 text-[13px] leading-relaxed text-ink-muted">
                  {findings.length > 0
                    ? "Clear the severity or category filter to see every finding."
                    : activeRun?.state === "completed"
                      ? "Nothing needs a decision. You can keep reading the remaining files."
                      : activeRun?.state === "pending"
                        ? "Findings appear here when it finishes. Start reading the most important files now."
                        : "The run did not complete, so this is not a clean verdict."}
                </p>
              </div>
              {priorityFiles.length > 0 ? (
                <section className="flex flex-col gap-1.5">
                  <h3 className="eyebrow">Most important unread files</h3>
                  <ul className="flex flex-col divide-y divide-line">
                    {priorityFiles.map((info) => (
                      <li key={info.file.path}>
                        <button
                          type="button"
                          data-testid={`priority-file-${info.file.path}`}
                          onClick={() => onSelectFile(info.file.path)}
                          className="flex w-full cursor-pointer items-center justify-between gap-3 rounded-md px-1.5 py-2 text-left hover:bg-surface-hover"
                        >
                          <span className="min-w-0">
                            <span className="block truncate text-[13px] font-medium text-ink">{info.name}</span>
                            <span className="block truncate text-[12px] text-ink-subtle">{info.directory}</span>
                          </span>
                          <Churn added={info.file.added} deleted={info.file.deleted} className="shrink-0 text-[12px]" />
                        </button>
                      </li>
                    ))}
                  </ul>
                </section>
              ) : null}
              {largeReview ? (
                <p className="text-[12.5px] leading-relaxed text-ink-subtle">
                  {formatCount(progress.totalChangedLines)} changed lines across {plural(progress.totalFiles, "file")}.{" "}
                  {progress.reviewedFiles} of {progress.textFiles} files read so far.
                </p>
              ) : null}
            </div>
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
                      onClick={() => (sheetOpen ? onSelectedFindingIdChange(active ? null : f.id) : onJumpToFinding(f))}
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
                      <span className="max-w-full truncate font-mono text-xs text-ink-subtle">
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
                                onClick={() => void onCopyText(`sug-${f.id}-${si}`, sug.diff)}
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
                    {active && triageActive ? dispositionEditor : null}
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
                onClick={onToggleSuppressed}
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
              <p className="text-[15px] font-semibold text-ink">{diffFilesLength > 0 ? "All read and decided" : "Nothing to walk through"}</p>
              {diffFilesLength > 0 ? <p className="text-sm text-ink-muted">Nothing here is waiting on you.</p> : null}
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
                <Button size="sm" onClick={() => onGoToStep(tourAt)}>Show me</Button>
                <Button size="sm" variant="outline" disabled={tourAt <= 0} onClick={() => onGoToStep(tourAt - 1)}>
                  Back
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="tour-next-btn"
                  disabled={tourAt >= tourItems.length - 1}
                  onClick={() => onGoToStep(tourAt + 1)}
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
                  onChange={(e) => onSelectedRunIdChange(e.target.value)}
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
}

export function InspectorRail({
  onExpand,
  onSelectTab,
  findingsCount,
}: {
  onExpand: () => void;
  onSelectTab: (tab: "findings" | "tour" | "run") => void;
  findingsCount: number;
}): React.ReactElement {
  return (
    <div className="flex flex-col items-center gap-2 p-1.5" data-testid="evidence-rail">
      <Tooltip content="Open findings panel" side="left">
        <button
          type="button"
          data-testid="evidence-expand-btn"
          aria-label="Open findings panel"
          onClick={onExpand}
          className="inline-flex size-9 cursor-pointer items-center justify-center rounded-lg border border-line bg-surface text-ink-muted hover:bg-surface-hover hover:text-ink"
        >
          <PanelRightOpen className="size-4" />
        </button>
      </Tooltip>
      <div className="my-0.5 h-px w-6 bg-line" aria-hidden="true" />
      <Tooltip content="Findings" side="left">
        <button
          type="button"
          aria-label="Open findings tab"
          onClick={() => onSelectTab("findings")}
          className="relative inline-flex size-9 cursor-pointer flex-col items-center justify-center rounded-lg text-ink-subtle hover:bg-surface-hover hover:text-ink"
        >
          <ListChecks className="size-4" />
          <span className="text-[10px] leading-none tabular-nums">{findingsCount}</span>
        </button>
      </Tooltip>
      <Tooltip content="Guide" side="left">
        <button
          type="button"
          aria-label="Open guide tab"
          onClick={() => onSelectTab("tour")}
          className="inline-flex size-9 cursor-pointer items-center justify-center rounded-lg text-ink-subtle hover:bg-surface-hover hover:text-ink"
        >
          <BookOpen className="size-4" />
        </button>
      </Tooltip>
      <Tooltip content="Run details" side="left">
        <button
          type="button"
          aria-label="Open run tab"
          onClick={() => onSelectTab("run")}
          className="inline-flex size-9 cursor-pointer items-center justify-center rounded-lg text-ink-subtle hover:bg-surface-hover hover:text-ink"
        >
          <Activity className="size-4" />
        </button>
      </Tooltip>
    </div>
  );
}
