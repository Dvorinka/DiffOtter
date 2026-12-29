import React, { useEffect, useMemo, useState } from "react";
import {
  BarChart3,
  Cog,
  Eye,
  GitPullRequest,
  ListChecks,
  Moon,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Sun,
} from "lucide-react";
import type { MeResponse, PullRequestRevision, Repository, ServerMeta } from "@/api/client";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectField } from "@/components/ui/primitives";
import { Tooltip } from "@/components/ui/tooltip";
import { Segmented } from "@/components/Page";
import { BrandLogo } from "@/components/StatusBadges";
import { validateEditorTemplate, type EditorPreset } from "@/lib/editorLinks";
import { useDisplayPrefs, type CodeSizePref, type DensityPref, type DiffModePref } from "@/lib/prefs";
import { cn, stateLabel } from "@/lib/utils";

export type RouteKey =
  | "overview"
  | "review"
  | "stats"
  | "settings"
  | "missing";

export type AppStatsTabKey =
  | "summary"
  | "delivered"
  | "productivity"
  | "hotspots"
  | "debt"
  | "spend"
  | "security";

interface AppShellProps {
  route: RouteKey;
  onNavigate: (
    route: RouteKey,
    opts?: {
      settingsSection?: string;
      statsTab?: AppStatsTabKey;
      actTab?: "queue" | "patch";
      workMode?: "overview" | "triage";
      providersSubTab?: "providers" | "routing" | "budget";
      integrationsTab?: "issues" | "mcp";
    },
  ) => void;
  workMode: "overview" | "triage";
  onWorkModeChange: (mode: "overview" | "triage") => void;
  meta: ServerMeta | null;
  caller?: MeResponse | null;
  repositories: Repository[];
  revisions?: PullRequestRevision[];
  onOpenRevision?: (rev: PullRequestRevision) => void;
  activeFiles?: string[];
  onOpenActiveFile?: (path: string) => void;
  onFilterProject?: (fullName: string) => void;
  workspace: string;
  onWorkspaceChange: (ws: string) => void;
  dark: boolean;
  onToggleTheme: () => void;
  localMode?: "working_tree" | "staged" | "base";
  onLocalModeChange?: (mode: "working_tree" | "staged" | "base") => void;
  onRefreshLocal?: () => void;
  refreshingLocal?: boolean;
  localAutoRefresh?: boolean;
  onToggleLocalAutoRefresh?: () => void;
  attentionCount?: number;
  onSignOut?: () => void;
  children: React.ReactNode;
}

const NAV: Array<{ key: RouteKey; label: string; shortLabel: string; icon: React.ComponentType<{ className?: string }> }> = [
  { key: "overview", label: "Reviews", shortLabel: "Reviews", icon: GitPullRequest },
  { key: "stats", label: "Dashboard", shortLabel: "Dashboard", icon: BarChart3 },
  { key: "settings", label: "Settings", shortLabel: "Settings", icon: Cog },
];

const SETTINGS_PALETTE_ITEMS = [
  { section: "providers", label: "Settings: AI providers & budget" },
  { section: "repositories", label: "Settings: Repositories & author filters" },
  { section: "integrations", label: "Settings: Integrations & MCP agents" },
  { section: "review", label: "Settings: Review & rules" },
  { section: "approval", label: "Settings: Approval & policies" },
  { section: "look", label: "Settings: Review look" },
  { section: "server", label: "Settings: System" },
];


function NavPatch(): React.ReactElement {
  return (
    <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true" className="shrink-0">
      <rect width="10" height="10" rx="2.5" fill="var(--amber-brand)" />
      <path d="M2.2 5h2.1M5.7 5h2.1M6.75 3.95v2.1" stroke="#171914" strokeWidth="1.05" strokeLinecap="round" />
    </svg>
  );
}

const LOCAL_SCOPES: Array<{ key: "working_tree" | "staged" | "base"; label: string }> = [
  { key: "working_tree", label: "Working tree" },
  { key: "staged", label: "Staged" },
  { key: "base", label: "Base" },
];

const SHORTCUTS: Array<{ title: string; keys: Array<[string, string]> }> = [
  { title: "Anywhere", keys: [["/", "Jump to"], ["?", "Show this list"]] },
  { title: "Reviews", keys: [["j k", "Move down or up"], ["Enter", "Open"], ["r", "Refresh"]] },
  { title: "Reading a patch", keys: [["] [", "Next or previous file"], ["} {", "Next or previous hunk"], ["g g", "Top of file"], ["G", "Bottom of file"], ["u s", "Unified or split"], ["f", "Focus"]] },
  { title: "Act mode (triage)", keys: [["t", "Decide one at a time"], ["n p", "Next or previous"], ["v", "Mark file read"], ["a d x", "Draft accept, dismiss or resolve"], ["w", "Why this finding was raised"]] },
];

export function AppShell({
  route,
  onNavigate,
  workMode,
  onWorkModeChange,
  meta,
  caller,
  repositories,
  revisions = [],
  onOpenRevision,
  activeFiles = [],
  onOpenActiveFile,
  onFilterProject,
  workspace,
  onWorkspaceChange,
  dark,
  onToggleTheme,
  localMode = "working_tree",
  onLocalModeChange,
  onRefreshLocal,
  refreshingLocal,
  localAutoRefresh = false,
  onToggleLocalAutoRefresh,
  attentionCount = 0,
  onSignOut,
  children,
}: AppShellProps): React.ReactElement {
  const [prefsOpen, setPrefsOpen] = useState(false);
  const [prefs, updatePrefs, resetPrefs] = useDisplayPrefs();
  const editorTemplateError =
    prefs.editor.preset === "custom" && prefs.editor.customTemplate.trim() !== ""
      ? (validateEditorTemplate(prefs.editor.customTemplate).error ?? null)
      : null;
  const prefsRef = React.useRef<HTMLDivElement>(null);
  const [cmdOpen, setCmdOpen] = useState(false);
  const [helpOpen, setHelpOpen] = useState(false);
  const [cmdQuery, setCmdQuery] = useState("");
  const [cmdIdx, setCmdIdx] = useState(0);

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      const typing =
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          Boolean(target.closest?.('button[aria-haspopup="listbox"], [data-select-popover]')));
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setCmdIdx(0);
        setCmdOpen((o) => !o);
      } else if (!typing && e.key === "?") {
        e.preventDefault();
        setHelpOpen((o) => !o);
      } else if (!typing && e.key === "/") {
        e.preventDefault();
        setCmdIdx(0);
        setCmdOpen(true);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useEffect(() => {
    if (!prefsOpen) return;
    function onDown(e: MouseEvent) {
      if (prefsRef.current && !prefsRef.current.contains(e.target as Node)) setPrefsOpen(false);
    }
    function onEsc(e: KeyboardEvent) {
      if (e.key === "Escape") setPrefsOpen(false);
    }
    document.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onEsc);
    };
  }, [prefsOpen]);

  const cmdActions = useMemo(() => {
    const list = [
      ...NAV.map((i) => ({
        label: `Go to ${i.label}`,
        hint: "Page",
        action: () => onNavigate(i.key),
      })),
      {
        label: "Switch to Watch mode (read-only overview)",
        hint: "Mode",
        action: () => onWorkModeChange("overview"),
      },
      {
        label: "Switch to Act mode (manual triage & queue)",
        hint: "Mode",
        action: () => onWorkModeChange("triage"),
      },
      {
        label: "Open Dashboard: Reviews",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "summary" }),
      },
      {
        label: "Open Dashboard: Delivered as asked",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "delivered" }),
      },
      {
        label: "Open Dashboard: Productivity (DORA)",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "productivity" }),
      },
      {
        label: "Open Dashboard: Code hotspots",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "hotspots" }),
      },
      {
        label: "Open Dashboard: Tech debt",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "debt" }),
      },
      {
        label: "Open Dashboard: Spend & tokens",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "spend" }),
      },
      {
        label: "Open Dashboard: Security posture",
        hint: "Dashboard",
        action: () => onNavigate("stats", { statsTab: "security" }),
      },
      {
        label: "Try a patch (Act mode)",
        hint: "Tool",
        action: () => {
          onWorkModeChange("triage");
          onNavigate("overview", { workMode: "triage", actTab: "patch" });
        },
      },
      ...SETTINGS_PALETTE_ITEMS.map((s) => ({
        label: s.label,
        hint: "Settings",
        action: () => onNavigate("settings", { settingsSection: s.section }),
      })),
      ...(onOpenRevision
        ? revisions.map((rev) => ({
            label: rev.prTitle
              ? `#${rev.pullRequestNumber} ${rev.prTitle}`
              : `Open PR #${rev.pullRequestNumber} (${rev.head.slice(0, 7)})`,
            hint: rev.prAuthor ? `@${rev.prAuthor}, ${stateLabel(rev.latestRun?.state)}` : stateLabel(rev.latestRun?.state),
            action: () => onOpenRevision(rev),
          }))
        : []),
      ...(route === "review" && onOpenActiveFile && activeFiles.length > 0
        ? activeFiles.map((filePath) => ({
            label: filePath.split("/").pop() || filePath,
            hint: filePath.includes("/") ? filePath.slice(0, filePath.lastIndexOf("/")) : "File in snapshot",
            action: () => onOpenActiveFile(filePath),
          }))
        : []),
      ...repositories
        .filter((r) => r.accessState === "active")
        .map((r) => ({
          label: `Show only ${r.fullName}`,
          hint: "Project filter",
          action: () => onFilterProject?.(r.fullName),
        })),
      {
        label: `Switch to ${prefs.diffMode === "unified" ? "split" : "unified"} diff`,
        hint: "Display",
        action: () => updatePrefs({ diffMode: prefs.diffMode === "unified" ? "split" : "unified" }),
      },
      {
        label: `Turn line wrap ${prefs.wrapLines ? "off" : "on"}`,
        hint: "Display",
        action: () => updatePrefs({ wrapLines: !prefs.wrapLines }),
      },
      {
        label: `Use ${prefs.density === "compact" ? "comfortable" : "compact"} density`,
        hint: "Display",
        action: () => updatePrefs({ density: prefs.density === "compact" ? "comfortable" : "compact" }),
      },
      {
        label: "Open keyboard shortcuts",
        hint: "Help",
        action: () => setHelpOpen(true),
      },
      {
        label: `Use ${dark ? "light" : "dark"} theme`,
        hint: "Display",
        action: onToggleTheme,
      },
    ];
    const q = cmdQuery.trim().toLowerCase();
    return q ? list.filter((a) => a.label.toLowerCase().includes(q) || a.hint.toLowerCase().includes(q)) : list;
  }, [activeFiles, cmdQuery, dark, onFilterProject, onNavigate, onOpenActiveFile, onOpenRevision, onToggleTheme, onWorkModeChange, prefs.density, prefs.diffMode, prefs.wrapLines, repositories, revisions, route, updatePrefs]);

  const safeCmdIdx = Math.min(cmdIdx, Math.max(0, cmdActions.length - 1));

  function handleCmdKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setCmdIdx((prev) => Math.min(cmdActions.length - 1, prev + 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setCmdIdx((prev) => Math.max(0, prev - 1));
    } else if (e.key === "Enter" && cmdActions[safeCmdIdx]) {
      e.preventDefault();
      cmdActions[safeCmdIdx]?.action();
      setCmdOpen(false);
      setCmdQuery("");
      setCmdIdx(0);
    }
  }

  return (
    <div className="relative flex h-dvh flex-col overflow-hidden bg-canvas text-ink">
      <a
        href="#main"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById("main")?.focus();
        }}
        className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-50 focus:rounded-lg focus:bg-ink focus:px-3 focus:py-2 focus:text-sm focus:text-surface"
      >
        Skip to content
      </a>

      {/* Masthead: brand, serif destination index, instrument cluster */}
      <header
        className={cn(
          route === "review" && meta?.mode !== "local" && "max-md:hidden",
          "sticky top-0 z-30 shrink-0 border-b border-line bg-canvas/80 backdrop-blur-xl",
        )}
      >
        <div className="mx-auto flex h-[64px] w-full max-w-[1480px] items-center justify-between gap-2 px-2 sm:gap-3 sm:px-5 lg:px-8">
          {/* Left: Brand + Workspace */}
          <div className="flex min-w-0 items-center gap-1.5 sm:gap-3">
            <button
              type="button"
              onClick={() => onNavigate("overview")}
              className="group flex shrink-0 cursor-pointer items-center rounded-lg px-1 py-1 transition-opacity hover:opacity-85"
              aria-label="DiffOtter, go to reviews"
            >
              <span className="hidden sm:inline-flex">
                <BrandLogo dark={dark} />
              </span>
              <span className="inline-flex sm:hidden">
                <BrandLogo dark={dark} compact />
              </span>
            </button>
            {meta?.mode === "demo" ? (
              <SelectField
                aria-label="Workspace"
                data-testid="workspace-switcher"
                wrapperClassName="hidden xl:inline-flex"
                value={workspace}
                onChange={(e) => onWorkspaceChange(e.target.value)}
                className="h-8 border-transparent bg-transparent font-mono text-[11.5px] text-ink-muted hover:border-line hover:bg-surface-inset/70"
              >
                <option value={meta.workspace}>{meta.workspace} workspace</option>
                <option value="other-ws">other-ws workspace</option>
              </SelectField>
            ) : null}
          </div>

          {/* Center: editorial destination index (no pill chrome) */}
          <nav aria-label="Primary" className="mx-auto hidden h-full items-stretch gap-1 md:flex">
            {NAV.map((item) => {
              const active = route === item.key || (route === "review" && item.key === "overview");
              const count = item.key === "overview" ? attentionCount : 0;
              return (
                <button
                  key={item.key}
                  type="button"
                  data-testid={`nav-${item.key}`}
                  aria-current={active ? "page" : undefined}
                  aria-label={count > 0 ? `${item.label}, ${count} need attention` : item.label}
                  onClick={() => onNavigate(item.key)}
                  className={cn(
                    "group relative flex h-full cursor-pointer items-center gap-2 px-2.5 transition-colors duration-150 ease-[var(--ease-out)] lg:px-3.5",
                    active ? "text-ink" : "text-ink-subtle hover:text-ink",
                  )}
                >
                  <span className="flex size-2.5 shrink-0 items-center justify-center" aria-hidden="true">
                    {active ? (
                      <NavPatch />
                    ) : (
                      <span className="size-[7px] rounded-[2px] border border-line-strong transition-colors group-hover:border-ink-subtle" />
                    )}
                  </span>
                  <span className="font-serif text-[21px] leading-none lg:text-[23px]">{item.label}</span>
                  {count > 0 ? (
                    <span className="self-start pt-[14px] font-mono text-[10.5px] font-semibold leading-none text-amber-ink tabular-nums">
                      {count}
                    </span>
                  ) : null}
                  <span
                    aria-hidden="true"
                    className={cn(
                      "absolute inset-x-2.5 bottom-0 h-[2px] rounded-full transition-all duration-200 lg:inset-x-3.5",
                      active ? "bg-ink opacity-100" : "bg-ink opacity-0 group-hover:opacity-20",
                    )}
                  />
                </button>
              );
            })}
          </nav>

          {/* Right: Global Watch | Act lens switch + Utilities */}
          <div className="flex shrink-0 items-center gap-1 sm:gap-1.5">
            <div
              role="group"
              aria-label="Review lens"
              className="relative grid grid-cols-2 items-center rounded-full border border-line-strong bg-surface-inset/80 p-[3px]"
            >
              <span
                aria-hidden="true"
                className={cn(
                  "pointer-events-none absolute inset-y-[3px] left-[3px] w-[calc((100%-6px)/2)] rounded-full bg-ink shadow-[0_1px_3px_rgba(0,0,0,0.35)] transition-transform duration-300 ease-[var(--ease-out)]",
                  workMode === "triage" && "translate-x-full",
                )}
              />
              <Tooltip content="Watch mode: calm read-only overview and stats" side="bottom">
                <button
                  type="button"
                  data-testid="mode-watch"
                  aria-pressed={workMode === "overview"}
                  onClick={() => onWorkModeChange("overview")}
                  className={cn(
                    "relative z-10 inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-full px-2.5 text-[12px] font-medium transition-colors duration-200 max-sm:gap-1 max-sm:px-2 max-sm:text-[11.5px]",
                    workMode === "overview" ? "text-surface" : "text-ink-muted hover:text-ink",
                  )}
                >
                  <Eye className="size-3.5 shrink-0" />
                  <span>Watch</span>
                </button>
              </Tooltip>
              <Tooltip content="Act mode: manual triage queue, patch tester, and decisions" side="bottom">
                <button
                  type="button"
                  data-testid="mode-act"
                  aria-pressed={workMode === "triage"}
                  onClick={() => onWorkModeChange("triage")}
                  className={cn(
                    "relative z-10 inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-full px-2.5 text-[12px] font-medium transition-colors duration-200 max-sm:gap-1 max-sm:px-2 max-sm:text-[11.5px]",
                    workMode === "triage" ? "text-surface" : "text-ink-muted hover:text-ink",
                  )}
                >
                  <ListChecks className="size-3.5 shrink-0" />
                  <span>Act</span>
                </button>
              </Tooltip>
            </div>

            <button
              type="button"
              onClick={() => {
                setCmdIdx(0);
                setCmdOpen(true);
              }}
              data-testid="cmd-palette-btn"
              aria-label="Jump to a page, pull request, setting or project filter"
              className="ml-0.5 inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[10px] border border-line-strong bg-surface/70 px-1.5 text-[12px] text-ink-muted transition-colors hover:border-ink-subtle hover:bg-surface hover:text-ink sm:ml-1 sm:px-2 xl:w-[148px] xl:px-2.5"
            >
              <Search className="size-3.5 shrink-0" />
              <span className="hidden flex-1 text-left xl:inline">Jump to</span>
              <kbd className="hidden min-w-5 rounded-[5px] border border-line-strong bg-surface-inset px-1.5 py-0.5 text-center font-mono text-[10px] leading-none xl:inline">
                /
              </kbd>
            </button>

            <div className="relative" ref={prefsRef}>
              <Tooltip content="Display preferences" side="bottom">
                <Button
                  variant="ghost"
                  size="icon"
                  className={cn("size-8 rounded-[10px]", prefsOpen && "bg-surface-hover text-ink")}
                  data-testid="display-prefs-btn"
                  aria-label="Display preferences"
                  aria-expanded={prefsOpen}
                  aria-controls="display-prefs-popover"
                  onClick={() => setPrefsOpen((o) => !o)}
                >
                  <SlidersHorizontal className="size-4" />
                </Button>
              </Tooltip>
              {prefsOpen ? (
                <div
                  id="display-prefs-popover"
                  role="dialog"
                  aria-label="Display preferences"
                  data-testid="display-prefs-popover"
                  style={{ boxShadow: "var(--shadow-pop)" }}
                  className="absolute right-0 top-10 z-50 w-72 max-w-[calc(100vw-2rem)] rounded-[16px] border border-line-strong bg-surface p-4 text-[13px]"
                >
                  <div className="mb-3 flex items-center justify-between">
                    <span className="font-semibold text-ink">Display preferences</span>
                    <button
                      type="button"
                      data-testid="prefs-reset-btn"
                      onClick={resetPrefs}
                      className="cursor-pointer text-xs text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
                    >
                      Reset
                    </button>
                  </div>
                  <div className="flex flex-col gap-3">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-ink-muted">Theme</span>
                      <Segmented
                        label="Theme"
                        value={dark ? "dark" : "light"}
                        onChange={(v) => {
                          if ((v === "dark") !== dark) onToggleTheme();
                        }}
                        options={[
                          { value: "light", label: "Light", testId: "prefs-theme-light" },
                          { value: "dark", label: "Dark", testId: "prefs-theme-dark" },
                        ]}
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-ink-muted">Diff layout</span>
                      <Segmented
                        label="Diff layout preference"
                        value={prefs.diffMode}
                        onChange={(v) => updatePrefs({ diffMode: v as DiffModePref })}
                        options={[
                          { value: "unified", label: "Unified", testId: "prefs-diff-unified" },
                          { value: "split", label: "Split", testId: "prefs-diff-split" },
                        ]}
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-ink-muted">Wrap lines</span>
                      <Segmented
                        label="Wrap long lines"
                        value={prefs.wrapLines ? "on" : "off"}
                        onChange={(v) => updatePrefs({ wrapLines: v === "on" })}
                        options={[
                          { value: "on", label: "On", testId: "prefs-wrap-on" },
                          { value: "off", label: "Off", testId: "prefs-wrap-off" },
                        ]}
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-ink-muted">Code size</span>
                      <Segmented
                        label="Code size"
                        value={prefs.codeSize}
                        onChange={(v) => updatePrefs({ codeSize: v as CodeSizePref })}
                        options={[
                          { value: "sm", label: "S", testId: "prefs-size-sm" },
                          { value: "md", label: "M", testId: "prefs-size-md" },
                          { value: "lg", label: "L", testId: "prefs-size-lg" },
                        ]}
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-ink-muted">Density</span>
                      <Segmented
                        label="Density"
                        value={prefs.density}
                        onChange={(v) => updatePrefs({ density: v as DensityPref })}
                        options={[
                          { value: "comfortable", label: "Comfy", testId: "prefs-density-comfortable" },
                          { value: "compact", label: "Compact", testId: "prefs-density-compact" },
                        ]}
                      />
                    </div>
                    <div className="flex flex-col gap-2 border-t border-line pt-3">
                      <span className="text-ink-muted">Open in editor</span>
                      <Segmented
                        className="w-full"
                        label="Editor link preset"
                        value={prefs.editor.preset}
                        onChange={(v) => updatePrefs({ editor: { ...prefs.editor, preset: v as EditorPreset } })}
                        options={[
                          { value: "vscode", label: "VS Code", testId: "prefs-editor-vscode" },
                          { value: "jetbrains", label: "JetBrains", testId: "prefs-editor-jetbrains" },
                          { value: "custom", label: "Custom", testId: "prefs-editor-custom" },
                        ]}
                      />
                      {prefs.editor.preset === "custom" ? (
                        <div className="flex flex-col gap-1">
                          <Input
                            data-testid="prefs-editor-template-input"
                            aria-label="Custom editor URL template"
                            value={prefs.editor.customTemplate}
                            onChange={(e) =>
                              updatePrefs({ editor: { ...prefs.editor, customTemplate: e.target.value } })
                            }
                            placeholder="vscode://file{path}:{line}:{column}"
                            className="h-8 w-full rounded-md border border-line-strong bg-surface px-2 font-mono text-[12px] text-ink"
                          />
                          {editorTemplateError ? (
                            <p role="alert" data-testid="prefs-editor-template-error" className="text-[11px] text-danger">
                              {editorTemplateError}
                            </p>
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  </div>
                </div>
              ) : null}
            </div>

            <Tooltip content={dark ? "Use light theme" : "Use dark theme"} side="bottom">
              <Button
                variant="ghost"
                size="icon"
                className="size-8"
                data-testid="theme-toggle"
                aria-label={dark ? "Use light theme" : "Use dark theme"}
                onClick={onToggleTheme}
              >
                {dark ? <Sun className="size-4" /> : <Moon className="size-4" />}
              </Button>
            </Tooltip>

            {caller ? (
              <span
                data-testid="caller-name"
                className="hidden max-w-[120px] truncate text-[12.5px] font-medium text-ink-muted xl:inline"
              >
                {caller.name}
                {caller.teamMode ? <span className="ml-1 font-normal text-ink-subtle">({caller.capability})</span> : null}
              </span>
            ) : null}

            {onSignOut ? (
              <Button variant="ghost" size="sm" data-testid="signout-btn" onClick={onSignOut}>
                Sign out
              </Button>
            ) : null}
          </div>
        </div>

        {/* Dedicated slim local-checkout capture bar when running in local mode */}
        {meta?.mode === "local" && onLocalModeChange ? (
          <div className="border-t border-line bg-surface-inset/60">
            <div className="mx-auto flex w-full max-w-[1480px] flex-wrap items-center justify-between gap-2 px-3 py-1.5 sm:px-5 lg:px-8">
              <div className="flex items-center gap-2" data-testid="local-scope-select">
                <span className="hidden text-[12px] font-medium text-ink-subtle sm:inline">Local capture</span>
                <Segmented
                  label="What to capture"
                  value={localMode}
                  onChange={onLocalModeChange}
                  options={LOCAL_SCOPES.map((sc) => ({ value: sc.key, label: sc.label, testId: `local-scope-${sc.key}` }))}
                />
              </div>
              <div className="flex items-center gap-2">
                {onToggleLocalAutoRefresh ? (
                  <Tooltip content="Watch checkout changes and refresh automatically" side="bottom">
                    <Button
                      size="sm"
                      variant="outline"
                      data-testid="local-auto-refresh-toggle"
                      aria-label={`Auto-refresh ${localAutoRefresh ? "on" : "off"}`}
                      aria-pressed={localAutoRefresh}
                      className={cn("h-7 text-xs", localAutoRefresh && "bg-surface-hover")}
                      onClick={onToggleLocalAutoRefresh}
                    >
                      <RefreshCw className="size-3" />
                      <span>Auto-refresh</span>
                    </Button>
                  </Tooltip>
                ) : null}
                {onRefreshLocal ? (
                  <Button
                    size="sm"
                    disabled={refreshingLocal}
                    onClick={onRefreshLocal}
                    data-testid="local-recapture-btn"
                    aria-label={refreshingLocal ? "Capturing" : "Capture again"}
                    className="h-7 text-xs"
                  >
                    <RefreshCw className={cn("size-3", refreshingLocal && "animate-spin")} />
                    <span>{refreshingLocal ? "Capturing" : "Capture again"}</span>
                  </Button>
                ) : null}
              </div>
            </div>
          </div>
        ) : null}
      </header>

      <main id="main" tabIndex={-1} className="min-w-0 flex-1 overflow-y-auto overflow-x-clip outline-none">
        <div
          className={cn(
            "page-enter mx-auto w-full pb-12 pt-7 max-sm:pb-4 max-sm:pt-5",
            route === "review" ? "max-w-[1480px] px-3 sm:px-5 lg:px-8" : "max-w-[1360px] px-4 sm:px-6 lg:px-8",
          )}
        >
          {children}
        </div>
        <footer className="mx-auto flex w-full max-w-[1360px] flex-wrap items-center justify-between gap-2 px-4 pb-6 pt-2 font-mono text-[10.5px] uppercase tracking-[0.08em] text-ink-subtle sm:px-6 lg:px-8 max-md:hidden">
          <span>
            DiffOtter <span>{meta?.version ?? "-"}</span>
            {meta?.sampleData ? " - Sample data" : ""}
            {meta?.shadowOnly ? " - Shadow mode" : ""}
          </span>
          <button
            type="button"
            onClick={() => setHelpOpen(true)}
            data-testid="open-shortcuts-btn"
            className="cursor-pointer rounded px-2 py-0.5 tracking-[0.08em] text-ink-subtle transition-colors hover:bg-surface-hover hover:text-ink"
          >
            Keyboard shortcuts (?)
          </button>
        </footer>
      </main>

      <div id="dock" className="shrink-0 lg:hidden" />

      {/* Mobile floating dock: 3 destinations, no overflow sheet */}
      {route === "review" ? null : (
        <nav
          aria-label="Primary"
          className="relative z-30 mx-3 mb-[max(0.5rem,env(safe-area-inset-bottom))] grid shrink-0 grid-cols-3 items-center gap-1 rounded-[18px] border border-line-strong bg-surface/95 p-1.5 shadow-[var(--shadow-pop)] backdrop-blur-xl md:hidden"
        >
          {NAV.map((item) => {
            const Icon = item.icon;
            const active = route === item.key;
            const count = item.key === "overview" ? attentionCount : 0;
            return (
              <button
                key={item.key}
                type="button"
                data-testid={`tab-${item.key}`}
                aria-current={active ? "page" : undefined}
                aria-label={count > 0 ? `${item.label}, ${count} need attention` : undefined}
                onClick={() => onNavigate(item.key)}
                className={cn(
                  "relative flex cursor-pointer flex-col items-center gap-0.5 rounded-[13px] py-2 text-[11px] font-medium transition-colors duration-150",
                  active ? "bg-surface-inset text-ink" : "text-ink-subtle",
                )}
              >
                <span className="relative">
                  <Icon className="size-[19px]" />
                  {count > 0 ? (
                    <span className="absolute -right-2.5 -top-1.5 min-w-4 rounded-full bg-amber-brand px-1 text-center font-mono text-[9.5px] font-bold leading-4 text-[#171914] tabular-nums">
                      {count}
                    </span>
                  ) : null}
                </span>
                <span className="font-serif text-[15px] leading-none">{item.shortLabel}</span>
                {active ? (
                  <span aria-hidden="true" className="absolute bottom-0.5 h-[2px] w-5 rounded-full bg-amber-brand" />
                ) : null}
              </button>
            );
          })}
        </nav>
      )}

      <Dialog open={cmdOpen} onOpenChange={setCmdOpen}>
        <DialogContent data-testid="cmd-palette-dialog" className="top-[14vh] translate-y-0 gap-0 p-0">
          <DialogTitle className="sr-only">Jump to</DialogTitle>
          <DialogDescription className="sr-only">
            Type to filter, arrow keys to move, Enter to open.
          </DialogDescription>
          <div className="flex items-center gap-3 border-b border-line px-4 pr-12">
            <Search className="size-4 shrink-0 text-ink-subtle" />
            <input
              value={cmdQuery}
              onChange={(e) => {
                setCmdQuery(e.target.value);
                setCmdIdx(0);
              }}
              onKeyDown={handleCmdKeyDown}
              placeholder="Page, mode, setting, pull request, or repository"
              aria-label="Jump to"
              role="combobox"
              aria-expanded="true"
              aria-controls="cmd-list"
              aria-activedescendant={cmdActions.length > 0 ? `cmd-${safeCmdIdx}` : undefined}
              autoFocus
              className="h-[52px] w-full bg-transparent text-[15px] text-ink outline-none placeholder:text-ink-subtle"
            />
          </div>
          <div id="cmd-list" role="listbox" aria-label="Results" className="max-h-[52vh] overflow-y-auto p-2">
            {cmdActions.length === 0 ? (
              <p className="px-3 py-8 text-center text-sm text-ink-muted">Nothing matches &quot;{cmdQuery}&quot;.</p>
            ) : (
              cmdActions.map((act, idx) => (
                <button
                  key={act.label}
                  id={`cmd-${idx}`}
                  type="button"
                  role="option"
                  tabIndex={-1}
                  aria-selected={idx === safeCmdIdx}
                  ref={idx === safeCmdIdx ? (el) => el?.scrollIntoView({ block: "nearest" }) : undefined}
                  onMouseMove={() => setCmdIdx(idx)}
                  onClick={() => {
                    act.action();
                    setCmdOpen(false);
                    setCmdQuery("");
                    setCmdIdx(0);
                  }}
                  className={cn(
                    "flex w-full cursor-pointer items-center justify-between gap-3 rounded-lg px-3 py-2 text-left text-sm text-ink",
                    idx === safeCmdIdx && "bg-surface-hover",
                  )}
                >
                  <span className="truncate">{act.label}</span>
                  <span className="shrink-0 text-xs text-ink-subtle">{act.hint}</span>
                </button>
              ))
            )}
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={helpOpen} onOpenChange={setHelpOpen}>
        <DialogContent data-testid="shortcuts-dialog">
          <DialogHeader>
            <DialogTitle>Keyboard shortcuts</DialogTitle>
            <DialogDescription>Paused while typing in a field.</DialogDescription>
          </DialogHeader>
          <div className="grid grid-cols-1 gap-x-8 gap-y-5 sm:grid-cols-2">
            {SHORTCUTS.map((group) => (
              <section key={group.title} className="flex flex-col gap-1.5">
                <h3 className="text-[13px] font-semibold text-ink">{group.title}</h3>
                {group.keys.map(([keys, label]) => (
                  <div key={label} className="flex items-center justify-between gap-3 text-[13px] text-ink-muted">
                    <span>{label}</span>
                    <span className="flex gap-1">
                      {keys.split(" ").map((k) => (
                        <kbd key={k} className="kbd-cap">
                          {k}
                        </kbd>
                      ))}
                    </span>
                  </div>
                ))}
              </section>
            ))}
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
