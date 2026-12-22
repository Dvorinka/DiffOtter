import React, { useEffect, useState } from "react";
import { Check, Copy, RefreshCw } from "lucide-react";
import { api, type WorkspaceDigest } from "@/api/client";
import { Bars, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Skeleton } from "@/components/ui/primitives";
import { plural } from "@/lib/verdict";

const VERDICTS: Record<string, { name: string; fill: string }> = {
  clean: { name: "Clean", fill: "var(--ok)" },
  needs_attention: { name: "Needs attention", fill: "var(--amber-brand)" },
  unknown: { name: "No verdict", fill: "var(--seg-done)" },
};

interface DigestPageProps {
  workspace: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  onOpenInbox: () => void;
}

export function DigestPage({ workspace, onNotify, onOpenInbox }: DigestPageProps): React.ReactElement {
  const [digest, setDigest] = useState<WorkspaceDigest | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  async function load() {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getWorkspaceDigest(workspace);
      setDigest(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load workspace digest");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspace]);

  async function copyMarkdown() {
    if (!digest) return;
    try {
      await navigator.clipboard.writeText(digest.markdownSummary);
      setCopied(true);
      onNotify("Report copied", "ok");
      setTimeout(() => setCopied(false), 1500);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  function downloadJSON() {
    if (!digest) return;
    const blob = new Blob([JSON.stringify(digest, null, 2)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `diffotter-digest-${digest.workspace}.json`;
    a.click();
    URL.revokeObjectURL(url);
    onNotify("Digest downloaded", "ok");
  }

  if (loading) {
    return (
      <div className="flex flex-col gap-6" data-testid="digest-loading" aria-label="Loading digest">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
        <Skeleton className="h-52 w-full rounded-[14px]" />
      </div>
    );
  }

  if (error || !digest) {
    return (
      <Alert variant="danger">
        <p className="font-semibold">The digest did not load</p>
        <p className="text-[13px] text-ink-muted">{error}</p>
        <div className="pt-2">
          <Button size="sm" variant="outline" onClick={() => void load()}>
            Try again
          </Button>
        </div>
      </Alert>
    );
  }

  const outcomes = [
    { name: "Open", count: digest.openFindings, fill: "var(--amber-brand)", hint: "still need a decision" },
    { name: "Accepted", count: digest.acceptedFindings, fill: "var(--ink)", hint: "confirmed as real" },
    { name: "Resolved", count: digest.resolvedFindings, fill: "var(--ok)", hint: "fixed" },
    { name: "Dismissed", count: digest.dismissedFindings, fill: "var(--line-strong)", hint: "not worth acting on" },
  ];
  const decided = digest.acceptedFindings + digest.resolvedFindings + digest.dismissedFindings;
  const rate = typeof digest.acceptanceRate === "number" && decided > 0 ? Math.round(digest.acceptanceRate * 100) : null;

  return (
    <div className="flex flex-col gap-6" data-testid="digest-page">
      <PageHead
        title="Digest"
        actions={
          <>
            <Button variant="outline" onClick={() => void load()}>
              <RefreshCw className="size-3.5" />
              Refresh
            </Button>
            <Button variant="outline" onClick={downloadJSON} data-testid="digest-download-json">
              Download JSON
            </Button>
          </>
        }
      >
        {plural(digest.totalRuns, "run")} over {plural(digest.totalSnapshots, "snapshot")} in{" "}
        {plural(digest.totalRepositories, "repository", "repositories")}, workspace {digest.workspace}.
      </PageHead>

      <section className="panel grid gap-x-10 gap-y-6 p-5 sm:p-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <div className="flex flex-col justify-center gap-1.5">
          <p className="text-[clamp(1.375rem,2.2vw,1.75rem)] font-semibold leading-[1.2] tracking-[-0.02em] text-ink">
            {rate === null ? (
              <span data-testid="precision-ring-value">No findings decided yet</span>
            ) : (
              <>
                <span data-testid="precision-ring-value">{rate}%</span> of decided findings were worth raising
              </>
            )}
          </p>
          <p className="max-w-[52ch] text-sm text-ink-muted">
            {rate === null
              ? "Accept, dismiss or resolve a finding and this starts to mean something."
              : `Accepted or resolved, out of ${decided} decided. ${decided < 20 ? "Too few to lean on yet." : ""}`}
          </p>
          {digest.openFindings > 0 ? (
            <Button className="mt-2 self-start" onClick={onOpenInbox} data-testid="digest-open-inbox">
              Open the inbox
            </Button>
          ) : null}
        </div>

        <div className="flex flex-col gap-3">
          <h2 className="text-sm font-semibold text-ink">What happened to {plural(digest.totalFindings, "finding")}</h2>
          <div className="flex h-7 gap-[3px]" aria-hidden="true">
            {digest.totalFindings === 0 ? (
              <span className="hatched flex-1 rounded-[5px]" />
            ) : (
              outcomes
                .filter((o) => o.count > 0)
                .map((o) => (
                  <span key={o.name} className="rounded-[5px]" style={{ flex: `${o.count} 1 0`, background: o.fill }} />
                ))
            )}
          </div>
          <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-[13px] sm:grid-cols-4">
            {outcomes.map((o) => (
              <div key={o.name}>
                <dt className="flex items-center gap-1.5 text-ink-muted">
                  <span className="size-2.5 rounded-[3px]" style={{ background: o.fill }} aria-hidden="true" />
                  {o.name}
                </dt>
                <dd>
                  <span className="text-lg font-semibold tabular-nums text-ink">{o.count}</span>
                  <span className="block text-xs text-ink-subtle">{o.hint}</span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </section>

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel">
          <PanelHead title="How runs ended" hint="A run without a verdict never counts as clean." />
          <div className="p-4">
            <Bars
              rows={digest.verdictBreakdown.map((v) => ({
                name: VERDICTS[v.name]?.name ?? v.name,
                count: v.count,
                fill: VERDICTS[v.name]?.fill,
              }))}
            />
          </div>
        </section>
        <section className="panel">
          <PanelHead
            title="What comes up most"
            hint={`${digest.suppressedFindings} more hidden by policy. ${plural(digest.learnedRulesApproved, "learned rule")} in force, ${digest.learnedRulesProposed} waiting for approval.`}
          />
          <div className="p-4">
            {digest.topCategories.length === 0 ? (
              <p className="py-6 text-center text-sm text-ink-muted">No findings recorded.</p>
            ) : (
              <Bars mono rows={digest.topCategories.map((c) => ({ name: c.name, count: c.count }))} />
            )}
          </div>
        </section>
      </div>

      <section className="panel overflow-hidden">
        <PanelHead title="Report to share" hint="Markdown, ready for a pull request or a team update.">
          <Button size="sm" onClick={() => void copyMarkdown()} data-testid="digest-copy-md">
            {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
            {copied ? "Copied" : "Copy report"}
          </Button>
        </PanelHead>
        <pre className="m-0 whitespace-pre-wrap break-words p-4 font-mono text-[12.5px] leading-relaxed text-ink-muted">
          {digest.markdownSummary}
        </pre>
      </section>
    </div>
  );
}
