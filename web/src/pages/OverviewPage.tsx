import React, { Suspense, lazy, useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  BarChart3,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  CircleDashed,
  Copy,
  FolderGit2,
  GitPullRequest,
  Layers,
  Loader2,
  Minus,
  Palette,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  Terminal,
  UserRound,
  Wallet,
  X,
} from "lucide-react";
import {
  api,
  type Installation,
  type OverviewPayload,
  type OverviewPRRow,
  type ProjectLane,
  type Repository,
  type ServerMeta,
  type UsageSummary,
} from "@/api/client";
import { ModelIcon } from "@/components/ModelIcon";
import { ProviderLogo } from "@/components/ProviderLogo";
import { EmptyState, PageHead, UnderlineTabs } from "@/components/Page";
import {
  formatProviderPercent,
  formatProviderTokens,
  formatProviderUsd,
  modelVendor,
} from "@/lib/providerDisplay";
import { Button } from "@/components/ui/button";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { Tooltip } from "@/components/ui/tooltip";
import { cn, formatRelativeTime } from "@/lib/utils";

const QueuePage = lazy(() => import("@/pages/QueuePage").then((m) => ({ default: m.QueuePage })));
const WorkbenchPage = lazy(() => import("@/pages/WorkbenchPage").then((m) => ({ default: m.WorkbenchPage })));

interface OverviewPageProps {
  workMode: "overview" | "triage";
  actTab: "queue" | "patch";
  onActTabChange: (tab: "queue" | "patch") => void;
  workspace: string;
  canReview: boolean;
  overview: OverviewPayload | null;
  repositories: Repository[];
  projectFilter: string;
  onProjectFilterChange: (fullName: string) => void;
  loading: boolean;
  error: string;
  onRefresh: () => void;
  onOpenSnapshot: (snapshotId: string, repoFullName: string) => void;
  onOpenStats: (
    tab?: "summary" | "delivered" | "productivity" | "hotspots" | "debt" | "spend" | "security",
  ) => void;
  onOpenSettings: (
    section?: string,
    opts?: {
      providersSubTab?: "providers" | "routing" | "budget";
      integrationsTab?: "issues" | "mcp";
    },
  ) => void;
  onDismissNotice: (owner: string, repo: string) => Promise<void>;
  onPrefetchDesk?: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  localMode?: boolean;
  meta?: ServerMeta | null;
  installations?: Installation[];
  onOpenWorktrees?: () => void;
  localCaptureControls?: React.ReactNode;
}

type SearchScope = "title" | "number" | "author";
type StatusFilter = "all" | "attention" | "clean" | "incomplete" | "failed";
type SuggestionFilter = "all" | "has_open" | "fixed" | "clean";
type SourceTab = "prs" | "cli";

const CLI_SNIPPETS = [
  {
    id: "staged",
    label: "Review staged changes",
    cmd: "diffotter review --staged --compact",
  },
  {
    id: "branch",
    label: "Compare current branch to main",
    cmd: "diffotter review --base main",
  },
  {
    id: "local-ui",
    label: "Open local Review Desk in browser",
    cmd: "diffotter ui --local",
  },
];

function fmtUSD(v: number): string {
  if (v === 0) return "$0.00";
  if (v < 0.01) return `$${v.toFixed(4)}`;
  return `$${v.toFixed(2)}`;
}

function isSameDay(iso: string): boolean {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return false;
  const now = new Date();
  return (
    d.getUTCFullYear() === now.getUTCFullYear() &&
    d.getUTCMonth() === now.getUTCMonth() &&
    d.getUTCDate() === now.getUTCDate()
  );
}

function verdictMeta(row: OverviewPRRow): {
  label: string;
  stamp: string;
  glyph: string;
  iconClass: string;
  spine: string;
  Icon: React.ComponentType<{ className?: string }>;
} {
  if (row.skipped) {
    return {
      label: "Skipped",
      stamp: "stamp-muted",
      glyph: "border-dashed border-line-strong bg-surface-inset text-ink-subtle",
      iconClass: "size-4",
      spine: "bg-line-strong",
      Icon: Minus,
    };
  }
  if (row.state === "failed") {
    return {
      label: "Failed",
      stamp: "stamp-danger",
      glyph: "border-danger-border bg-danger-soft text-danger",
      iconClass: "size-4",
      spine: "bg-danger",
      Icon: X,
    };
  }
  if (row.state === "incomplete") {
    return {
      label: "Incomplete",
      stamp: "stamp-muted",
      glyph: "border-line bg-surface-inset text-ink-muted",
      iconClass: "size-4",
      spine: "bg-ink-subtle",
      Icon: CircleDashed,
    };
  }
  if (row.state === "pending" || row.state === "running") {
    return {
      label: "Running",
      stamp: "stamp-attn",
      glyph: "border-amber-border bg-amber-soft text-amber-ink",
      iconClass: "size-4 animate-spin",
      spine: "bg-amber-brand",
      Icon: Loader2,
    };
  }
  if (row.verdict === "needs_attention") {
    return {
      label: "Needs attention",
      stamp: "stamp-attn",
      glyph: "border-amber-border bg-amber-soft text-amber-ink",
      iconClass: "size-4",
      spine: "bg-amber-brand",
      Icon: AlertTriangle,
    };
  }
  if (row.verdict === "clean") {
    return {
      label: "Clean",
      stamp: "stamp-ok",
      glyph: "border-ok-border bg-ok-soft text-ok",
      iconClass: "size-4",
      spine: "bg-ok",
      Icon: Check,
    };
  }
  return {
    label: row.state || "Reviewed",
    stamp: "stamp-neutral",
    glyph: "border-line-strong bg-surface-inset text-ink-muted",
    iconClass: "size-4",
    spine: "bg-line-strong",
    Icon: CircleDashed,
  };
}

const AUTHOR_TINTS = ["#ffb24e", "#74cf9b", "#ff8ca1", "#c3c6b7"];

function AuthorMark({ name }: { name: string }): React.ReactElement {
  const initials = name
    .split(/[\s._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]?.toUpperCase() ?? "")
    .join("") || name.slice(0, 2).toUpperCase();
  let hash = 0;
  for (let i = 0; i < name.length; i++) hash = (hash * 31 + name.charCodeAt(i)) >>> 0;
  const tint = AUTHOR_TINTS[hash % AUTHOR_TINTS.length];
  return (
    <span
      aria-hidden="true"
      className="grid size-[22px] shrink-0 place-items-center rounded-full border font-mono text-[9px] font-semibold uppercase tracking-[-0.02em] text-ink-muted"
      style={{
        background: `color-mix(in srgb, ${tint} 17%, var(--surface-inset))`,
        borderColor: `color-mix(in srgb, ${tint} 46%, var(--line))`,
      }}
    >
      {initials}
    </span>
  );
}

function PulseTicks({ tone = "neutral" }: { tone?: "neutral" | "attn" | "ok" }): React.ReactElement {
  const bars = [9, 16, 11, 22, 14, 26, 18];
  const fill = tone === "attn" ? "bg-amber-brand" : tone === "ok" ? "bg-ok" : "bg-ink-muted";
  return (
    <span className="flex h-7 items-end gap-[3px]" aria-hidden="true">
      {bars.map((h, i) => (
        <span
          key={i}
          className={cn("w-[3px] rounded-full", i === bars.length - 1 ? fill : "bg-line-strong")}
          style={{ height: h }}
        />
      ))}
    </span>
  );
}

function PatchTile(): React.ReactElement {
  return (
    <span
      aria-hidden="true"
      className="grid size-7 place-items-center rounded-[8px] border border-amber-border bg-amber-soft"
    >
      <svg width="11" height="11" viewBox="0 0 10 10" className="shrink-0">
        <rect width="10" height="10" rx="2.5" fill="var(--amber-brand)" />
        <path d="M2.2 5h2.1M5.7 5h2.1M6.75 3.95v2.1" stroke="#171914" strokeWidth="1.05" strokeLinecap="round" />
      </svg>
    </span>
  );
}

function HatchTile(): React.ReactElement {
  return (
    <span
      aria-hidden="true"
      className="hatched grid size-7 place-items-center rounded-[8px] border border-line-strong bg-surface-inset"
    />
  );
}

function StatPlate({
  label,
  value,
  hint,
  tone = "neutral",
  visual,
  onClick,
  active,
  testId,
}: {
  label: string;
  value: number | string;
  hint: string;
  tone?: "neutral" | "attn" | "ok";
  visual: React.ReactNode;
  onClick?: () => void;
  active?: boolean;
  testId?: string;
}): React.ReactElement {
  const body = (
    <>
      <div className="flex items-start justify-between gap-2">
        <span className="eyebrow">{label}</span>
        <span className="shrink-0">{visual}</span>
      </div>
      <div className="flex min-w-0 flex-col gap-1">
        <span
          className={cn(
            "text-[30px] font-semibold leading-none tracking-[-0.02em] tabular-nums sm:text-[32px]",
            tone === "attn" ? "text-amber-ink" : tone === "ok" ? "text-ok" : "text-ink",
          )}
        >
          {value}
        </span>
        <span className="text-[12px] leading-snug text-ink-subtle">{hint}</span>
      </div>
    </>
  );
  const plateClass = cn(
    "plate flex min-w-0 flex-col justify-between gap-3 p-3.5 text-left sm:p-4",
    tone === "attn" && "plate-attn",
    tone === "ok" && "plate-ok",
    onClick && "plate-interactive",
    active && "ring-1 ring-ink",
  );
  if (onClick) {
    return (
      <button type="button" onClick={onClick} aria-pressed={Boolean(active)} data-testid={testId} className={plateClass}>
        {body}
      </button>
    );
  }
  return (
    <div data-testid={testId} className={plateClass}>
      {body}
    </div>
  );
}

function SourceMark({ row }: { row: OverviewPRRow }): React.ReactElement {
  const isCli = row.source === "cli" || row.pullNumber === 0;
  return isCli ? (
    <span className="inline-flex items-center gap-1 font-mono text-[10.5px] text-ink-subtle">
      <Terminal className="size-3" aria-hidden="true" /> CLI
    </span>
  ) : (
    <span className="font-mono text-[11px] tabular-nums text-ink-subtle">#{row.pullNumber}</span>
  );
}

function ReviewRow({
  row,
  index,
  onOpen,
  onPrefetchDesk,
}: {
  row: OverviewPRRow;
  index: number;
  onOpen: () => void;
  onPrefetchDesk?: () => void;
}): React.ReactElement {
  const meta = verdictMeta(row);
  const StatusIcon = meta.Icon;
  const totalFindings = row.openFindings + row.fixedFindings;
  const fixedRatio = totalFindings > 0 ? Math.round((row.fixedFindings / totalFindings) * 100) : 0;
  return (
    <li className="ledger-row" style={{ "--row-i": index } as React.CSSProperties}>
      <button
        type="button"
        onClick={onOpen}
        onMouseEnter={onPrefetchDesk}
        onFocus={onPrefetchDesk}
        className="group relative grid w-full cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-start gap-x-3.5 gap-y-3 px-3 py-4 text-left transition-colors duration-200 hover:bg-surface-hover sm:grid-cols-[auto_minmax(0,1fr)_auto] sm:gap-x-4 sm:px-5"
      >
        <span
          aria-hidden="true"
          className={cn(
            "absolute inset-y-3 left-0 w-[3px] rounded-r-full opacity-0 transition-opacity duration-200 group-hover:opacity-100",
            meta.spine,
          )}
        />
        <span
          aria-hidden="true"
          className={cn(
            "mt-0.5 grid size-9 shrink-0 place-items-center rounded-[10px] border transition-transform duration-200 group-hover:scale-[1.04]",
            meta.glyph,
          )}
        >
          <StatusIcon className={meta.iconClass} />
        </span>

        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-mono text-[11.5px] font-medium text-ink-muted">{row.fullName}</span>
            <span className="text-line-strong" aria-hidden="true">
              /
            </span>
            <SourceMark row={row} />
            {row.stack ? (
              <span className="inline-flex items-center gap-1 rounded-[4px] border border-line bg-surface-inset/80 px-1.5 py-0.5 font-mono text-[10px] text-ink-subtle">
                <Layers className="size-2.5" aria-hidden="true" /> {row.stack.index}/{row.stack.total}
              </span>
            ) : null}
            {row.riskLevel ? (
              <span className="rounded-[4px] border border-line bg-surface-inset/80 px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-subtle">
                Risk L{row.riskLevel}
              </span>
            ) : null}
            {typeof row.linesChanged === "number" && row.linesChanged > 0 ? (
              <span className="font-mono text-[10px] tabular-nums text-ink-subtle">{row.linesChanged} lines</span>
            ) : null}
          </div>
          <p className="mt-1.5 text-[14px] font-semibold leading-snug tracking-[-0.01em] text-ink underline-offset-4 group-hover:underline">
            {row.title}
          </p>
          {row.author ? (
            <div className="mt-2 flex items-center gap-2 text-[12px] text-ink-subtle">
              <AuthorMark name={row.author} />
              <span>@{row.author}</span>
            </div>
          ) : null}
        </div>

        <div className="col-span-2 flex flex-row flex-wrap items-center justify-between gap-x-3 gap-y-2 pl-[50px] sm:col-span-1 sm:flex-col sm:items-end sm:justify-center sm:gap-2 sm:pl-2">
          <div className="flex items-center gap-1.5">
            {row.openFindings > 0 ? (
              <span className="stamp stamp-attn">
                <span className="size-1.5 rounded-[1px] bg-amber-brand" aria-hidden="true" />
                {row.openFindings} open
              </span>
            ) : null}
            {row.fixedFindings > 0 ? (
              <span className="stamp stamp-ok">
                <Check className="size-2.5" aria-hidden="true" />
                {row.fixedFindings} fixed
              </span>
            ) : null}
            {totalFindings > 0 ? (
              <span
                className="hidden h-1.5 w-12 overflow-hidden rounded-full bg-surface-inset sm:block"
                aria-hidden="true"
              >
                <span className="block h-full rounded-full bg-ok" style={{ width: `${fixedRatio}%` }} />
              </span>
            ) : null}
          </div>
          <div className="flex items-center gap-2">
            <span className={cn("stamp", meta.stamp)}>{meta.label}</span>
            <span className="font-mono text-[10.5px] tabular-nums text-ink-subtle">
              {formatRelativeTime(row.updatedAt)}
            </span>
            <ChevronRight
              aria-hidden="true"
              className="hidden size-3.5 text-ink-subtle opacity-0 transition-all duration-200 group-hover:translate-x-0.5 group-hover:opacity-100 sm:block"
            />
          </div>
        </div>
      </button>
    </li>
  );
}

function ProjectLanesRail({
  lanes,
  quietLanes,
  projectFilter,
  onPickProject,
  openFindings,
  fixedFindings,
  completionRate,
  monthSpendUsd,
  monthBudgetUsd,
  onOpenStats,
}: {
  lanes: ProjectLane[];
  quietLanes: number;
  projectFilter: string;
  onPickProject: (fullName: string) => void;
  openFindings: number;
  fixedFindings: number;
  completionRate?: number;
  monthSpendUsd: number;
  monthBudgetUsd?: number;
  onOpenStats: (tab?: "summary" | "spend") => void;
}): React.ReactElement {
  const activeLanes = useMemo(
    () => lanes.filter((l) => l.openPrs > 0 || l.attentionPrs > 0 || l.failedPrs > 0),
    [lanes],
  );
  const [expanded, setExpanded] = useState(true);
  const [showQuiet, setShowQuiet] = useState(false);

  const visible = useMemo(() => {
    const base = showQuiet ? lanes : activeLanes;
    return base.slice(0, 60);
  }, [activeLanes, lanes, showQuiet]);

  if (lanes.length === 0) {
    return (
      <section className="panel px-4 py-3 text-[12.5px] text-ink-subtle" aria-label="Project lanes" data-testid="overview-river">
        No active repositories connected yet. Connect a forge under Settings -&gt; Repositories or run CLI reviews locally.
      </section>
    );
  }

  const spendPct =
    monthBudgetUsd && monthBudgetUsd > 0 ? Math.min(100, Math.max(0, (monthSpendUsd / monthBudgetUsd) * 100)) : 0;
  const donePct =
    typeof completionRate === "number" ? Math.min(100, Math.max(0, completionRate)) : null;

  return (
    <section className="panel overflow-hidden" aria-label="Project lanes" data-testid="overview-river">
      <div className="flex items-start justify-between gap-2 px-4 pb-3 pt-4">
        <div>
          <h2 className="text-[14px] font-semibold leading-none text-ink">Project lanes</h2>
          <p className="mt-1 text-[11.5px] text-ink-subtle">
            {activeLanes.length} active, {quietLanes} quiet
          </p>
        </div>
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
          aria-label={expanded ? "Collapse project lanes" : "Expand project lanes"}
          className="grid size-7 shrink-0 cursor-pointer place-items-center rounded-lg border border-line text-ink-subtle transition-colors hover:border-line-strong hover:text-ink"
        >
          <ChevronDown className={cn("size-3.5 transition-transform duration-200", !expanded && "-rotate-90")} />
        </button>
      </div>

      <div className="grid grid-cols-3 divide-x divide-line border-y border-line bg-surface-inset/35">
        <div className="min-w-0 px-3 py-2.5">
          <div className="eyebrow">Open</div>
          <div className="mt-1 text-[18px] font-semibold leading-none tracking-[-0.01em] tabular-nums text-ink">{openFindings}</div>
        </div>
        <div className="min-w-0 px-3 py-2.5">
          <div className="eyebrow">Fixed</div>
          <div className="mt-1 text-[18px] font-semibold leading-none tracking-[-0.01em] tabular-nums text-ok">{fixedFindings}</div>
        </div>
        <div className="min-w-0 px-3 py-2.5">
          <div className="eyebrow">Done</div>
          <div className="mt-1 text-[18px] font-semibold leading-none tracking-[-0.01em] tabular-nums text-ink">
            {typeof completionRate === "number" ? `${Math.round(completionRate)}%` : "-"}
          </div>
        </div>
      </div>
      {donePct !== null ? (
        <div className="tick-track h-1.5 w-full bg-surface-inset" aria-hidden="true">
          <div
            className={cn("h-full transition-[width] duration-500", donePct >= 95 ? "bg-ok" : "bg-amber-brand")}
            style={{ width: `${Math.max(donePct, 2)}%` }}
          />
        </div>
      ) : null}

      <div className="sr-only">
        <table>
          <caption>Active project review lanes</caption>
          <thead>
            <tr>
              <th>Project</th>
              <th>Open PRs</th>
              <th>Needs attention</th>
              <th>Clean</th>
              <th>Incomplete or failed</th>
              <th>Open findings</th>
              <th>Fixed findings</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((lane) => (
              <tr key={lane.repositoryId}>
                <td>{lane.fullName}</td>
                <td>{lane.openPrs}</td>
                <td>{lane.attentionPrs}</td>
                <td>{lane.cleanPrs}</td>
                <td>{lane.incompletePrs + lane.failedPrs}</td>
                <td>{lane.openFindings}</td>
                <td>{lane.fixedFindings}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {expanded ? (
        <div className="flex flex-col gap-1 p-2">
          {visible.length === 0 ? (
            <p className="px-2 py-3 text-[12px] text-ink-subtle">No active pull requests across connected projects right now.</p>
          ) : (
            visible.map((lane) => {
              const total = Math.max(1, lane.openPrs);
              const attW = (lane.attentionPrs / total) * 100;
              const failW = ((lane.failedPrs + lane.incompletePrs) / total) * 100;
              const cleanW = (lane.cleanPrs / total) * 100;
              const selected = projectFilter === lane.fullName;
              return (
                <button
                  key={lane.repositoryId}
                  type="button"
                  data-testid={`lane-${lane.fullName}`}
                  onClick={() => onPickProject(selected ? "" : lane.fullName)}
                  aria-pressed={selected}
                  className={cn(
                    "group/lane flex w-full cursor-pointer flex-col gap-1.5 rounded-[10px] border px-2.5 py-2 text-left transition-colors duration-150",
                    selected
                      ? "border-ink bg-surface-inset"
                      : "border-transparent hover:border-line hover:bg-surface-hover",
                  )}
                >
                  <span className="flex items-center justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-1.5">
                      {selected ? (
                        <span className="size-1.5 shrink-0 rounded-[1px] bg-amber-brand" aria-hidden="true" />
                      ) : null}
                      <span className="truncate font-mono text-[11.5px] font-medium text-ink">{lane.fullName}</span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1.5 font-mono text-[10px] tabular-nums text-ink-subtle">
                      {lane.attentionPrs > 0 ? (
                        <span className="inline-flex items-center gap-1 font-medium text-amber-ink">
                          <span className="size-1.5 rounded-[1px] bg-amber-brand" aria-hidden="true" />
                          {lane.attentionPrs}
                        </span>
                      ) : null}
                      <span>{lane.openPrs} PR</span>
                    </span>
                  </span>
                  <span className="flex h-[7px] w-full overflow-hidden rounded-[3px] bg-surface-inset" aria-hidden="true">
                    {attW > 0 ? <span className="h-full bg-amber-brand" style={{ width: `${attW}%` }} /> : null}
                    {failW > 0 ? (
                      <span className="h-full bg-danger" style={{ width: `${Math.max(failW, 4)}%` }} />
                    ) : null}
                    {cleanW > 0 ? (
                      <span className="h-full bg-[var(--seg-done)]" style={{ width: `${Math.max(cleanW, 4)}%` }} />
                    ) : null}
                  </span>
                  <span className="flex items-center justify-between font-mono text-[10px] tabular-nums text-ink-subtle">
                    <span>
                      {lane.openFindings} open / {lane.fixedFindings} fixed
                    </span>
                    {selected ? <span className="text-ink">filtering</span> : null}
                  </span>
                </button>
              );
            })
          )}
        </div>
      ) : null}

      <div className="border-t border-line px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <span className="eyebrow">Spend this month</span>
          <span className="font-mono text-[11px] tabular-nums text-ink">
            {fmtUSD(monthSpendUsd)}
            {monthBudgetUsd && monthBudgetUsd > 0 ? (
              <span className="text-ink-subtle"> / {fmtUSD(monthBudgetUsd)}</span>
            ) : (
              <span className="text-ink-subtle"> total</span>
            )}
          </span>
        </div>
        {monthBudgetUsd && monthBudgetUsd > 0 ? (
          <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-surface-inset" aria-hidden="true">
            <div
              className={cn("h-full rounded-full", spendPct > 85 ? "bg-danger" : "bg-amber-brand")}
              style={{ width: `${Math.max(spendPct, 2)}%` }}
            />
          </div>
        ) : null}
      </div>

      <div className="flex items-center justify-between gap-2 border-t border-line px-3 py-2">
        {quietLanes > 0 ? (
          <button
            type="button"
            onClick={() => setShowQuiet((v) => !v)}
            className="cursor-pointer px-1 text-[11.5px] text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
          >
            {showQuiet ? "Hide quiet" : `Show ${quietLanes} quiet`}
          </button>
        ) : (
          <span />
        )}
        <button
          type="button"
          onClick={() => onOpenStats("summary")}
          className="ml-auto inline-flex cursor-pointer items-center gap-1 px-1 text-[12px] font-medium text-ink underline-offset-2 hover:underline"
        >
          Dashboard <ChevronRight className="size-3.5" aria-hidden="true" />
        </button>
      </div>
    </section>
  );
}

function ConnectionsStatsRail({
  meta,
  installations,
  activeRepoCount,
  usage,
  onOpenSettings,
  onOpenStats,
  onOpenWorktrees,
  localMode = false,
}: {
  meta?: ServerMeta | null;
  installations: Installation[];
  activeRepoCount: number;
  usage: UsageSummary | null;
  onOpenSettings: (section?: string, opts?: { providersSubTab?: "providers" | "routing" | "budget" }) => void;
  onOpenStats: (tab?: "summary" | "spend") => void;
  onOpenWorktrees?: () => void;
  localMode?: boolean;
}): React.ReactElement {
  const source = meta?.providerSource ?? "none";
  const fallbackModels = meta?.fallbackModels ?? [];
  const activeInstallations = installations.filter((inst) => inst.accessState === "active");
  const providerName =
    meta?.providerName || (source === "registry" ? "Managed providers" : source === "none" ? "No AI provider configured" : "Operator provider");
  const calls = usage?.totalCalls ?? 0;
  const tokens = usage?.totalTokens ?? 0;
  const cost = usage?.totalCostUsd ?? 0;
  const success = calls > 0 ? usage?.successRate ?? 0 : null;

  return (
    <section className="panel overflow-hidden" aria-label="Connections and provider stats" data-testid="overview-connections">
      <div className="flex items-start justify-between gap-2 border-b border-line px-4 py-3">
        <div className="min-w-0">
          <h2 className="text-[14px] font-semibold leading-none text-ink">Connections &amp; provider</h2>
          <p className="mt-1 text-[11.5px] text-ink-subtle">Active review models and where pull requests come from.</p>
        </div>
        <span className={cn("stamp shrink-0", source === "none" ? "stamp-muted" : "stamp-ok")}>
          {source === "environment" ? "Operator ENV" : source === "registry" ? "Managed" : "Not set"}
        </span>
      </div>

      <div className="flex flex-col gap-3 p-3.5">
        <div className="flex items-start gap-2.5">
          <ProviderLogo provider={{ name: meta?.providerName ?? "", protocol: "" }} size="md" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <p className="truncate text-[13px] font-semibold text-ink">{providerName}</p>
              {meta?.providerFreeOnly ? <span className="stamp stamp-muted">Zero-price</span> : null}
              {meta?.modelCount ? <span className="stamp stamp-neutral">{meta.modelCount} models</span> : null}
            </div>
            {meta?.primaryModel ? (
              <div className="mt-1.5 flex items-center gap-2">
                <ModelIcon model={meta.primaryModel} size="xs" />
                <Tooltip content={meta.primaryModel} portal className="min-w-0 flex-1">
                  <span className="block truncate font-mono text-[11.5px] text-ink-muted">{meta.primaryModel}</span>
                </Tooltip>
                {modelVendor(meta.primaryModel) ? (
                  <span className="shrink-0 text-[10px] text-ink-subtle">{modelVendor(meta.primaryModel)}</span>
                ) : null}
                <span className="stamp stamp-ok shrink-0">Primary</span>
              </div>
            ) : (
              <p className="mt-1 text-[12px] text-ink-muted">
                {source === "none"
                  ? "Deterministic checks always work offline. Connect a provider to add AI review."
                  : "Managed provider chain is active."}
              </p>
            )}
          </div>
        </div>

        {fallbackModels.length > 0 ? (
          <div className="overflow-hidden rounded-lg border border-line bg-surface-inset/35">
            <div className="flex items-center justify-between gap-2 border-b border-line px-2.5 py-1.5">
              <span className="eyebrow">Fallback models</span>
              <span className="font-mono text-[10.5px] text-ink-subtle">{fallbackModels.length} configured</span>
            </div>
            <ol className="max-h-56 divide-y divide-line overflow-y-auto" data-testid="overview-fallback-chain">
              {fallbackModels.map((model, i) => (
                <li key={`${model}-${i}`} className="flex items-center gap-2 px-2.5 py-1.5">
                  <span className="w-4 shrink-0 text-right font-mono text-[10px] tabular-nums text-ink-subtle">{i + 2}</span>
                  <ModelIcon model={model} size="xs" />
                  <Tooltip content={model} portal className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-[11px] text-ink">{model}</span>
                  </Tooltip>
                  <span className="shrink-0 text-[10px] text-ink-subtle">{modelVendor(model)}</span>
                </li>
              ))}
            </ol>
          </div>
        ) : null}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <button
            type="button"
            onClick={() => onOpenSettings("providers", { providersSubTab: "routing" })}
            className="inline-flex cursor-pointer items-center gap-1 text-[12px] font-medium text-ink underline-offset-2 hover:underline"
          >
            Fallback chain <ChevronRight className="size-3.5" aria-hidden="true" />
          </button>
          <button
            type="button"
            onClick={() => onOpenSettings("providers")}
            className="inline-flex cursor-pointer items-center gap-1 text-[12px] font-medium text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
          >
            Provider settings <ChevronRight className="size-3.5" aria-hidden="true" />
          </button>
        </div>

        {!localMode ? (
          <div className="border-t border-line pt-3">
            <div className="mb-2 flex items-center justify-between gap-2">
              <span className="eyebrow">Forge connections</span>
              <button
                type="button"
                onClick={() => (onOpenWorktrees ? onOpenWorktrees() : onOpenSettings("repositories"))}
                className="inline-flex cursor-pointer items-center gap-0.5 text-[11.5px] font-medium text-ink underline-offset-2 hover:underline"
              >
                Connections <ChevronRight className="size-3.5" aria-hidden="true" />
              </button>
            </div>
            <p className="text-[12px] leading-relaxed text-ink-muted">
              <strong className="font-semibold text-ink">{activeRepoCount}</strong> active repositories
              {activeInstallations.length > 0
                ? ` via ${activeInstallations.map((inst) => inst.accountLogin).join(", ")}`
                : ". Connect a forge to review pull requests automatically."}
            </p>
            {activeInstallations.length > 0 ? (
              <div className="mt-1.5 flex flex-wrap gap-1.5">
                {activeInstallations.slice(0, 3).map((inst) => (
                  <span key={inst.id} className="stamp stamp-ok">
                    {inst.accountLogin}
                  </span>
                ))}
              </div>
            ) : null}
          </div>
        ) : null}

        <div className="border-t border-line pt-3">
          <div className="mb-2 flex items-center justify-between gap-2">
            <span className="eyebrow">Provider usage</span>
            <button
              type="button"
              onClick={() => onOpenStats("spend")}
              className="inline-flex cursor-pointer items-center gap-0.5 text-[11.5px] font-medium text-ink underline-offset-2 hover:underline"
            >
              Spend &amp; usage <ChevronRight className="size-3.5" aria-hidden="true" />
            </button>
          </div>
          <div className="grid grid-cols-2 gap-2" data-testid="overview-usage-stats">
            <div className="rounded-lg border border-line bg-surface-inset/45 px-2.5 py-2">
              <p className="eyebrow">Calls</p>
              <p className="mt-1 font-mono text-[14px] font-semibold tabular-nums text-ink" data-testid="overview-usage-calls">
                {calls}
              </p>
            </div>
            <div className="rounded-lg border border-line bg-surface-inset/45 px-2.5 py-2">
              <p className="eyebrow">Tokens</p>
              <p className="mt-1 font-mono text-[14px] font-semibold tabular-nums text-ink" data-testid="overview-usage-tokens">
                {formatProviderTokens(tokens)}
              </p>
            </div>
            <div className="rounded-lg border border-line bg-surface-inset/45 px-2.5 py-2">
              <p className="eyebrow">Success</p>
              <p className="mt-1 font-mono text-[14px] font-semibold tabular-nums text-ink" data-testid="overview-usage-success">
                {success === null ? "-" : formatProviderPercent(success)}
              </p>
            </div>
            <div className="rounded-lg border border-line bg-surface-inset/45 px-2.5 py-2">
              <p className="eyebrow">Cost</p>
              <p className="mt-1 font-mono text-[14px] font-semibold tabular-nums text-ink" data-testid="overview-usage-cost">
                {formatProviderUsd(cost)}
              </p>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}

function DeskIndexRail({
  onOpenStats,
  onOpenSettings,
}: {
  onOpenStats: (tab?: "summary" | "spend") => void;
  onOpenSettings: (section: string) => void;
}): React.ReactElement {
  const links: Array<{
    label: string;
    hint: string;
    icon: React.ComponentType<{ className?: string }>;
    action: () => void;
  }> = [
    {
      label: "Dashboard",
      hint: "Impact, hotspots, debt, spend",
      icon: BarChart3,
      action: () => onOpenStats("summary"),
    },
    {
      label: "Spend & tokens",
      hint: "Cost by day, model, provider",
      icon: Wallet,
      action: () => onOpenStats("spend"),
    },
    {
      label: "Review look",
      hint: "Comment style and preview",
      icon: Palette,
      action: () => onOpenSettings("look"),
    },
    {
      label: "Review rules",
      hint: "Categories, learning, agents",
      icon: ShieldCheck,
      action: () => onOpenSettings("review"),
    },
  ];
  return (
    <section className="panel overflow-hidden" aria-label="Desk index">
      <div className="border-b border-line px-4 py-3">
        <h2 className="text-[14px] font-semibold leading-none text-ink">Desk index</h2>
      </div>
      <div className="flex flex-col p-1.5">
        {links.map((link) => {
          const Icon = link.icon;
          return (
            <button
              key={link.label}
              type="button"
              onClick={link.action}
              className="group flex cursor-pointer items-center gap-3 rounded-[10px] px-2.5 py-2 text-left transition-colors duration-150 hover:bg-surface-hover"
            >
              <span className="grid size-8 shrink-0 place-items-center rounded-[9px] border border-line bg-surface-inset text-ink-muted transition-colors group-hover:border-line-strong group-hover:text-ink">
                <Icon className="size-3.5" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block text-[12.5px] font-medium text-ink">{link.label}</span>
                <span className="block truncate text-[11px] text-ink-subtle">{link.hint}</span>
              </span>
              <ChevronRight
                aria-hidden="true"
                className="size-3.5 shrink-0 text-ink-subtle transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-ink"
              />
            </button>
          );
        })}
      </div>
    </section>
  );
}

function TerminalDeck({
  snippets,
  copiedId,
  onCopy,
}: {
  snippets: typeof CLI_SNIPPETS;
  copiedId: string;
  onCopy: (id: string, cmd: string) => void;
}): React.ReactElement {
  return (
    <div className="terminal-card" data-testid="cli-terminal-deck">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
        <span className="flex items-center gap-2 font-mono text-[11px] text-[#cfccb9]">
          <span className="size-2 rounded-full bg-[#ffb24e]" aria-hidden="true" />
          diffotter / local terminal
        </span>
        <span className="font-mono text-[10.5px] text-[#9a9e89]">offline / 44 analyzers</span>
      </div>
      <div>
        {snippets.map((sn) => (
          <div key={sn.id} className="terminal-line flex flex-wrap items-center justify-between gap-2 px-4 py-3">
            <div className="min-w-0 flex-1">
              <p className="text-[11.5px] text-[#a9ac97]">{sn.label}</p>
              <code className="mt-1 block font-mono text-[12px] leading-relaxed text-[#f2eedd]">
                <span className="terminal-prompt mr-1.5" aria-hidden="true">
                  $
                </span>
                <span className="break-words">{sn.cmd}</span>
              </code>
            </div>
            <button
              type="button"
              onClick={() => onCopy(sn.id, sn.cmd)}
              aria-label={`Copy command: ${sn.cmd}`}
              className="inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border border-[#3a4130] bg-[#161b11] px-2.5 font-mono text-[11px] text-[#f2eedd] transition-colors hover:border-[#ffb24e] hover:text-[#ffb24e]"
            >
              {copiedId === sn.id ? (
                <>
                  <Check className="size-3.5 text-[#74cf9b]" aria-hidden="true" /> copied
                </>
              ) : (
                <>
                  <Copy className="size-3.5" aria-hidden="true" /> copy
                </>
              )}
            </button>
          </div>
        ))}
      </div>
      <div className="terminal-line flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 font-mono text-[10.5px] text-[#9a9e89]">
        <span>zero outbound calls</span>
        <span>Apache-2.0</span>
        <span>no account needed</span>
      </div>
    </div>
  );
}

export function OverviewPage({
  workMode,
  actTab,
  onActTabChange,
  workspace,
  canReview,
  overview,
  repositories,
  projectFilter,
  onProjectFilterChange,
  loading,
  error,
  onRefresh,
  onOpenSnapshot,
  onOpenStats,
  onOpenSettings,
  onDismissNotice,
  onPrefetchDesk,
  onNotify,
  localMode = false,
  meta,
  installations = [],
  onOpenWorktrees,
  localCaptureControls,
}: OverviewPageProps): React.ReactElement {
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  useEffect(() => {
    if (!workspace) return;
    let active = true;
    api.getUsageSummary({ workspace })
      .then((summary) => {
        if (active) setUsage(summary);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [workspace]);
  const [sourceTab, setSourceTab] = useState<SourceTab>(localMode ? "cli" : "prs");
  const [searchScope, setSearchScope] = useState<SearchScope>("title");
  const [query, setQuery] = useState("");
  const [authorFilter, setAuthorFilter] = useState("");
  const [suggestionFilter, setSuggestionFilter] = useState<SuggestionFilter>("all");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [copiedId, setCopiedId] = useState<string>("");

  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);

  const { prRows, cliRows } = useMemo(() => {
    const all = overview?.prs ?? [];
    const prs: OverviewPRRow[] = [];
    const cli: OverviewPRRow[] = [...(overview?.cliRuns ?? [])];
    const cliSeen = new Set(cli.map((r) => r.snapshotId));

    for (const row of all) {
      if (row.source === "cli" || row.pullNumber === 0) {
        if (!cliSeen.has(row.snapshotId)) {
          cli.push(row);
          cliSeen.add(row.snapshotId);
        }
      } else {
        prs.push(row);
      }
    }
    return { prRows: prs, cliRows: cli };
  }, [overview?.prs, overview?.cliRuns]);

  const authors = useMemo(() => {
    const set = new Set<string>();
    for (const r of [...prRows, ...cliRows]) {
      if (r.author && r.author.trim()) set.add(r.author.trim());
    }
    return [...set].sort();
  }, [prRows, cliRows]);

  const activeRows = sourceTab === "prs" ? prRows : cliRows;

  const filteredRows = useMemo(() => {
    const q = query.trim().toLowerCase();
    return activeRows.filter((row) => {
      if (statusFilter === "attention" && row.verdict !== "needs_attention") return false;
      if (statusFilter === "clean" && row.verdict !== "clean") return false;
      if (statusFilter === "incomplete" && row.state !== "incomplete") return false;
      if (statusFilter === "failed" && row.state !== "failed") return false;

      if (authorFilter && (row.author ?? "") !== authorFilter) return false;

      if (suggestionFilter === "has_open" && row.openFindings <= 0) return false;
      if (suggestionFilter === "fixed" && row.fixedFindings <= 0) return false;
      if (suggestionFilter === "clean" && (row.openFindings > 0 || row.verdict !== "clean")) return false;

      if (q) {
        if (searchScope === "number") {
          const clean = q.replace(/^#/, "");
          if (!String(row.pullNumber).includes(clean)) return false;
        } else if (searchScope === "author") {
          if (!(row.author ?? "").toLowerCase().includes(q.replace(/^@/, ""))) return false;
        } else {
          const hay = `${row.fullName} #${row.pullNumber} ${row.title}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
      }
      return true;
    });
  }, [activeRows, authorFilter, query, searchScope, statusFilter, suggestionFilter]);

  const reviewedTodayCount = useMemo(() => {
    if (typeof overview?.reviewedTodayCount === "number") return overview.reviewedTodayCount;
    return [...prRows, ...cliRows].filter((r) => r.reviewedToday || isSameDay(r.updatedAt)).length;
  }, [cliRows, overview?.reviewedTodayCount, prRows]);

  const skippedCount = useMemo(() => {
    if (typeof overview?.skippedCount === "number") return overview.skippedCount;
    return [...prRows, ...cliRows].filter((r) => Boolean(r.skipped)).length;
  }, [cliRows, overview?.skippedCount, prRows]);

  const needsAttentionCount = useMemo(() => {
    if (typeof overview?.needsAttentionCount === "number") return overview.needsAttentionCount;
    return [...prRows, ...cliRows].filter((r) => r.verdict === "needs_attention").length;
  }, [cliRows, overview?.needsAttentionCount, prRows]);

  const openFindingsCount = useMemo(() => {
    if (typeof overview?.openFindings === "number") return overview.openFindings;
    return [...prRows, ...cliRows].reduce((acc, r) => acc + (r.openFindings || 0), 0);
  }, [cliRows, overview?.openFindings, prRows]);

  const fixedFindingsCount = useMemo(() => {
    if (typeof overview?.fixedFindings === "number") return overview.fixedFindings;
    return [...prRows, ...cliRows].reduce((acc, r) => acc + (r.fixedFindings || 0), 0);
  }, [cliRows, overview?.fixedFindings, prRows]);

  const hasFilters = Boolean(query.trim() || authorFilter || projectFilter || suggestionFilter !== "all" || statusFilter !== "all");

  function clearFilters() {
    setQuery("");
    setAuthorFilter("");
    setSuggestionFilter("all");
    setStatusFilter("all");
    if (projectFilter) onProjectFilterChange("");
  }

  async function copySnippet(id: string, cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedId(id);
      onNotify(`Copied: ${cmd}`, "ok");
      window.setTimeout(() => setCopiedId((cur) => (cur === id ? "" : cur)), 1600);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  async function dismiss(repo: ProjectLane) {
    try {
      await onDismissNotice(repo.owner, repo.name);
    } catch {
      void api.dismissRepoNotice(repo.owner, repo.name);
    }
  }

  // ACT mode: manual triage queue and patch tester.
  if (workMode === "triage") {
    return (
      <div className="flex flex-col gap-5" data-testid="overview-page" data-lens="act">
        <PageHead title="Action desk">
          Manual triage queue and patch tester. Switch to Watch for calm reading.
        </PageHead>

        <UnderlineTabs
          label="Action desk view"
          value={actTab}
          onChange={(v) => onActTabChange(v)}
          options={[
            { value: "queue", label: "Triage queue", testId: "act-tab-queue" },
            ...(canReview ? [{ value: "patch" as const, label: "Try a patch", testId: "act-tab-patch" }] : []),
          ]}
        />

        <Suspense fallback={<Skeleton className="h-64 w-full" />}>
          {actTab === "queue" ? (
            <QueuePage
              headingLevel={2}
              workspace={workspace}
              repositories={repositories}
              canReview={canReview}
              onOpenSnapshot={onOpenSnapshot}
              onPrefetchDesk={onPrefetchDesk}
              onNotify={onNotify}
            />
          ) : (
            <WorkbenchPage headingLevel={2} onNotify={onNotify} />
          )}
        </Suspense>
      </div>
    );
  }

  const connectedCount = activeRepos.length || overview?.lanes.length || 0;
  const localControls = sourceTab === "cli" && localCaptureControls ? (
    <div className="flex flex-wrap items-center gap-2">{localCaptureControls}</div>
  ) : null;

  const filterConsole = (
    <div data-testid="overview-filter-bar" className="filter-console">
      <div className="flex min-w-[210px] flex-1 items-center gap-1 rounded-[10px] border border-transparent bg-transparent pl-2 pr-1 transition-[border-color,background-color] focus-within:border-line-strong focus-within:bg-surface">
        <Search className="size-4 shrink-0 text-ink-subtle" aria-hidden="true" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={
            searchScope === "number"
              ? "Search by PR number..."
              : searchScope === "author"
                ? "Search by author..."
                : "Search by title or repository..."
          }
          className="h-8 flex-1 border-0 bg-transparent px-1.5 text-[13px] shadow-none focus-visible:border-0"
          aria-label="Search reviews"
          data-testid="overview-search"
        />
        <div className="hidden items-center gap-0.5 rounded-[8px] border border-line bg-surface-inset/70 p-0.5 sm:flex" role="group" aria-label="Search field">
          {(["title", "number", "author"] as SearchScope[]).map((sc) => (
            <button
              key={sc}
              type="button"
              aria-pressed={searchScope === sc}
              onClick={() => setSearchScope(sc)}
              className={cn(
                "cursor-pointer rounded-[6px] px-1.5 py-0.5 text-[10.5px] font-medium capitalize transition-colors",
                searchScope === sc
                  ? "bg-surface text-ink shadow-[0_0_0_1px_var(--line-strong)]"
                  : "text-ink-subtle hover:text-ink",
              )}
            >
              {sc}
            </button>
          ))}
        </div>
      </div>

      <span aria-hidden="true" className="hidden h-5 w-px bg-line lg:block" />

      <SelectField
        aria-label="Filter by repository"
        data-testid="overview-project-filter"
        icon={<FolderGit2 className="size-3.5" />}
        value={projectFilter}
        onChange={(e) => onProjectFilterChange(e.target.value)}
        searchable
        className={cn(
          "h-8 text-[12px]",
          projectFilter ? "border-ink bg-surface text-ink" : "border-transparent bg-transparent hover:border-line-strong hover:bg-surface",
        )}
      >
        <option value="">All repositories</option>
        {activeRepos.map((r) => (
          <option key={r.id} value={r.fullName}>
            {r.fullName}
          </option>
        ))}
      </SelectField>

      <SelectField
        aria-label="Filter by author"
        icon={<UserRound className="size-3.5" />}
        value={authorFilter}
        onChange={(e) => setAuthorFilter(e.target.value)}
        className={cn(
          "h-8 text-[12px]",
          authorFilter ? "border-ink bg-surface text-ink" : "border-transparent bg-transparent hover:border-line-strong hover:bg-surface",
        )}
      >
        <option value="">All authors</option>
        {authors.map((a) => (
          <option key={a} value={a}>
            @{a}
          </option>
        ))}
      </SelectField>

      <SelectField
        aria-label="Filter by suggestions"
        icon={<Sparkles className="size-3.5" />}
        value={suggestionFilter}
        onChange={(e) => setSuggestionFilter(e.target.value as SuggestionFilter)}
        className={cn(
          "h-8 text-[12px]",
          suggestionFilter !== "all" ? "border-ink bg-surface text-ink" : "border-transparent bg-transparent hover:border-line-strong hover:bg-surface",
        )}
      >
        <option value="all">All suggestions</option>
        <option value="has_open">Has open</option>
        <option value="fixed">Has fixed</option>
        <option value="clean">Clean only</option>
      </SelectField>

      <SelectField
        aria-label="Filter by status"
        value={statusFilter}
        onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
        className={cn(
          "h-8 text-[12px]",
          statusFilter !== "all" ? "border-ink bg-surface text-ink" : "border-transparent bg-transparent hover:border-line-strong hover:bg-surface",
        )}
      >
        <option value="all">All statuses</option>
        <option value="attention">Needs attention</option>
        <option value="clean">Clean</option>
        <option value="incomplete">Incomplete</option>
        <option value="failed">Failed</option>
      </SelectField>

      {hasFilters ? (
        <Button variant="ghost" size="sm" className="h-8 px-2.5 text-xs" onClick={clearFilters}>
          Clear
        </Button>
      ) : null}
    </div>
  );

  // WATCH mode: calm Reviews ledger split into Pull requests and CLI.
  return (
    <div className="flex flex-col gap-5" data-testid="overview-page" data-lens="watch">
      <PageHead
        title="Reviews"
        actions={
          <Button variant="outline" size="sm" onClick={onRefresh} disabled={loading} data-testid="overview-refresh" className="h-9 px-3.5">
            <RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> Refresh
          </Button>
        }
      >
        Pull request and CLI reviews across {connectedCount} connected project{connectedCount === 1 ? "" : "s"}.
        {skippedCount > 0 ? ` ${skippedCount} skipped.` : ""}
      </PageHead>

      <section aria-label="Workspace readout" className="grid grid-cols-2 gap-2.5 sm:gap-3 xl:grid-cols-4">
        <StatPlate
          label="Reviewed today"
          value={reviewedTodayCount}
          hint="reviews landed today"
          visual={<PulseTicks />}
        />
        <StatPlate
          label="Needs attention"
          value={needsAttentionCount}
          hint={needsAttentionCount > 0 ? "waiting on a person" : "nothing waiting"}
          tone={needsAttentionCount > 0 ? "attn" : "neutral"}
          visual={<PatchTile />}
          onClick={() => setStatusFilter((cur) => (cur === "attention" ? "all" : "attention"))}
          active={statusFilter === "attention"}
          testId="stat-attention"
        />
        <StatPlate
          label="Open findings"
          value={openFindingsCount}
          hint="still unresolved"
          visual={<HatchTile />}
          onClick={() => setSuggestionFilter((cur) => (cur === "has_open" ? "all" : "has_open"))}
          active={suggestionFilter === "has_open"}
          testId="stat-open"
        />
        <StatPlate
          label="Fixed findings"
          value={fixedFindingsCount}
          hint="implemented after review"
          tone="ok"
          visual={<CheckCircle2 className="size-7 text-ok" aria-hidden="true" />}
          onClick={() => setSuggestionFilter((cur) => (cur === "fixed" ? "all" : "fixed"))}
          active={suggestionFilter === "fixed"}
          testId="stat-fixed"
        />
      </section>

      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_312px]">
        <div className="flex min-w-0 flex-col gap-4">
          <UnderlineTabs
            label="Review source"
            value={sourceTab}
            onChange={setSourceTab}
            options={[
              { value: "prs", label: "Pull requests", count: prRows.length, testId: "reviews-tab-prs" },
              { value: "cli", label: "CLI", count: cliRows.length, testId: "reviews-tab-cli" },
            ]}
          />

          {error ? <Alert variant="danger">{error}</Alert> : null}

          {/* Dismissible disconnect notices */}
          {(overview?.disconnectedRepos ?? []).map((repo) => (
            <div
              key={repo.repositoryId}
              data-testid={`disconnect-notice-${repo.fullName}`}
              className="signal-banner flex flex-wrap items-center justify-between gap-3 text-[13px] text-ink"
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <AlertTriangle className="size-4 shrink-0 text-amber-ink" aria-hidden="true" />
                <span className="min-w-0">
                  <strong className="font-semibold">{repo.fullName}</strong> is no longer connected
                  {repo.lastError ? ` (${repo.lastError})` : ""}. History stays under Settings -&gt; Repositories.
                </span>
              </span>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button variant="outline" size="sm" className="h-7 text-xs" onClick={() => onOpenSettings("repositories")}>
                  Manage
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="size-7"
                  aria-label={`Dismiss notice for ${repo.fullName}`}
                  onClick={() => void dismiss(repo)}
                >
                  <X className="size-3.5" />
                </Button>
              </div>
            </div>
          ))}

          {/* Noisy rule alert link */}
          {(overview?.noisyRuleAlerts ?? 0) > 0 ? (
            <button
              type="button"
              onClick={() => onOpenSettings("review")}
              className="panel-interactive group flex w-full cursor-pointer items-center gap-3 px-4 py-2.5 text-left text-[13px] text-ink"
            >
              <span className="grid size-7 shrink-0 place-items-center rounded-[8px] border border-amber-border bg-amber-soft text-amber-ink">
                <Sparkles className="size-3.5" aria-hidden="true" />
              </span>
              <span className="min-w-0 flex-1">
                <strong className="font-semibold">{overview?.noisyRuleAlerts}</strong> rule
                {overview?.noisyRuleAlerts === 1 ? " is" : "s are"} generating low-action findings. Review under Settings
                -&gt; Review &amp; rules.
              </span>
              <ChevronRight
                aria-hidden="true"
                className="size-4 shrink-0 text-ink-subtle transition-transform group-hover:translate-x-0.5 group-hover:text-ink"
              />
            </button>
          ) : null}

          {localControls}

          {filterConsole}

          {loading && !overview ? (
            <div className="flex flex-col gap-2">
              <Skeleton className="h-20 w-full" />
              <Skeleton className="h-20 w-full" />
              <Skeleton className="h-20 w-full" />
            </div>
          ) : sourceTab === "prs" ? (
            <section className="panel overflow-hidden" aria-label="Pull request reviews" data-testid="overview-pr-list">
              {filteredRows.length === 0 ? (
                <EmptyState
                  title={hasFilters ? "No pull requests match your filters" : "No pull requests reviewed yet"}
                  action={
                    hasFilters ? (
                      <Button variant="outline" size="sm" onClick={clearFilters}>
                        Clear filters
                      </Button>
                    ) : (
                      <div className="flex flex-wrap gap-2">
                        <Button size="sm" onClick={() => onOpenSettings("repositories")}>
                          <GitPullRequest className="size-3.5" /> Connect repository
                        </Button>
                        <Button variant="outline" size="sm" onClick={() => setSourceTab("cli")}>
                          <Terminal className="size-3.5" /> Try CLI locally
                        </Button>
                      </div>
                    )
                  }
                >
                  {hasFilters
                    ? "Try clearing the search query or switching repository/status filters."
                    : "Connect a GitHub, GitLab, Forgejo, Bitbucket, or Azure DevOps repository to review pull requests automatically."}
                </EmptyState>
              ) : (
                <ul className="divide-y divide-line">
                  {filteredRows.map((row, idx) => (
                    <ReviewRow
                      key={`${row.repositoryId}-${row.snapshotId}`}
                      row={row}
                      index={idx}
                      onOpen={() => onOpenSnapshot(row.snapshotId, row.fullName)}
                      onPrefetchDesk={onPrefetchDesk}
                    />
                  ))}
                </ul>
              )}
            </section>
          ) : (
            <section className="panel overflow-hidden" aria-label="CLI reviews" data-testid="overview-cli-list">
              {filteredRows.length === 0 ? (
                <div className="p-5 sm:p-8">
                  <div className="mx-auto flex max-w-2xl flex-col items-center gap-4 text-center">
                    <span className="grid size-12 place-items-center rounded-[14px] border border-line bg-surface-inset text-amber-ink">
                      <Terminal className="size-5" aria-hidden="true" />
                    </span>
                    <h2 className="text-[16px] font-semibold leading-snug text-ink">
                      {hasFilters ? "No CLI reviews match your filters" : "Review locally from your terminal"}
                    </h2>
                    <p className="max-w-[54ch] text-[13.5px] leading-relaxed text-ink-muted">
                      DiffOtter runs all 44 deterministic analyzers completely offline with zero outbound calls. Push
                      local snapshots straight into this workspace with <span className="font-mono text-[12.5px]">diffotter</span>.
                    </p>
                    {hasFilters ? (
                      <Button variant="outline" size="sm" onClick={clearFilters}>
                        Clear filters
                      </Button>
                    ) : null}
                  </div>
                </div>
              ) : (
                <ul className="divide-y divide-line">
                  {filteredRows.map((row, idx) => (
                    <ReviewRow
                      key={`${row.repositoryId}-${row.snapshotId}`}
                      row={{ ...row, source: "cli" }}
                      index={idx}
                      onOpen={() => onOpenSnapshot(row.snapshotId, row.fullName)}
                      onPrefetchDesk={onPrefetchDesk}
                    />
                  ))}
                </ul>
              )}
            </section>
          )}
        </div>

        <aside className="flex min-w-0 flex-col gap-4 lg:sticky lg:top-[84px]">
          {!localMode && sourceTab === "prs" ? (
            <ProjectLanesRail
              lanes={overview?.lanes ?? []}
              quietLanes={overview?.quietLanes ?? 0}
              projectFilter={projectFilter}
              onPickProject={onProjectFilterChange}
              openFindings={openFindingsCount}
              fixedFindings={fixedFindingsCount}
              completionRate={overview?.health?.completionRate}
              monthSpendUsd={overview?.monthSpendUsd ?? 0}
              monthBudgetUsd={overview?.monthBudgetUsd}
              onOpenStats={(t) => onOpenStats(t ?? "summary")}
            />
          ) : null}
          {sourceTab === "cli" && filteredRows.length > 0 ? (
            <TerminalDeck snippets={CLI_SNIPPETS} copiedId={copiedId} onCopy={(id, cmd) => void copySnippet(id, cmd)} />
          ) : null}
          {sourceTab === "cli" && filteredRows.length === 0 && !hasFilters ? (
            <TerminalDeck snippets={CLI_SNIPPETS} copiedId={copiedId} onCopy={(id, cmd) => void copySnippet(id, cmd)} />
          ) : null}
          {!localMode || (meta?.providerSource && meta.providerSource !== "none") ? (
            <ConnectionsStatsRail
              meta={meta}
              installations={installations}
              activeRepoCount={activeRepos.length}
              usage={usage}
              onOpenSettings={(section, opts) => onOpenSettings(section, opts)}
              onOpenStats={(t) => onOpenStats(t ?? "summary")}
              onOpenWorktrees={onOpenWorktrees}
              localMode={localMode}
            />
          ) : null}
          <DeskIndexRail
            onOpenStats={(t) => onOpenStats(t ?? "summary")}
            onOpenSettings={(section) => onOpenSettings(section)}
          />
        </aside>
      </div>
    </div>
  );
}
