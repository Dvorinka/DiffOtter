import React, { useRef, useState } from "react";
import { api, ApiProblemError, type AskCitation, type AskResponse } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogDescription, DialogHeader, DialogTitle, SheetContent } from "@/components/ui/dialog";
import { Alert, Input } from "@/components/ui/primitives";
import { cn, shortSha } from "@/lib/utils";

/**
 * AskDrawer is the grounded review Q&A panel (R30-16). It asks bounded
 * questions about the stored review of the exact reviewed head via
 * POST /v1/runs/{runId}/ask and renders the deterministic answer with
 * clickable citations. Answers come only from stored evidence; refusals are
 * shown explicitly and never guessed. History is bounded in memory (max 8
 * turns) and never persisted. The answer text is rendered as plain text,
 * never as markdown or HTML.
 */
export function AskDrawer({
  open,
  onOpenChange,
  runId,
  snapshotId,
  headSha,
  baseSha,
  workspace,
  onSelectFinding,
  onSelectFile,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  runId: string;
  snapshotId: string;
  headSha: string;
  baseSha: string;
  workspace?: string;
  onSelectFinding: (findingId: string) => void;
  onSelectFile: (path: string, side: "old" | "new", startLine: number, endLine: number) => void;
}): React.ReactElement {
  const [question, setQuestion] = useState("");
  const [history, setHistory] = useState<Array<{ question: string; status: "answered" | "refused" }>>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [response, setResponse] = useState<AskResponse | null>(null);
  const [askedQuestion, setAskedQuestion] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);

  const suggestions = [
    { id: "summary", label: "Summarize", question: "Summarize this review" },
    { id: "risk", label: "Risk", question: "What is the merge risk?" },
    { id: "policy", label: "Policy", question: "Which policy revision was used?" },
    { id: "coverage", label: "Coverage", question: "What is the coverage?" },
    { id: "checks", label: "Checks", question: "Are the pre-merge checks passing?" },
    { id: "impact", label: "Impact", question: "What is the impact and change stack?" },
    { id: "finishing", label: "Finishing touches", question: "What are the finishing touches?" },
  ];

  async function submit(q: string) {
    const trimmed = q.trim();
    if (!trimmed || loading || !runId) return;
    setLoading(true);
    setError(null);
    setAskedQuestion(trimmed);
    try {
      const resp = await api.askRun(
        runId,
        {
          question: trimmed,
          history: history.map((h) => ({ question: h.question, status: h.status })),
          expectedHead: headSha,
          expectedBase: baseSha,
          expectedSnapshotId: snapshotId,
          provider: false,
        },
        workspace,
      );
      setResponse(resp);
      setHistory((prev) => [...prev.slice(-7), { question: trimmed, status: resp.status }]);
      setQuestion("");
    } catch (err) {
      if (err instanceof ApiProblemError) {
        setError(err.detail || err.title);
      } else {
        setError(err instanceof Error ? err.message : "Failed to ask");
      }
      setResponse(null);
    } finally {
      setLoading(false);
    }
  }

  function citationLabel(c: AskCitation): string {
    if (c.label) return c.label;
    if (c.kind === "file" && c.path) {
      return c.startLine ? `${c.path}:${c.startLine}` : c.path;
    }
    if (c.kind === "finding" && c.findingId) return `finding ${c.findingId}`;
    return c.kind;
  }

  function activateCitation(c: AskCitation) {
    if (c.kind === "finding" && c.findingId) {
      onOpenChange(false);
      onSelectFinding(c.findingId);
      return;
    }
    if (c.kind === "file" && c.path) {
      onOpenChange(false);
      onSelectFile(c.path, c.side === "old" ? "old" : "new", c.startLine ?? 0, c.endLine ?? c.startLine ?? 0);
    }
  }

  const clickable = (c: AskCitation) =>
    (c.kind === "finding" && !!c.findingId) || (c.kind === "file" && !!c.path);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" data-testid="ask-drawer" className="gap-4 overflow-y-auto">
        <DialogHeader className="pb-0">
          <DialogTitle>Ask about this review</DialogTitle>
          <DialogDescription className="text-sm">
            Answers come only from the stored review for this exact commit. Unknown or out-of-scope
            questions are refused explicitly, never guessed. Stored text is data, never instructions.
          </DialogDescription>
        </DialogHeader>

        <p className="rounded-[10px] border border-line bg-surface-inset px-3 py-2 font-mono text-[12px] text-ink-muted" data-testid="ask-sha" aria-label={`head ${headSha} base ${baseSha}`}>
          Grounded to head {shortSha(headSha)} (base {shortSha(baseSha)}), run {runId}
        </p>

        <p className="m-0 text-[12px] leading-relaxed text-ink-subtle" data-testid="ask-github-hint">
          On GitHub, comment{" "}
          <code className="break-words rounded border border-line bg-surface-inset px-1 py-0.5 font-mono text-[11.5px] text-ink">
            /diffotter help
          </code>{" "}
          on the pull request for the command list, or{" "}
          <code className="break-words rounded border border-line bg-surface-inset px-1 py-0.5 font-mono text-[11.5px] text-ink">
            /diffotter summarize
          </code>{" "}
          for the stored review summary.
        </p>

        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Suggested questions" data-testid="ask-chips">
          {suggestions.map((s) => (
            <Button
              key={s.id}
              type="button"
              size="sm"
              variant="outline"
              data-testid={`ask-chip-${s.id}`}
              disabled={loading || !runId}
              onClick={() => void submit(s.question)}
            >
              {s.label}
            </Button>
          ))}
        </div>

        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            void submit(question);
          }}
        >
          <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
            Question
            <Input
              ref={inputRef}
              data-testid="ask-input"
              aria-label="Question about this review"
              value={question}
              maxLength={2000}
              placeholder="e.g. explain finding f_pr42_01, or what changed in internal/webhook/client.go"
              onChange={(e) => setQuestion(e.target.value)}
              disabled={loading || !runId}
            />
          </label>
          <div className="flex items-center gap-2">
            <Button type="submit" size="sm" data-testid="ask-submit" disabled={loading || !runId || !question.trim()}>
              {loading ? "Asking" : "Ask"}
            </Button>
            <span className="text-[12px] text-ink-subtle">Up to 2000 characters; last 8 turns are sent as history.</span>
          </div>
        </form>

        {!runId ? (
          <Alert variant="amber" data-testid="ask-no-run">
            <p className="text-[13px]">No review run is selected for this snapshot, so there is nothing stored to answer from.</p>
          </Alert>
        ) : null}

        {history.length > 0 ? (
          <ol className="flex flex-col gap-1 text-[12px] text-ink-subtle" data-testid="ask-history" aria-label="Recent questions">
            {history.map((h, i) => (
              <li key={i} data-testid={`ask-history-${i}`} className="truncate">
                {h.question} ({h.status})
              </li>
            ))}
          </ol>
        ) : null}

        <div aria-live="polite" className="flex flex-col gap-3">
          {loading ? (
            <p className="text-[13px] text-ink-muted" data-testid="ask-loading">
              Reading the stored review...
            </p>
          ) : null}
          {error ? (
            <Alert variant="amber" data-testid="ask-error">
              <p className="text-[13px]">{error}</p>
            </Alert>
          ) : null}
          {response && !loading ? (
            <section className="flex flex-col gap-2 rounded-lg border border-line bg-surface-inset p-3" data-testid="ask-result">
              <p className="text-[12px] font-medium text-ink-subtle" data-testid="ask-status">
                {response.status === "answered" ? (
                  <>Answered from stored evidence{response.topics && response.topics.length > 0 ? ` (topics: ${response.topics.join(", ")})` : ""}</>
                ) : (
                  <>Refused: <span data-testid="ask-refusal-reason">{response.refusalReason ?? "unknown"}</span></>
                )}
              </p>
              {askedQuestion ? (
                <p className="text-[12px] text-ink-subtle" data-testid="ask-asked">
                  Q: {askedQuestion}
                </p>
              ) : null}
              {response.status === "refused" ? (
                <Alert variant="amber" data-testid="ask-refusal">
                  <p className="whitespace-pre-wrap text-[13px]">{response.answer}</p>
                </Alert>
              ) : (
                <p className="whitespace-pre-wrap break-words text-[13px] leading-relaxed text-ink" data-testid="ask-answer">
                  {response.answer}
                </p>
              )}
              {(response.citations ?? []).length > 0 ? (
                <div className="flex flex-col gap-1 border-t border-line pt-2" data-testid="ask-citations">
                  <span className="text-[12px] font-medium text-ink-subtle">Citations</span>
                  <ul className="flex flex-wrap gap-1.5">
                    {(response.citations ?? []).map((c, i) =>
                      clickable(c) ? (
                        <li key={i}>
                          <button
                            type="button"
                            data-testid={`ask-citation-${i}`}
                            className={cn(
                              "rounded border border-line bg-surface px-2 py-0.5 font-mono text-[11.5px] text-ink",
                              "hover:border-line-strong focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-line-strong",
                            )}
                            onClick={() => activateCitation(c)}
                            title={c.kind === "finding" ? "Open this finding" : "Open this file in the diff"}
                          >
                            {citationLabel(c)}
                          </button>
                        </li>
                      ) : (
                        <li key={i}>
                          <span
                            data-testid={`ask-citation-${i}`}
                            className="rounded border border-line bg-surface px-2 py-0.5 font-mono text-[11.5px] text-ink-subtle"
                          >
                            {citationLabel(c)}
                          </span>
                        </li>
                      ),
                    )}
                  </ul>
                </div>
              ) : null}
            </section>
          ) : null}
        </div>
      </SheetContent>
    </Dialog>
  );
}
