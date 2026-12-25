import React from "react";
import type { DiffFile, Finding, PullRequestRevision, SnapshotDiff, SnapshotSummaryResponse } from "@/api/client";
import { ChangeFlowDiagram } from "@/components/ChangeFlowDiagram";
import { ChangeStackPane } from "@/components/ChangeStackPane";
import { Segmented } from "@/components/Page";

export interface WalkthroughTabsProps {
  walkthroughTab: "summary" | "flow" | "stack" | null;
  onWalkthroughTabChange: (value: "summary" | "flow" | "stack") => void;
}

export function WalkthroughTabs({
  walkthroughTab,
  onWalkthroughTabChange,
}: WalkthroughTabsProps): React.ReactElement {
  return (
    <Segmented
      label="About this patch"
      value={walkthroughTab}
      onChange={onWalkthroughTabChange}
      options={[
        { value: "summary", label: "What changed", testId: "walkthrough-tab-summary" },
        { value: "flow", label: "Change flow", testId: "walkthrough-tab-flow" },
        { value: "stack", label: "Change stack", testId: "walkthrough-tab-stack" },
      ]}
    />
  );
}

export interface WalkthroughPaneProps {
  summary: SnapshotSummaryResponse | null;
  walkthroughTab: "summary" | "flow" | "stack" | null;
  title: string;
  diff: SnapshotDiff;
  findings: Finding[];
  currentFileObj: DiffFile | null;
  findingsByFile: Map<string, Finding[]>;
  onSelectSubsystem: (subsystem: string) => void;
  onSelectFile: (path: string) => void;
  onJumpToFinding: (finding: Finding) => void;
  stackLayer: string;
  onSelectLayer: (layer: string) => void;
  explainOpen: boolean;
  onToggleExplain: () => void;
  preReviewPane: React.ReactNode;
  finishingTouchesPane: React.ReactNode;
}

export function WalkthroughPane({
  summary,
  walkthroughTab,
  title,
  diff,
  findings,
  currentFileObj,
  findingsByFile,
  onSelectSubsystem,
  onSelectFile,
  onJumpToFinding,
  stackLayer,
  onSelectLayer,
  explainOpen,
  onToggleExplain,
  preReviewPane,
  finishingTouchesPane,
}: WalkthroughPaneProps): React.ReactElement | null {
  if (!summary) return null;
  if (walkthroughTab === "flow") {
    return (
      <ChangeFlowDiagram
        title={title}
        baseSha={diff.base}
        headSha={diff.head}
        riskLevel={summary.riskLevel}
        riskScore={summary.riskScore}
        files={diff.files}
        findings={findings}
        selectedFile={currentFileObj?.path}
        onSelectSubsystem={onSelectSubsystem}
        onSelectFile={(path) => {
          const first = findingsByFile.get(path)?.[0];
          if (first) onJumpToFinding(first);
          else onSelectFile(path);
        }}
      />
    );
  }
  if (walkthroughTab === "stack") {
    return (
      <ChangeStackPane
        stack={summary.changeStack}
        selectedLayer={stackLayer}
        onSelectLayer={onSelectLayer}
        explainOpen={explainOpen}
        onToggleExplain={onToggleExplain}
      />
    );
  }
  if (walkthroughTab === "summary") {
    return (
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
    );
  }
  return null;
}

export interface LinkedIssuesProps {
  issueContext: PullRequestRevision["issueContext"];
}

export function LinkedIssues({ issueContext }: LinkedIssuesProps): React.ReactElement | null {
  if (!issueContext || issueContext.length === 0) return null;
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-surface-inset px-3 py-2 text-[12.5px]" data-testid="linked-issues">
      <span className="font-semibold text-ink">Linked issues</span>
      {issueContext.map((issue) => {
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
  );
}
