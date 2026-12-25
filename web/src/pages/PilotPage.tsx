import React, { useEffect, useState } from "react";
import { Check, ChevronDown, Copy } from "lucide-react";
import { api, type PilotCompareReport } from "@/api/client";
import { Bars, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Textarea } from "@/components/ui/primitives";
import { asSentence, cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";

interface PilotPageProps {
  demo: boolean;
  onJumpToState: (target:
    | { kind: "snapshot"; repo: string; snapshotId: string }
    | { kind: "empty" }
    | { kind: "denied" }) => void;
}

const STATE_MATRIX = [
  { label: "Needs attention", desc: "Findings on exact lines, one hidden by policy.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr42_head" } },
  { label: "Clean", desc: "A complete capture with nothing found.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr43_clean" } },
  { label: "Still running", desc: "Queued, waiting for the patch.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr44_pending" } },
  { label: "Partial capture", desc: "The patch was too large. It can never pass.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr45_incomplete" } },
  { label: "Failed", desc: "The provider timed out and says so.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr46_failed" } },
  { label: "Canceled", desc: "The installation was suspended mid-run.", target: { kind: "snapshot" as const, repo: "acme/legacy-billing", snapshotId: "snap_pr47_canceled" } },
  { label: "Replaced", desc: "An older commit with a way to the latest.", target: { kind: "snapshot" as const, repo: "octo/payments-api", snapshotId: "snap_pr42_prev" } },
  { label: "Empty inbox", desc: "A repository with no snapshots yet.", target: { kind: "empty" as const } },
  { label: "No access", desc: "A repository this workspace may not read.", target: { kind: "denied" as const } },
];

const DEMO_DIFFOTTER_LEDGER = [
  JSON.stringify({
    schemaVersion: 1, kind: "pilot-ledger-row", caseId: "pr-42-tls", engine: "diffotter", buildSha: "local-dev", manifestDigest: "sha256:demo",
    case: { repo: "octo/payments-api", mode: "base", base: "b111", head: "h222", patchDigest: "sha256:p1", expectedFindings: 2 },
    engineInput: { scope: "offline", permissions: "none" },
    result: { state: "completed", verdict: "needs_attention", coverageFilesSeen: 3, coverageFilesAnalyzed: 3, suppressed: 1, evidenceRefs: [] },
    ops: { status: "pass", startedAt: "", finishedAt: "", durationMs: 14, attempts: 1, replayCommand: "" },
    cost: { execMs: 14, basis: "deterministic-local", costKnown: false, unknownReason: "local run" },
    decision: {
      matched: 2,
      matchedFindings: [
        { severity: "warning", category: "security", path: "internal/webhook/client.go", side: "new", startLine: 23, endLine: 23, message: "TLS verification disabled." },
        { severity: "error", category: "secret", path: "internal/webhook/client.go", side: "new", startLine: 29, endLine: 29, message: "Hardcoded token literal." },
      ],
      missed: [],
      unexpected: [],
    },
  }),
  JSON.stringify({
    schemaVersion: 1, kind: "pilot-ledger-row", caseId: "pr-43-sql", engine: "diffotter", buildSha: "local-dev", manifestDigest: "sha256:demo",
    case: { repo: "octo/payments-api", mode: "base", base: "b333", head: "h444", patchDigest: "sha256:p2", expectedFindings: 1 },
    engineInput: { scope: "offline", permissions: "none" },
    result: { state: "completed", verdict: "needs_attention", coverageFilesSeen: 1, coverageFilesAnalyzed: 1, suppressed: 0, evidenceRefs: [] },
    ops: { status: "pass", startedAt: "", finishedAt: "", durationMs: 9, attempts: 1, replayCommand: "" },
    cost: { execMs: 9, basis: "deterministic-local", costKnown: false, unknownReason: "local run" },
    decision: {
      matched: 1,
      matchedFindings: [
        { severity: "error", category: "security", path: "internal/db/query.go", side: "new", startLine: 18, endLine: 18, message: "SQL concatenation risk." },
      ],
      missed: [],
      unexpected: [],
    },
  }),
].join("\n");

const DEMO_BASELINE_LEDGER = [
  JSON.stringify({
    schemaVersion: 1, kind: "pilot-ledger-row", caseId: "pr-42-tls", engine: "baseline", buildSha: "baseline-shadow", manifestDigest: "sha256:demo",
    case: { repo: "octo/payments-api", mode: "base", base: "b111", head: "h222", patchDigest: "sha256:p1", expectedFindings: 2 },
    engineInput: { scope: "offline", permissions: "none" },
    result: { state: "completed", verdict: "needs_attention", coverageFilesSeen: 3, coverageFilesAnalyzed: 3, suppressed: 0, evidenceRefs: [] },
    ops: { status: "pass", startedAt: "", finishedAt: "", durationMs: 420, attempts: 1, replayCommand: "" },
    cost: { execMs: 420, basis: "provider", costKnown: false, unknownReason: "demo fixture" },
    decision: {
      matched: 2,
      matchedFindings: [
        { severity: "warning", category: "security", path: "internal/webhook/client.go", side: "new", startLine: 23, endLine: 23, message: "InsecureSkipVerify enabled." },
        { severity: "error", category: "secret", path: "internal/webhook/client.go", side: "new", startLine: 29, endLine: 29, message: "Hardcoded token literal." },
      ],
      missed: [],
      unexpected: [],
    },
  }),
  JSON.stringify({
    schemaVersion: 1, kind: "pilot-ledger-row", caseId: "pr-43-sql", engine: "baseline", buildSha: "baseline-shadow", manifestDigest: "sha256:demo",
    case: { repo: "octo/payments-api", mode: "base", base: "b333", head: "h444", patchDigest: "sha256:p2", expectedFindings: 1 },
    engineInput: { scope: "offline", permissions: "none" },
    result: { state: "completed", verdict: "clean", coverageFilesSeen: 1, coverageFilesAnalyzed: 1, suppressed: 0, evidenceRefs: [] },
    ops: { status: "pass", startedAt: "", finishedAt: "", durationMs: 390, attempts: 1, replayCommand: "" },
    cost: { execMs: 390, basis: "provider", costKnown: false, unknownReason: "demo fixture" },
    decision: {
      matched: 0,
      matchedFindings: [],
      missed: [{ severity: "error", category: "security", path: "internal/db/query.go", side: "new", startLine: 18, endLine: 18, message: "SQL concatenation risk." }],
      unexpected: [],
    },
  }),
].join("\n");

const CLI_RECIPES = [
  {
    title: "Run the evaluation cases and write a ledger",
    cmd: "diffotter eval --manifest eval/cases.json --ledger .cache/ledger.jsonl --export .cache/export.json --format json",
  },
  {
    title: "Compare two ledgers",
    cmd: "diffotter pilot compare --format text .cache/diffotter.jsonl .cache/baseline.jsonl",
  },
  {
    title: "Record why two inputs differ",
    cmd: 'diffotter pilot annotate --ledger .cache/baseline.jsonl --case pr-42 --engine baseline --input-difference "different patch truncation"',
  },
];

export function PilotPage({ demo, onJumpToState }: PilotPageProps): React.ReactElement {
  const [copiedIdx, setCopiedIdx] = useState<number | null>(null);
  const [ledgerA, setLedgerA] = useState(DEMO_DIFFOTTER_LEDGER);
  const [ledgerB, setLedgerB] = useState(DEMO_BASELINE_LEDGER);
  const [report, setReport] = useState<PilotCompareReport | null>(null);
  const [compareErr, setCompareErr] = useState<string | null>(null);
  const [comparing, setComparing] = useState(false);
  const [editing, setEditing] = useState(false);

  async function runCompare() {
    setComparing(true);
    setCompareErr(null);
    try {
      const res = await api.comparePilotLedgers([
        { name: "diffotter.jsonl", content: ledgerA },
        { name: "baseline.jsonl", content: ledgerB },
      ]);
      setReport(res);
    } catch (err) {
      setCompareErr(err instanceof Error ? err.message : "Failed to compare ledgers");
      setReport(null);
    } finally {
      setComparing(false);
    }
  }

  useEffect(() => {
    void runCompare();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const usingExample = ledgerA === DEMO_DIFFOTTER_LEDGER && ledgerB === DEMO_BASELINE_LEDGER;
  const agreement = report
    ? [
        { name: "Same finding, same words", count: report.summary.matchedAllExact, fill: "var(--ok)" },
        { name: "Same lines, different words", count: report.summary.matchedAllAnchorVariant, fill: "var(--seg-done)" },
        { name: "Found by some, not all", count: report.summary.matchedSome, fill: "var(--amber-brand)" },
        { name: "Expected, all missed it", count: report.summary.missedAll, fill: "var(--danger)" },
        { name: "Not expected, all raised it", count: report.summary.unexpectedAll, fill: "var(--line-strong)" },
        { name: "Mixed", count: report.summary.mixed, fill: "var(--line-strong)" },
      ]
    : [];

  async function copy(idx: number, cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedIdx(idx);
      setTimeout(() => setCopiedIdx((p) => (p === idx ? null : p)), 1500);
    } catch {
      // Clipboard may be restricted.
    }
  }

  return (
    <div className="flex flex-col gap-6" data-testid="pilot-page">
      <PageHead title="Pilot lab">
        Put two review engines side by side on the same patches and see where they agree.
      </PageHead>

      <section className="panel overflow-hidden">
        <PanelHead
          title="DiffOtter and Baseline"
          hint={usingExample ? "Showing a made-up example. Paste your own ledgers to compare real runs." : "Comparing the ledgers you pasted."}
        >
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" aria-expanded={editing} onClick={() => setEditing((e) => !e)}>
              <ChevronDown className={cn("size-4 transition-transform duration-150", !editing && "-rotate-90")} />
              Ledgers
            </Button>
            <Button size="sm" onClick={() => void runCompare()} disabled={comparing} data-testid="pilot-compare-btn">
              {comparing ? "Comparing" : "Compare"}
            </Button>
          </div>
        </PanelHead>

        {editing ? (
          <div className="grid gap-4 border-b border-line p-4 lg:grid-cols-2">
            {(
              [
                ["DiffOtter ledger, JSONL", ledgerA, setLedgerA],
                ["Baseline ledger, JSONL", ledgerB, setLedgerB],
              ] as const
            ).map(([label, value, set]) => (
              <label key={label} className="flex min-w-0 flex-col gap-1.5 text-[13px] font-medium text-ink">
                {label}
                <Textarea
                  value={value}
                  onChange={(e) => set(e.target.value)}
                  className="min-h-40 overflow-x-auto whitespace-pre font-mono text-xs font-normal leading-relaxed"
                  spellCheck={false}
                />
              </label>
            ))}
          </div>
        ) : null}

        {compareErr ? (
          <div className="p-4">
            <Alert variant="danger">
              <p className="font-semibold">The ledgers could not be compared</p>
              <p className="break-words text-[13px] text-ink-muted">{compareErr}</p>
            </Alert>
          </div>
        ) : null}

        {report ? (
          <div className="grid gap-x-10 gap-y-6 p-4 sm:p-5 lg:grid-cols-2" data-testid="pilot-compare-report">
            <div className="flex flex-col gap-4">
              <p className="text-[15px] text-ink-muted">
                <strong className="font-semibold text-ink">
                  {report.summary.comparableCases} of {plural(report.summary.cases, "case")} can be compared.
                </strong>{" "}
                {report.summary.evidenceLossIssues === 0
                  ? "No evidence was lost."
                  : `${plural(report.summary.evidenceLossIssues, "piece")} of evidence lost.`}
              </p>
              <Bars rows={agreement} />
              {report.cost.comparable ? null : (
                <p className="text-[13px] text-ink-subtle">
                  Cost cannot be compared. {asSentence(report.cost.reason)}
                </p>
              )}
            </div>
            <ul className="divide-y divide-line self-start">
              {report.cases.map((c) => (
                <li key={c.caseId} className="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-0.5 py-2.5 text-[13px] first:pt-0">
                  <span className="font-mono text-[12.5px] text-ink">{c.caseId}</span>
                  <span className="text-ink-muted">
                    {c.comparable
                      ? `${c.findings.matchedAllExact + c.findings.matchedAllAnchorVariant} agreed, ${c.findings.matchedSome} found by some`
                      : `Not comparable, input ${c.input.status}`}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </section>

      <section className="panel overflow-hidden">
        <PanelHead title="From the command line" hint="The same comparison, repeatable in a script." />
        <ul className="divide-y divide-line">
          {CLI_RECIPES.map((recipe, i) => (
            <li key={recipe.title} className="flex items-center justify-between gap-4 px-4 py-3">
              <div className="min-w-0">
                <p className="text-sm font-medium text-ink">{recipe.title}</p>
                <code className="block break-words font-mono text-xs leading-relaxed text-ink-muted">{recipe.cmd}</code>
              </div>
              <Button
                variant="ghost"
                size="icon"
                className="size-8"
                aria-label={`Copy command: ${recipe.title}`}
                onClick={() => void copy(i, recipe.cmd)}
              >
                {copiedIdx === i ? <Check className="size-4 text-ok" /> : <Copy className="size-4" />}
              </Button>
            </li>
          ))}
        </ul>
      </section>

      {demo ? (
        <section className="flex flex-col gap-2">
          <div className="px-1">
            <h2 className="text-[15px] font-semibold text-ink">Every state, on sample data</h2>
            <p className="text-[13px] text-ink-subtle">Open one to see how DiffOtter says it.</p>
          </div>
          <div className="panel grid overflow-hidden sm:grid-cols-2 lg:grid-cols-3">
            {STATE_MATRIX.map((item) => (
              <button
                key={item.label}
                type="button"
                onClick={() => onJumpToState(item.target)}
                className="-mb-px -mr-px flex cursor-pointer flex-col gap-0.5 border-b border-r border-line px-4 py-3 text-left hover:bg-surface-hover"
              >
                <span className="text-sm font-semibold text-ink">{item.label}</span>
                <span className="text-[13px] text-ink-muted">{item.desc}</span>
              </button>
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
}
