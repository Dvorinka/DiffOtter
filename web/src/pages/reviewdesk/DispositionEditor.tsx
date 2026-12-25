import React from "react";
import type { Finding, FindingAudit } from "@/api/client";
import { Button } from "@/components/ui/button";
import { SelectField, Textarea } from "@/components/ui/primitives";
import { getRemediationGuidance } from "@/lib/remediation";
import type { FindingDisposition } from "./helpers";

export interface DispositionEditorProps {
  selectedFinding: Finding;
  canReview: boolean;
  dispositionDraft: FindingDisposition;
  onDispositionDraftChange: (value: FindingDisposition) => void;
  dispositionNote: string;
  onDispositionNoteChange: (value: string) => void;
  savingDisp: boolean;
  onSaveDisposition: () => void | Promise<void>;
  sheetOpen: boolean;
  onJumpToFinding: (finding: Finding) => void;
  audits: FindingAudit[];
  showAudits: boolean;
  onToggleAudits: () => void;
  onProposeLearnedRule: () => void | Promise<void>;
  onOpenPolicy?: () => void;
}

export function DispositionEditor({
  selectedFinding,
  canReview,
  dispositionDraft,
  onDispositionDraftChange,
  dispositionNote,
  onDispositionNoteChange,
  savingDisp,
  onSaveDisposition,
  sheetOpen,
  onJumpToFinding,
  audits,
  showAudits,
  onToggleAudits,
  onProposeLearnedRule,
  onOpenPolicy,
}: DispositionEditorProps): React.ReactElement {
  const evidence = selectedFinding.evidence[0];
  const guidance = getRemediationGuidance(selectedFinding);
  return (
    <div className="flex flex-col gap-2 px-4 pb-4" data-testid="disposition-editor">
      <section
        tabIndex={-1}
        data-testid="finding-why"
        aria-label="Why this finding was raised"
        className="rounded-md border border-line bg-surface-inset p-2.5 outline-none focus-visible:ring-2 focus-visible:ring-ink-subtle"
      >
        <p className="text-xs font-semibold text-ink">Why this finding</p>
        <p className="mt-1 text-[12.5px] leading-snug text-ink-muted">
          <span className="font-medium text-ink">{selectedFinding.severity} {selectedFinding.category || "finding"}</span>
          {evidence ? (
            <>
              {" "}anchored at{" "}
              <span className="break-all font-mono text-[11.5px] text-ink">
                {evidence.path}:{evidence.side === "old" ? "old" : "new"} L{evidence.startLine}
                {evidence.endLine > evidence.startLine ? `-${evidence.endLine}` : ""}
              </span>
            </>
          ) : null}
          . {selectedFinding.message}
        </p>
        {guidance ? (
          <p className="mt-1.5 border-t border-line pt-1.5 text-[12px] leading-snug text-ink-muted">
            <span className="font-medium text-ink">Fix:</span> {guidance.summary}{" "}
            <code className="break-words rounded bg-surface px-1 py-0.5 font-mono text-[11.5px] text-ink">{guidance.safeExample}</code>
          </p>
        ) : null}
        {selectedFinding.suggestions && selectedFinding.suggestions.length > 0 ? (
          <p className="mt-1.5 text-[12px] text-ink-muted">
            {selectedFinding.suggestions.length} suggested diff{selectedFinding.suggestions.length === 1 ? "" : "s"} available above; copy and apply manually.
          </p>
        ) : null}
      </section>
      <SelectField
        aria-label="Decision"
        data-testid="disposition-select"
        value={dispositionDraft}
        onChange={(e) => onDispositionDraftChange(e.target.value as FindingDisposition)}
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
        onChange={(e) => onDispositionNoteChange(e.target.value)}
        placeholder="Why? This stays in the history."
        className="min-h-14 text-[13px]"
      />
      <div className="flex items-center justify-between gap-2">
        {canReview ? (
          <Button size="sm" data-testid="disposition-save-btn" disabled={savingDisp} onClick={() => void onSaveDisposition()}>
            {savingDisp ? "Saving" : "Save decision"}
          </Button>
        ) : (
          <span className="text-[13px] text-ink-subtle">Read-only access</span>
        )}
        {sheetOpen ? (
          <Button size="sm" variant="outline" onClick={() => onJumpToFinding(selectedFinding)}>
            Show in the diff
          </Button>
        ) : null}
        {audits.length > 0 ? (
          <Button size="sm" variant="ghost" aria-expanded={showAudits} onClick={onToggleAudits}>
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
              <Button size="sm" variant="outline" data-testid="propose-learned-rule-btn" onClick={() => void onProposeLearnedRule()}>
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
  );
}
