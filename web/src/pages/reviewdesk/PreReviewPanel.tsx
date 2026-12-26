import React from "react";
import type { Run, SnapshotSummaryResponse } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/primitives";

export interface PreReviewPanelProps {
  summary: SnapshotSummaryResponse;
  activeRun: Run | null;
  canOperate: boolean;
  ignoreReasons: Record<string, string>;
  onIgnoreReasonChange: (checkId: string, value: string) => void;
  checksBusy: boolean;
  onIgnoreCheck: (checkId: string) => void | Promise<void>;
  confirmRerun: boolean;
  onConfirmRerunChange: (value: boolean) => void;
  onRerunChecks: () => void | Promise<void>;
  checkError: string | null;
}

export function PreReviewPanel({
  summary,
  activeRun,
  canOperate,
  ignoreReasons,
  onIgnoreReasonChange,
  checksBusy,
  onIgnoreCheck,
  confirmRerun,
  onConfirmRerunChange,
  onRerunChecks,
  checkError,
}: PreReviewPanelProps): React.ReactElement {
  return (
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
                    onChange={(e) => onIgnoreReasonChange(check.id, e.target.value)}
                    placeholder="Reason for ignoring this check"
                    className="max-w-sm"
                    data-testid={`ignore-reason-${check.id}`}
                  />
                  <Button
                    type="button"
                    disabled={checksBusy || !(ignoreReasons[check.id] ?? "").trim()}
                    onClick={() => void onIgnoreCheck(check.id)}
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
                onClick={() => void onRerunChecks()}
                data-testid="confirm-rerun-checks"
              >
                Confirm re-run
              </Button>
              <Button type="button" onClick={() => onConfirmRerunChange(false)} data-testid="cancel-rerun-checks">
                Cancel
              </Button>
            </>
          ) : (
            <Button
              type="button"
              disabled={checksBusy}
              onClick={() => onConfirmRerunChange(true)}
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
}
