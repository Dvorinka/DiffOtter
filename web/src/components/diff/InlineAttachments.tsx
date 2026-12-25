import React from "react";
import { Check, Copy, Lightbulb } from "lucide-react";
import type { DiffFile, Finding, ReviewNote } from "@/api/client";
import { PatchGlyph, patchTone } from "@/components/Current";
import { DispositionBadge, SeverityBadge } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/primitives";
import { getRemediationGuidance } from "@/lib/remediation";
import { cn } from "@/lib/utils";
import { isDecided, isSettled } from "@/lib/verdict";
import { TRIAGE, buildFixPrompt, type TriageDisposition } from "./model";

interface InlineFindingCardProps {
  file: DiffFile;
  finding: Finding;
  side: "old" | "new";
  readOnly: boolean;
  selected: boolean;
  expanded: boolean;
  copiedKey: string | null;
  onSelectFinding: (id: string) => void;
  onToggleFix: (findingId: string) => void;
  onCopySnippet: (key: string, text: string) => void;
  onQuickDisposition?: (findingId: string, disposition: TriageDisposition) => Promise<void>;
}

function supportPillLabel(support: NonNullable<Finding["support"]>): string {
  let label: string = support.status;
  if (support.status === "verified") {
    label =
      support.assessment === "likely_false_positive"
        ? "Likely false positive"
        : support.assessment === "needs_context"
          ? "Needs context"
          : support.assessment === "actionable"
            ? "Actionable"
            : "Verified";
  } else if (support.status === "abstained") {
    label = "Abstained";
  } else if (support.status === "skipped") {
    label = "Skipped";
  } else if (support.status === "unavailable") {
    label = "Unavailable";
  }
  const pct =
    support.confidence !== undefined && support.confidence > 0
      ? ` ${Math.round(support.confidence * 100)}%`
      : "";
  return `Support: ${label}${pct} (advisory)`;
}

function InlineFindingCard({
  file,
  finding: f,
  side,
  readOnly,
  selected,
  expanded,
  copiedKey,
  onSelectFinding,
  onToggleFix,
  onCopySnippet,
  onQuickDisposition,
}: InlineFindingCardProps): React.ReactElement {
  const isSelected = selected;
  const guidance = getRemediationGuidance(f);
  const fixOpen = expanded;
  const settled = isSettled(f);
  const ev = f.evidence[0];
  return (
    <article
      onClick={() => onSelectFinding(f.id)}
      data-testid={`inline-finding-${f.id}`}
      data-selected={isSelected ? "true" : undefined}
      className={cn(
        "relative w-full max-w-[640px] cursor-pointer break-words rounded-[10px] border bg-surface",
        isSelected
          ? "border-ink shadow-[0_0_0_1px_var(--ink)]"
          : isDecided(f)
            ? "border-line"
            : f.severity === "error"
            ? "border-danger-border"
            : f.severity === "warning"
              ? "border-amber-brand/70"
              : "border-line-strong",
      )}
    >
      {/* The stitch: ties the card to the line above it. */}
      <span
        className={cn("patch absolute -top-[7px] left-3", patchTone([f]))}
        aria-hidden="true"
      >
        <PatchGlyph />
      </span>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3.5 pt-3">
        <SeverityBadge severity={f.severity} />
        {!readOnly ? <DispositionBadge disposition={f.disposition} /> : null}
        {f.support ? (
          <span
            data-testid={`inline-finding-support-${f.id}`}
            className="rounded border border-line bg-surface-inset px-1.5 py-0.5 text-[10.5px] font-medium text-ink-muted"
          >
            {supportPillLabel(f.support)}
          </span>
        ) : null}
        <span className="ml-auto text-xs tabular-nums text-ink-subtle">
          {f.category}, {side} line {ev?.startLine}
          {ev && ev.endLine > ev.startLine ? ` to ${ev.endLine}` : ""}
        </span>
      </div>
      <p className={cn("px-3.5 pb-3 pt-1 text-sm leading-relaxed", settled ? "text-ink-subtle" : "text-ink")}>{f.message}</p>
      {guidance && fixOpen ? (
        <div
          className="mx-3.5 mb-3 flex flex-col gap-1.5 rounded-lg bg-surface-inset p-3"
          onClick={(e) => e.stopPropagation()}
          data-testid={`inline-fix-body-${f.id}`}
        >
          <span className="text-[13px] font-semibold text-ink">{guidance.title}</span>
          <p className="text-[13px] text-ink-muted">{guidance.summary}</p>
          <div className="relative rounded-md border border-line bg-code-bg p-2.5 pr-10">
            <pre className="m-0 overflow-x-auto font-mono text-xs leading-relaxed text-ink">{guidance.safeExample}</pre>
            <button
              type="button"
              aria-label="Copy example"
              onClick={() => onCopySnippet(`fix-${f.id}`, guidance.safeExample)}
              className="absolute right-1.5 top-1.5 cursor-pointer rounded-md p-1.5 text-ink-subtle hover:bg-surface-hover hover:text-ink"
            >
              {copiedKey === `fix-${f.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
            </button>
          </div>
          <p className="text-xs text-ink-subtle">A fixed pattern for this rule, not written for your code.</p>
        </div>
      ) : null}
      {(!readOnly && onQuickDisposition) || guidance ? (
        <div
          className="flex flex-wrap items-center gap-1.5 border-t border-line px-2.5 py-2"
          onClick={(e) => e.stopPropagation()}
        >
          {!readOnly && onQuickDisposition
            ? TRIAGE.map((t) => (
                <Button
                  key={t.value}
                  size="sm"
                  variant={f.disposition === t.value ? "default" : "outline"}
                  className="h-7 px-2.5 text-xs max-sm:flex-1 max-sm:text-[13px]"
                  aria-pressed={f.disposition === t.value}
                  data-testid={`inline-triage-${t.id}-${f.id}`}
                  onClick={() => void onQuickDisposition(f.id, t.value)}
                >
                  {t.label}
                </Button>
              ))
            : null}
          {guidance ? (
            <Button
              size="sm"
              variant="ghost"
              className="h-7 px-2.5 text-xs max-sm:w-full max-sm:text-[13px]"
              aria-expanded={fixOpen}
              data-testid={`inline-fix-toggle-${f.id}`}
              onClick={() => onToggleFix(f.id)}
            >
              <Lightbulb className="size-3.5" />
              {fixOpen ? "Hide how to fix" : "How to fix"}
            </Button>
          ) : null}
          <Button
            size="sm"
            variant="ghost"
            className="h-7 px-2.5 text-xs max-sm:w-full max-sm:text-[13px]"
            data-testid={`inline-copy-prompt-${f.id}`}
            onClick={() => onCopySnippet(`prompt-${f.id}`, buildFixPrompt(file, f))}
          >
            {copiedKey === `prompt-${f.id}` ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
            {copiedKey === `prompt-${f.id}` ? "Prompt copied" : "Copy fix prompt"}
          </Button>
        </div>
      ) : null}
    </article>
  );
}

interface InlineNoteCardProps {
  note: ReviewNote;
  readOnly: boolean;
  onToggleNoteResolved?: (noteId: string, resolved: boolean) => Promise<void>;
}

function InlineNoteCard({ note: n, readOnly, onToggleNoteResolved }: InlineNoteCardProps): React.ReactElement {
  return (
    <div
      data-testid={`inline-note-${n.id}`}
      className={cn("w-full max-w-[640px] rounded-[10px] border border-line-strong bg-surface px-3.5 py-3", n.resolved && "opacity-70")}
    >
      <div className="flex flex-wrap items-center gap-x-3 text-xs text-ink-subtle">
        <span className="text-[13px] font-semibold text-ink">{n.author}</span>
        {!n.verified ? <span className="text-[11px] text-ink-subtle">(unverified)</span> : null}
        <span>
          {n.resolved ? "Resolved note" : "Note"} on {n.side} line {n.startLine}
        </span>
        {!readOnly && onToggleNoteResolved ? (
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto h-7 px-2 text-xs"
            onClick={() => void onToggleNoteResolved(n.id, !n.resolved)}
          >
            {n.resolved ? "Reopen" : "Resolve"}
          </Button>
        ) : null}
      </div>
      <p className="whitespace-pre-wrap text-sm text-ink-muted">{n.body}</p>
    </div>
  );
}

export interface InlineAttachmentsProps {
  file: DiffFile;
  side: "old" | "new";
  lineNo: number;
  lineFindings: Finding[];
  lineNotes: ReviewNote[];
  isComposing: boolean;
  readOnly: boolean;
  selectedFindingId: string | null;
  onSelectFinding: (id: string) => void;
  expandedFixes: Set<string>;
  onToggleFix: (findingId: string) => void;
  copiedKey: string | null;
  onCopySnippet: (key: string, text: string) => void;
  onQuickDisposition?: (findingId: string, disposition: TriageDisposition) => Promise<void>;
  onToggleNoteResolved?: (noteId: string, resolved: boolean) => Promise<void>;
  noteBody: string;
  savingNote: boolean;
  onNoteBodyChange: (value: string) => void;
  onSubmitNote: (e: React.FormEvent) => void;
  onCancelCompose: () => void;
}

export function InlineAttachments({
  file,
  side,
  lineNo,
  lineFindings,
  lineNotes,
  isComposing,
  readOnly,
  selectedFindingId,
  onSelectFinding,
  expandedFixes,
  onToggleFix,
  copiedKey,
  onCopySnippet,
  onQuickDisposition,
  onToggleNoteResolved,
  noteBody,
  savingNote,
  onNoteBodyChange,
  onSubmitNote,
  onCancelCompose,
}: InlineAttachmentsProps): React.ReactElement | null {
  if (lineFindings.length === 0 && lineNotes.length === 0 && !isComposing) return null;

  return (
    <div className="flex w-full min-w-0 flex-col gap-2 whitespace-normal bg-code-bg py-2 pl-3 pr-3 font-sans sm:pl-[88px]">
      {lineFindings.map((f) => (
        <InlineFindingCard
          key={f.id}
          file={file}
          finding={f}
          side={side}
          readOnly={readOnly}
          selected={f.id === selectedFindingId}
          expanded={expandedFixes.has(f.id)}
          copiedKey={copiedKey}
          onSelectFinding={onSelectFinding}
          onToggleFix={onToggleFix}
          onCopySnippet={onCopySnippet}
          onQuickDisposition={onQuickDisposition}
        />
      ))}

      {lineNotes.map((n) => (
        <InlineNoteCard
          key={n.id}
          note={n}
          readOnly={readOnly}
          onToggleNoteResolved={onToggleNoteResolved}
        />
      ))}

      {isComposing ? (
        <form
          onSubmit={onSubmitNote}
          className="flex w-full max-w-[640px] flex-col gap-2 rounded-[10px] border border-line-strong bg-surface p-3"
        >
          <span className="text-[13px] font-semibold text-ink">
            Note on {side} line {lineNo}
          </span>
          <Textarea
            data-testid="note-body-input"
            value={noteBody}
            onChange={(e) => onNoteBodyChange(e.target.value)}
            placeholder="What should the author know about this line?"
            aria-label="Note"
            className="min-h-16 text-sm"
            autoFocus
          />
          <div className="flex items-center justify-end gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onCancelCompose}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              size="sm"
              data-testid="note-submit-btn"
              disabled={savingNote || !noteBody.trim()}
            >
              {savingNote ? "Saving" : "Save note"}
            </Button>
          </div>
        </form>
      ) : null}
    </div>
  );
}
