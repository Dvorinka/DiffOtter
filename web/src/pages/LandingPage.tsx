import React, { useId, useState } from "react";
import {
  ArrowRight,
  Check,
  CircleDot,
  Code2,
  Eye,
  EyeOff,
  FileCode2,
  GitPullRequest,
  Inbox,
  LockKeyhole,
  Moon,
  ShieldCheck,
  Sun,
  Terminal,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/primitives";
import { MiniCurrent } from "@/components/Current";
import { BrandLogo } from "@/components/StatusBadges";
import { cn } from "@/lib/utils";
import type { DiffFile, Finding } from "@/api/client";

export interface LandingPageProps {
  dark: boolean;
  onToggleTheme: () => void;
  tokenInput: string;
  onTokenChange: (value: string) => void;
  authError: string;
  busy: boolean;
  onSubmit: (event: React.FormEvent<HTMLFormElement>) => void;
  oidcLoginUrl?: string;
}

type PreviewStep = "inbox" | "desk" | "proof";

const PREVIEW_STEPS: Array<{ key: PreviewStep; label: string; icon: React.ComponentType<{ className?: string }> }> = [
  { key: "inbox", label: "Inbox", icon: Inbox },
  { key: "desk", label: "Review Desk", icon: FileCode2 },
  { key: "proof", label: "Proof", icon: ShieldCheck },
];

const FEATURES = [
  {
    icon: GitPullRequest,
    title: "Anchored to the diff",
    body: "Line-by-line findings tied to a visible old or new line in the exact base and head pair.",
  },
  {
    icon: FileCode2,
    title: "Walkthrough and summary",
    body: "A change flow map, per-file risk, coverage and a concise PR summary humans can skim.",
  },
  {
    icon: ShieldCheck,
    title: "Policy and learnings",
    body: "Strict v1 policy, reviewer dispositions, notes, audit history and opt-in learned rules.",
  },
  {
    icon: Terminal,
    title: "Commands in PR threads",
    body: "Authorized @diffotter commands run a fresh review, summarize the stored review, explain findings and show help from a PR comment.",
  },
  {
    icon: LockKeyhole,
    title: "Shadow by default",
    body: "Read-only access until you opt in. Publishing stays gated per repository.",
  },
  {
    icon: Code2,
    title: "Open source, local-first",
    body: "One Apache-2.0 binary, offline deterministic checks, local models and self-hosted Postgres.",
  },
];

const PREVIEW_ROWS: Array<{
  title: string;
  meta: string;
  state: string;
  tone: "amber" | "ok" | "muted";
  files: DiffFile[];
  findings: Finding[];
  reviewed: Set<string>;
}> = [
  {
    title: "Tighten retry backoff on stalled deliveries",
    meta: "PR #42, octo/payments-api",
    state: "Needs you",
    tone: "amber",
    files: [
      { path: "a.go", status: "modified", binary: false, added: 18, deleted: 6, hunks: [] },
      { path: "b.go", status: "modified", binary: false, added: 24, deleted: 9, hunks: [] },
      { path: "c.go", status: "modified", binary: false, added: 10, deleted: 2, hunks: [] },
    ],
    findings: [
      {
        id: "p1",
        runId: "r",
        severity: "warning",
        category: "reliability",
        message: "",
        evidence: [{ path: "b.go", side: "new", startLine: 1, endLine: 1 }],
        suppressed: false,
        disposition: "open",
        createdAt: "",
      },
    ],
    reviewed: new Set(["a.go"]),
  },
  {
    title: "Move receipt checksum to the parser boundary",
    meta: "PR #41, octo/payments-api",
    state: "Clean",
    tone: "ok",
    files: [
      { path: "d.go", status: "modified", binary: false, added: 14, deleted: 12, hunks: [] },
      { path: "e.go", status: "modified", binary: false, added: 8, deleted: 4, hunks: [] },
    ],
    findings: [],
    reviewed: new Set(["d.go", "e.go"]),
  },
  {
    title: "Refresh generated transport fixtures",
    meta: "PR #40, octo/legacy-billing",
    state: "Pending",
    tone: "muted",
    files: [
      { path: "f.json", status: "modified", binary: false, added: 30, deleted: 22, hunks: [] },
      { path: "g.bin", status: "modified", binary: true, added: 0, deleted: 0, hunks: [] },
    ],
    findings: [],
    reviewed: new Set(),
  },
];

function InboxPreview(): React.ReactElement {
  return (
    <div className="flex flex-col gap-2">
      {PREVIEW_ROWS.map((row) => (
        <div
          key={row.title}
          className="flex flex-col gap-2 rounded-[10px] border border-line bg-surface px-3 py-2.5"
        >
          <div className="flex items-center gap-3">
            <span
              className={cn(
                "flex size-7 shrink-0 items-center justify-center rounded-lg border",
                row.tone === "amber"
                  ? "border-amber-border bg-amber-soft text-amber-ink"
                  : row.tone === "ok"
                    ? "border-ok-border bg-ok-soft text-ok"
                    : "border-line bg-surface-inset text-ink-subtle",
              )}
              aria-hidden="true"
            >
              {row.tone === "amber" ? (
                <CircleDot className="size-3.5" />
              ) : row.tone === "ok" ? (
                <Check className="size-3.5" />
              ) : (
                <Code2 className="size-3.5" />
              )}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[13px] font-medium text-ink">{row.title}</span>
              <span className="block truncate text-[11.5px] text-ink-subtle">{row.meta}</span>
            </span>
            <span
              className={cn(
                "shrink-0 rounded-md border px-2 py-0.5 text-[11px] font-medium",
                row.tone === "amber"
                  ? "border-amber-border bg-amber-soft text-amber-ink"
                  : row.tone === "ok"
                    ? "border-ok-border bg-ok-soft text-ok"
                    : "border-line bg-surface-inset text-ink-subtle",
              )}
            >
              {row.state}
            </span>
          </div>
          <MiniCurrent files={row.files} findings={row.findings} reviewed={row.reviewed} className="ml-10" />
        </div>
      ))}
    </div>
  );
}

function DeskPreview(): React.ReactElement {
  return (
    <div className="overflow-hidden rounded-[10px] border border-line bg-code-bg">
      <div className="flex items-center justify-between border-b border-line bg-surface px-3 py-2 text-[11px] text-ink-subtle">
        <span className="font-mono">internal/webhook/client.go</span>
        <span className="rounded border border-line bg-surface-inset px-1.5 py-0.5 text-[10px] font-medium">
          1 warning
        </span>
      </div>
      <div className="overflow-x-auto p-2 font-mono text-[11px] leading-[20px]">
        <div className="flex min-w-max gap-3 rounded px-1 text-ink-subtle">
          <span className="w-6 shrink-0 text-right">14</span>
          <span>resp, err := client.Do(req)</span>
        </div>
        <div className="flex min-w-max gap-3 rounded bg-del-bg px-1 text-del-ink">
          <span className="w-6 shrink-0 text-right">15</span>
          <span>- return resp, nil</span>
        </div>
        <div className="flex min-w-max gap-3 rounded border-l-2 border-amber-brand bg-amber-soft px-1 text-ink">
          <span className="w-6 shrink-0 text-right">16</span>
          <span>+ return resp, err</span>
        </div>
        <div className="mt-2 flex min-w-0 items-start gap-2 rounded-lg border border-amber-border bg-surface p-2.5 font-sans text-[11.5px] leading-snug text-ink">
          <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-amber-ink" aria-hidden="true" />
          <span>
            <span className="font-semibold text-amber-ink">Warning</span>{" "}
            <span className="text-ink-muted">returns nil error after a failed request; evidence is anchored to line 16.</span>
          </span>
        </div>
      </div>
    </div>
  );
}

function ProofPreview(): React.ReactElement {
  const rows = [
    ["Base commit", "111111111111...1111"],
    ["Head commit", "222222222222...2222"],
    ["Snapshot digest", "sha256:8f31c4...b02e"],
    ["Outbound egress", "0 calls (air-gap verified)"],
    ["Offline analyzers", "44 native checks"],
    ["Coverage", "5 of 5 files analyzed, 0 skipped"],
  ];
  return (
    <div className="flex flex-col gap-2">
      {rows.map(([label, value]) => (
        <div
          key={label}
          className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface px-3 py-2 text-[11.5px]"
        >
          <span className="text-ink-muted">{label}</span>
          <span className="truncate font-mono text-[11px] font-medium text-ink">{value}</span>
        </div>
      ))}
    </div>
  );
}

export function LandingPage({
  dark,
  onToggleTheme,
  tokenInput,
  onTokenChange,
  authError,
  busy,
  onSubmit,
  oidcLoginUrl,
}: LandingPageProps): React.ReactElement {
  const [step, setStep] = useState<PreviewStep>("inbox");
  const [showToken, setShowToken] = useState(false);
  const tokenId = useId();
  const errorId = useId();

  return (
    <div className="landing-grid flex min-h-dvh flex-col bg-canvas text-ink" data-testid="signin-screen">
      <header className="mx-auto flex w-full max-w-6xl items-center justify-between gap-3 px-4 py-4 sm:px-6">
        <div className="flex min-w-0 items-center gap-2.5">
          <BrandLogo dark={dark} />
          <span className="hidden text-[12px] font-medium text-ink-subtle sm:inline">
            Open-source CodeRabbit alternative
          </span>
        </div>
        <button
          type="button"
          onClick={onToggleTheme}
          data-testid="landing-theme-toggle"
          aria-label={dark ? "Switch to light theme" : "Switch to dark theme"}
          className="inline-flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-line-strong bg-surface text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink"
        >
          {dark ? <Sun className="size-4" aria-hidden="true" /> : <Moon className="size-4" aria-hidden="true" />}
        </button>
      </header>

      <main className="mx-auto grid w-full max-w-6xl flex-1 items-center gap-8 px-4 pb-10 pt-2 sm:px-6 lg:grid-cols-[minmax(0,1.1fr)_minmax(21rem,0.9fr)] lg:gap-x-12 lg:gap-y-6 lg:pb-14">
        <section className="flex min-w-0 flex-col gap-6 lg:col-start-1 lg:row-start-1" aria-labelledby="landing-headline">
          <div className="flex flex-col gap-3">
            <span className="inline-flex w-fit items-center gap-2 rounded-full border border-amber-border bg-amber-soft px-2.5 py-1 text-[11px] font-semibold text-amber-ink">
              <span className="size-1.5 rounded-full bg-amber-brand" aria-hidden="true" />
              Open-source CodeRabbit alternative
            </span>
            <h1
              id="landing-headline"
              className="max-w-[18ch] text-[clamp(2.1rem,5vw,3.9rem)] font-semibold leading-[1.02] tracking-[-0.045em] text-ink"
            >
              Every finding points at a line. Every verdict shows its proof.
            </h1>
            <p className="max-w-xl text-[14px] leading-relaxed text-ink-muted sm:text-[15px]">
              DiffOtter brings a CodeRabbit-class review loop to your own infrastructure: line-anchored findings, PR
              walkthroughs, learned rules, PR commands and multi-forge shadow reviews. Apache-2.0, self-hosted and local-first,
              with deterministic offline checks and no paid model required.
            </p>
            <div className="flex flex-wrap gap-1.5 text-[11px] font-medium text-ink-muted">
              {["GitHub", "GitLab", "Forgejo", "Bitbucket", "Azure DevOps"].map((forgeName) => (
                <span key={forgeName} className="rounded-md border border-line bg-surface px-2 py-0.5">
                  {forgeName}
                </span>
              ))}
              <span className="rounded-md border border-line-strong bg-surface-inset px-2 py-0.5 text-ink">No per-seat SaaS</span>
            </div>
          </div>

          <div className="panel flex min-w-0 flex-col overflow-hidden" data-testid="landing-preview">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-surface-inset/60 px-3 py-2.5">
              <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Product preview">
                {PREVIEW_STEPS.map((item) => {
                  const Icon = item.icon;
                  const active = step === item.key;
                  return (
                    <button
                      key={item.key}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setStep(item.key)}
                      data-testid={`landing-step-${item.key}`}
                      className={cn(
                        "inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-[11.5px] font-medium transition-colors",
                        active
                          ? "border-ink bg-ink text-surface"
                          : "border-transparent text-ink-muted hover:border-line-strong hover:bg-surface hover:text-ink",
                      )}
                    >
                      <Icon className="size-3.5 shrink-0" aria-hidden="true" />
                      {item.label}
                    </button>
                  );
                })}
              </div>
              <span className="hidden items-center gap-1.5 text-[10.5px] font-medium text-ink-subtle sm:inline-flex">
                <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                Interactive preview
              </span>
            </div>
            <div className="min-h-[232px] p-3.5">
              {step === "inbox" ? <InboxPreview /> : step === "desk" ? <DeskPreview /> : <ProofPreview />}
            </div>
          </div>

        </section>

        <section
          className="panel flex min-w-0 flex-col gap-5 border-line-strong p-5 sm:p-6 lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:self-center"
          aria-labelledby="signin-title"
        >
          <div className="flex flex-col gap-2">
            <span className="inline-flex w-fit items-center gap-1.5 rounded-md border border-line bg-surface-inset px-2 py-1 text-[11.5px] font-medium text-ink-subtle">
              <LockKeyhole className="size-3" aria-hidden="true" />
              Protected workspace
            </span>
            <h2 id="signin-title" className="text-[22px] font-semibold tracking-[-0.025em] text-ink">
              Sign in to DiffOtter
            </h2>
            <p className="text-[13px] leading-relaxed text-ink-muted">
              This server requires an API bearer token. Paste an operator or principal token to open the review desk.
            </p>
          </div>

          <form onSubmit={onSubmit} className="flex flex-col gap-4" aria-busy={busy}>
            <div className="flex flex-col gap-1.5">
              <label htmlFor={tokenId} className="text-[13px] font-medium text-ink">
                Bearer token
              </label>
              <div className="relative">
                <Input
                  id={tokenId}
                  type={showToken ? "text" : "password"}
                  data-testid="signin-token-input"
                  value={tokenInput}
                  onChange={(e) => onTokenChange(e.target.value)}
                  placeholder="Paste API token"
                  autoComplete="off"
                  autoFocus
                  aria-invalid={Boolean(authError)}
                  aria-describedby={authError ? errorId : undefined}
                  className="pr-11 font-mono text-[13px]"
                />
                <button
                  type="button"
                  onClick={() => setShowToken((visible) => !visible)}
                  aria-label={showToken ? "Hide bearer token" : "Show bearer token"}
                  aria-pressed={showToken}
                  data-testid="signin-token-visibility"
                  className="absolute right-1 top-1/2 inline-flex size-8 -translate-y-1/2 cursor-pointer items-center justify-center rounded-md text-ink-subtle transition-colors hover:bg-surface-hover hover:text-ink"
                >
                  {showToken ? <EyeOff className="size-4" aria-hidden="true" /> : <Eye className="size-4" aria-hidden="true" />}
                </button>
              </div>
            </div>

            {authError ? (
              <p
                id={errorId}
                className="rounded-lg border border-danger-border bg-danger-soft px-3 py-2 text-[12.5px] font-medium text-danger"
                role="alert"
                data-testid="signin-error"
              >
                {authError}
              </p>
            ) : null}

            <Button type="submit" data-testid="signin-submit-btn" disabled={busy} className="w-full">
              {busy ? "Connecting..." : "Open the review desk"}
              {busy ? null : <ArrowRight className="size-4" aria-hidden="true" />}
            </Button>
          </form>

          {oidcLoginUrl ? (
            <div className="flex flex-col gap-2">
              <div className="flex items-center gap-2 text-[11.5px] font-medium text-ink-subtle">
                <span className="h-px flex-1 bg-line" aria-hidden="true" />
                or
                <span className="h-px flex-1 bg-line" aria-hidden="true" />
              </div>
              <a
                href={oidcLoginUrl}
                data-testid="signin-sso-link"
                className="inline-flex h-10 w-full cursor-pointer items-center justify-center gap-2 rounded-[10px] border border-line-strong bg-surface px-4 text-sm font-semibold text-ink transition-colors hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--amber-brand)]"
              >
                <ShieldCheck className="size-4 text-ok" aria-hidden="true" />
                Sign in with single sign-on
              </a>
              <p className="text-[11.5px] leading-relaxed text-ink-subtle">
                Uses your organization&apos;s configured OpenID Connect identity provider.
              </p>
            </div>
          ) : null}

          <div className="flex items-start gap-2 rounded-lg border border-line bg-surface-inset/60 px-3 py-2.5 text-[11.5px] leading-relaxed text-ink-muted">
            <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-ok" aria-hidden="true" />
            <span>
              The token stays in this tab&apos;s session storage and is sent only to this server. Closing the tab drops it.
            </span>
          </div>
        </section>
        <section className="lg:col-start-1 lg:row-start-2" aria-label="CodeRabbit-class product principles">
          <div className="grid gap-3 sm:grid-cols-3">
            {FEATURES.map((feature) => {
              const Icon = feature.icon;
              return (
                <div key={feature.title} className="flex min-w-0 flex-col gap-1.5 rounded-xl border border-line bg-surface/70 p-3.5">
                  <Icon className="size-4 text-amber-ink" aria-hidden="true" />
                  <h2 className="text-[13px] font-semibold text-ink">{feature.title}</h2>
                  <p className="text-[12px] leading-relaxed text-ink-muted">{feature.body}</p>
                </div>
              );
            })}
          </div>
        </section>
      </main>

      <footer className="mx-auto flex w-full max-w-6xl flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-4 text-[11px] text-ink-subtle sm:px-6">
        <span>Apache-2.0, self-hosted, local-first</span>
        <span className="font-mono">diffotter review</span>
      </footer>
    </div>
  );
}
