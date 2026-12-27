import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  BarChart3,
  Code2,
  Cog,
  Ellipsis,
  FlaskConical,
  Inbox,
  Keyboard,
  ListChecks,
  Moon,
  Palette,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  RefreshCw,
  Search,
  Server,
  ShieldCheck,
  ShieldAlert,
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
  SheetContent,
} from "@/components/ui/dialog";
import { Input, SelectField } from "@/components/ui/primitives";
import { Segmented } from "@/components/Page";
import { BrandLogo } from "@/components/StatusBadges";
import { validateEditorTemplate, type EditorPreset } from "@/lib/editorLinks";
import { useDisplayPrefs, type CodeSizePref, type DensityPref, type DiffModePref } from "@/lib/prefs";
import { cn, stateLabel } from "@/lib/utils";

export type RouteKey = "inbox" | "queue" | "look" | "desk" | "workbench" | "digest" | "posture" | "installations" | "policy" | "studio" | "pilot" | "setup" | "connect" | "missing";

interface AppShellProps {
  route: RouteKey;
  onNavigate: (route: RouteKey) => void;
  meta: ServerMeta | null;
  caller?: MeResponse | null;
  repositories: Repository[];
  revisions?: PullRequestRevision[];
  onOpenRevision?: (rev: PullRequestRevision) => void;
  activeFiles?: string[];
  onOpenActiveFile?: (path: string) => void;
  selectedRepo: string;
  onSelectRepo: (fullName: string) => void;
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

const NAV: Array<{ key: RouteKey; label: string; icon: React.ComponentType<{ className?: string }> }> = [
  { key: "inbox", label: "Inbox", icon: Inbox },
  { key: "queue", label: "Queue", icon: ListChecks },
  { key: "look", label: "Review look", icon: Palette },
  { key: "workbench", label: "Workbench", icon: Code2 },
  { key: "digest", label: "Digest", icon: BarChart3 },
  { key: "policy", label: "Policy", icon: ShieldCheck },
  { key: "studio", label: "Studio", icon: SlidersHorizontal },
  { key: "posture", label: "Posture", icon: ShieldAlert },
  { key: "installations", label: "Installations", icon: Server },
  { key: "pilot", label: "Pilot lab", icon: FlaskConical },
  { key: "setup", label: "Setup", icon: Cog },
  { key: "connect", label: "Connect", icon: Plug },
];

/** Four pages fit a phone's tab bar. The rest sit behind More. */
const MORE = [
  { key: "digest", label: "Digest", icon: BarChart3, about: "What was reviewed, found and fixed" },
  { key: "policy", label: "Policy", icon: ShieldCheck, about: "Review behavior, analyzers and learned rules" },
  { key: "posture", label: "Posture", icon: ShieldAlert, about: "Security posture, scan coverage and aging findings" },
  { key: "studio", label: "Studio", icon: SlidersHorizontal, about: "Review behavior, scoped overrides, retention and connected tools" },
  { key: "installations", label: "Installations", icon: Server, about: "What DiffOtter may read, and whether it still can" },
  { key: "pilot", label: "Pilot lab", icon: FlaskConical, about: "Compare two review engines on the same patches" },
  { key: "setup", label: "Setup", icon: Cog, about: "Provider, GitHub App, database and publishing without env vars" },
  { key: "connect", label: "Connect", icon: Plug, about: "Scoped agent tokens, client config snippets and last-connected agents" },
] as const;
const TAB = "flex cursor-pointer flex-col items-center gap-0.5 rounded-lg py-1 text-[11px] font-medium";

const RAIL_KEY = "diffotter-rail";

function readRailOpen(): boolean {
  try {
    return localStorage.getItem(RAIL_KEY) === "open";
  } catch {
    return false;
  }
}

const LOCAL_SCOPES: Array<{ key: "working_tree" | "staged" | "base"; label: string }> = [
  { key: "working_tree", label: "Working tree" },
  { key: "staged", label: "Staged" },
  { key: "base", label: "Base" },
];

const SHORTCUTS: Array<{ title: string; keys: Array<[string, string]> }> = [
  { title: "Anywhere", keys: [["/", "Jump to"], ["?", "Show this list"]] },
  { title: "Inbox", keys: [["j k", "Move down or up"], ["Enter", "Open"], ["Space", "Peek"], ["r", "Refresh"]] },
  { title: "Queue", keys: [["j k", "Move down or up"], ["Enter", "Open in Review Desk"]] },
  { title: "Reading a patch", keys: [["] [", "Next or previous file"], ["} {", "Next or previous hunk"], ["g g", "Top of file"], ["G", "Bottom of file"], ["v", "Mark file read"], ["u s", "Unified or split"], ["f", "Focus"]] },
  { title: "Findings", keys: [["t", "Decide one at a time"], ["n p", "Next or previous"], ["a d x", "Draft accept, dismiss or resolve"], ["w", "Why this finding was raised"]] },
];

export function AppShell({
  route,
  onNavigate,
  meta,
  caller,
  repositories,
  revisions = [],
  onOpenRevision,
  activeFiles = [],
  onOpenActiveFile,
  selectedRepo,
  onSelectRepo,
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
  const [moreOpen, setMoreOpen] = useState(false);
  const [prefsOpen, setPrefsOpen] = useState(false);
  const [prefs, updatePrefs, resetPrefs] = useDisplayPrefs();
  const editorTemplateError =
    prefs.editor.preset === "custom" && prefs.editor.customTemplate.trim() !== ""
      ? (validateEditorTemplate(prefs.editor.customTemplate).error ?? null)
      : null;
  const prefsRef = React.useRef<HTMLDivElement>(null);
  const [railOpen, setRailOpen] = useState(readRailOpen);
  const [cmdOpen, setCmdOpen] = useState(false);
  const [helpOpen, setHelpOpen] = useState(false);
  const [cmdQuery, setCmdQuery] = useState("");
  const [cmdIdx, setCmdIdx] = useState(0);
  const canSee = useCallback(
    (key: RouteKey): boolean => {
      if (!caller) return true;
      if (key === "installations" || key === "setup" || key === "connect") return caller.operator && caller.capability === "operate";
      if (key === "workbench") return caller.capability !== "read";
      return true;
    },
    [caller],
  );
  const visibleNav = useMemo(() => NAV.filter((item) => canSee(item.key)), [canSee]);
  const visibleTabs = useMemo(() => visibleNav.slice(0, 4), [visibleNav]);
  const visibleMore = useMemo(() => MORE.filter((item) => canSee(item.key)), [canSee]);

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      const target = e.target as HTMLElement | null;
      const typing = target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT");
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

  function toggleRail() {
    setRailOpen((open) => {
      try {
        localStorage.setItem(RAIL_KEY, open ? "closed" : "open");
      } catch {
        // The choice just lasts for this visit.
      }
      return !open;
    });
  }

  function renderNav(labels: boolean) {
    return (
      <div className={cn("flex h-full flex-col py-3.5", labels ? "px-3" : "items-center")}>
        <button
          type="button"
          onClick={() => {
            onNavigate("inbox");
          }}
          className={cn("mb-4 flex h-9 cursor-pointer items-center", labels && "px-2")}
          aria-label="DiffOtter, go to inbox"
        >
          <BrandLogo dark={dark} compact={!labels} />
        </button>

        <nav className="flex w-full flex-col gap-1" aria-label="Primary">
          {visibleNav.map((item) => {
            const Icon = item.icon;
            const active = route === item.key || (route === "desk" && item.key === "inbox");
            const count = item.key === "inbox" ? attentionCount : 0;
            return (
              <button
                key={item.key}
                type="button"
                data-testid={`nav-${item.key}`}
                aria-current={active ? "page" : undefined}
                aria-label={count > 0 ? `${item.label}, ${count} need you` : item.label}
                onClick={() => onNavigate(item.key)}
                className={cn(
                  "group/nav relative flex h-10 cursor-pointer items-center rounded-[10px] text-sm font-medium transition-colors duration-150",
                  labels ? "w-full gap-3 px-3" : "mx-auto w-10 justify-center",
                  active
                    ? "bg-surface text-ink shadow-[inset_0_0_0_1px_var(--line)]"
                    : "text-ink-subtle hover:bg-surface-hover hover:text-ink",
                )}
              >
                <Icon className="size-[18px] shrink-0" />
                {labels ? (
                  <span className="truncate">{item.label}</span>
                ) : (
                  <span className="pointer-events-none absolute left-12 z-40 whitespace-nowrap rounded-md bg-ink px-2 py-1 text-xs font-medium text-surface opacity-0 transition-opacity duration-100 group-hover/nav:opacity-100 group-focus-visible/nav:opacity-100">
                    {item.label}
                  </span>
                )}
                {count > 0 ? (
                  <span
                    className={cn(
                      "min-w-4 rounded-full bg-amber-brand px-1 text-center text-[11px] font-semibold leading-4 text-[#171914] tabular-nums",
                      labels ? "ml-auto" : "absolute right-0.5 top-0.5",
                    )}
                  >
                    {count}
                  </span>
                ) : null}
              </button>
            );
          })}
        </nav>

        <div className={cn("mt-auto flex flex-col gap-1", !labels && "items-center")}>
          {labels ? (
            <p className="px-3 pb-2 text-xs text-ink-subtle">
              Version <span className="font-mono">{meta?.version ?? "-"}</span>
            </p>
          ) : null}
          <button
            type="button"
            onClick={() => setHelpOpen(true)}
            title="Keyboard shortcuts (?)"
            aria-label="Keyboard shortcuts"
            data-testid="open-shortcuts-btn"
            className={cn(
              "flex h-10 cursor-pointer items-center rounded-[10px] text-sm font-medium text-ink-subtle hover:bg-surface-hover hover:text-ink",
              labels ? "gap-3 px-3" : "w-10 justify-center",
            )}
          >
            <Keyboard className="size-[18px]" />
            {labels ? "Shortcuts" : null}
          </button>
          <button
            type="button"
            data-testid="sidebar-collapse-btn"
            aria-label={labels ? "Collapse sidebar" : "Expand sidebar"}
            aria-expanded={labels}
            title={labels ? "Collapse sidebar" : "Expand sidebar"}
            onClick={toggleRail}
            className={cn(
              "flex h-10 cursor-pointer items-center rounded-[10px] text-sm font-medium text-ink-subtle hover:bg-surface-hover hover:text-ink",
              labels ? "gap-3 px-3" : "w-10 justify-center",
            )}
          >
            {labels ? <PanelLeftClose className="size-[18px]" /> : <PanelLeftOpen className="size-[18px]" />}
            {labels ? "Collapse" : null}
          </button>
        </div>
      </div>
    );
  }

  const cmdActions = useMemo(() => {
    const list = [
      ...visibleNav.map((i) => ({
        label: `Go to ${i.label}`,
        hint: "Page",
        action: () => onNavigate(i.key),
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
      ...(route === "desk" && onOpenActiveFile && activeFiles.length > 0
        ? activeFiles.map((filePath) => ({
            label: filePath.split("/").pop() || filePath,
            hint: filePath.includes("/") ? filePath.slice(0, filePath.lastIndexOf("/")) : "File in snapshot",
            action: () => onOpenActiveFile(filePath),
          }))
        : []),
      ...repositories.map((r) => ({
        label: `Switch to ${r.fullName}`,
        hint: "Repository",
        action: () => {
          onSelectRepo(r.fullName);
          onNavigate("inbox");
        },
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
  }, [activeFiles, cmdQuery, dark, onNavigate, onOpenActiveFile, onOpenRevision, onSelectRepo, onToggleTheme, prefs.density, prefs.diffMode, prefs.wrapLines, repositories, revisions, route, updatePrefs, visibleNav]);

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

  const openPalette = () => {
    setCmdIdx(0);
    setCmdOpen(true);
  };

  return (
    <div className="flex h-dvh overflow-hidden bg-canvas text-ink">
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

      <aside className={cn("hidden h-full shrink-0 border-r border-line md:block", railOpen ? "w-56" : "relative z-40 w-[60px]")}>
        {renderNav(railOpen)}
      </aside>

      <div className="flex h-full min-w-0 flex-1 flex-col">
        <header
          className={cn(
            // On a phone the desk brings its own header.
            route === "desk" && meta?.mode !== "local" && "max-md:hidden",
            "flex h-[52px] shrink-0 items-center justify-between gap-3 border-b border-line px-3 sm:px-6",
          )}
        >
          <div className="flex min-w-0 items-center gap-2">
            <button type="button" aria-label="DiffOtter, go to inbox" className="cursor-pointer md:hidden" onClick={() => onNavigate("inbox")}>
              <BrandLogo dark={dark} compact />
            </button>

            <SelectField
              aria-label="Repository"
              data-testid="repo-switcher"
              wrapperClassName="max-w-[190px] sm:max-w-[280px]"
              value={selectedRepo}
              onChange={(e) => {
                onSelectRepo(e.target.value);
                if (route !== "inbox") onNavigate("inbox");
              }}
              className="truncate border-transparent bg-transparent font-medium"
            >
              {repositories.length === 0 && meta?.mode !== "demo" ? (
                <option value="" disabled>No repositories</option>
              ) : null}
              {repositories.map((r) => (
                <option key={r.id} value={r.fullName}>
                  {r.fullName}
                </option>
              ))}
              {meta?.mode === "demo" ? (
                <option value="restricted/secret-core">restricted/secret-core (403 test)</option>
              ) : null}
            </SelectField>

            {meta?.mode === "demo" ? (
              <SelectField
                aria-label="Workspace"
                data-testid="workspace-switcher"
                wrapperClassName="hidden sm:inline-flex"
                value={workspace}
                onChange={(e) => onWorkspaceChange(e.target.value)}
                className="border-transparent bg-transparent text-ink-subtle"
              >
                <option value={meta.workspace}>{meta.workspace} workspace</option>
                <option value="other-ws">other-ws workspace</option>
              </SelectField>
            ) : null}
          </div>

          <div className="flex shrink-0 items-center gap-2">
            {meta?.mode === "local" && onLocalModeChange ? (
              <div className="hidden sm:block" data-testid="local-scope-select">
                <Segmented
                  label="What to capture"
                  value={localMode}
                  onChange={onLocalModeChange}
                  options={LOCAL_SCOPES.map((sc) => ({ value: sc.key, label: sc.label, testId: `local-scope-${sc.key}` }))}
                />
              </div>
            ) : null}
            {meta?.mode === "local" && onToggleLocalAutoRefresh ? (
              <Button
                size="sm"
                variant="outline"
                data-testid="local-auto-refresh-toggle"
                aria-label={`Auto-refresh ${localAutoRefresh ? "on" : "off"}`}
                aria-pressed={localAutoRefresh}
                className={cn(localAutoRefresh && "bg-surface-hover")}
                onClick={onToggleLocalAutoRefresh}
                title="Watch checkout changes and refresh automatically"
              >
                <RefreshCw className="size-3.5" />
                <span className="hidden md:inline">Auto-refresh</span>
              </Button>
            ) : null}
            {meta?.mode === "local" && onRefreshLocal ? (
              <Button
                size="sm"
                disabled={refreshingLocal}
                onClick={onRefreshLocal}
                data-testid="local-recapture-btn"
                aria-label={refreshingLocal ? "Capturing" : "Capture again"}
              >
                <RefreshCw className={cn("size-3.5", refreshingLocal && "animate-spin")} />
                <span className="hidden sm:inline">{refreshingLocal ? "Capturing" : "Capture again"}</span>
              </Button>
            ) : null}
            {meta && meta.mode !== "local" ? (
              <span className="hidden text-[13px] text-ink-subtle lg:inline">
                {meta.sampleData ? "Sample data. " : ""}
                {meta.shadowOnly ? "Shadow mode, nothing is posted to GitHub." : ""}
              </span>
            ) : null}

            <button
              type="button"
              onClick={openPalette}
              data-testid="cmd-palette-btn"
              aria-label="Jump to a page, pull request or repository"
              className="inline-flex h-8 cursor-pointer items-center gap-2 rounded-lg px-2 text-[13px] text-ink-subtle hover:bg-surface-hover hover:text-ink lg:w-44 lg:border lg:border-line-strong lg:bg-surface lg:px-2.5"
            >
              <Search className="size-4 shrink-0" />
              <span className="hidden flex-1 text-left lg:inline">Jump to</span>
              <kbd className="hidden font-mono text-[11px] lg:inline">/</kbd>
            </button>

            <div className="relative" ref={prefsRef}>
              <Button
                variant="ghost"
                size="icon"
                className={cn("size-8", prefsOpen && "bg-surface-hover text-ink")}
                data-testid="display-prefs-btn"
                aria-label="Display preferences"
                aria-expanded={prefsOpen}
                aria-controls="display-prefs-popover"
                title="Display preferences"
                onClick={() => setPrefsOpen((o) => !o)}
              >
                <SlidersHorizontal className="size-4" />
              </Button>
              {prefsOpen ? (
                <div
                  id="display-prefs-popover"
                  role="dialog"
                  aria-label="Display preferences"
                  data-testid="display-prefs-popover"
                  style={{ boxShadow: "var(--shadow-pop)" }}
                  className="absolute right-0 top-10 z-50 w-72 max-w-[calc(100vw-2rem)] rounded-[14px] border border-line-strong bg-surface p-4 text-[13px]"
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
                          <p className="text-[11px] leading-snug text-ink-subtle">
                            Placeholders: {"{path}"} absolute file path, {"{relPath}"} repository-relative path,{" "}
                            {"{root}"} checkout root, {"{line}"} and {"{column}"}. Schemes: vscode, jetbrains, http,
                            https. Invalid templates fall back to VS Code links.
                          </p>
                          {editorTemplateError ? (
                            <p
                              role="alert"
                              data-testid="prefs-editor-template-error"
                              className="text-[11px] leading-snug text-danger"
                            >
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

            <Button
              variant="ghost"
              size="icon"
              className="size-8"
              data-testid="theme-toggle"
              aria-label={dark ? "Use light theme" : "Use dark theme"}
              title={dark ? "Use light theme" : "Use dark theme"}
              onClick={onToggleTheme}
            >
              {dark ? <Sun className="size-4" /> : <Moon className="size-4" />}
            </Button>
            {caller ? (
              <span
                data-testid="caller-name"
                title={caller.teamMode ? `Verified ${caller.capability} principal` : "Operator"}
                className="hidden max-w-[140px] truncate text-[13px] font-medium text-ink-muted sm:inline"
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
        </header>

        <main id="main" tabIndex={-1} className="min-w-0 flex-1 overflow-y-auto overflow-x-clip outline-none">
          <div className={cn("mx-auto w-full px-4 pb-10 pt-5 max-sm:pt-3 sm:px-6", route === "desk" ? "max-w-[1760px]" : "max-w-[1320px]")}>
            {children}
          </div>
        </main>

        {/* The desk puts its own controls here. Everywhere else a phone gets tabs. */}
        <div id="dock" className="shrink-0 lg:hidden" />
        {route === "desk" ? null : (
          <nav
            aria-label="Primary"
            className="grid shrink-0 grid-cols-5 border-t border-line bg-surface px-1 pb-[max(0.25rem,env(safe-area-inset-bottom))] pt-1 md:hidden"
          >
            {visibleTabs.map((item) => {
              const Icon = item.icon;
              const active = route === item.key;
              const count = item.key === "inbox" ? attentionCount : 0;
              return (
                <button
                  key={item.key}
                  type="button"
                  data-testid={`tab-${item.key}`}
                  aria-current={active ? "page" : undefined}
                  aria-label={count > 0 ? `${item.label}, ${count} need you` : undefined}
                  onClick={() => onNavigate(item.key)}
                  className={cn(TAB, active ? "text-ink" : "text-ink-subtle")}
                >
                  <span className={cn("relative rounded-full px-3.5 py-1 transition-colors duration-150", active && "bg-surface-hover")}>
                    <Icon className="size-5" />
                    {count > 0 ? (
                      <span className="absolute -top-0.5 right-1 min-w-4 rounded-full bg-amber-brand px-1 text-center text-[11px] font-semibold leading-4 text-[#171914] tabular-nums">
                        {count}
                      </span>
                    ) : null}
                  </span>
                  {item.label}
                </button>
              );
            })}
            <button
              type="button"
              data-testid="tab-more"
              onClick={() => setMoreOpen(true)}
              className={cn(TAB, visibleMore.some((m) => m.key === route) ? "text-ink" : "text-ink-subtle")}
            >
              <span className={cn("rounded-full px-3.5 py-1", visibleMore.some((m) => m.key === route) && "bg-surface-hover")}>
                <Ellipsis className="size-5" />
              </span>
              More
            </button>
          </nav>
        )}
      </div>

      <Dialog open={moreOpen} onOpenChange={setMoreOpen}>
        <SheetContent className="gap-4" data-testid="more-sheet">
          <DialogHeader className="pb-0 pt-2">
            <DialogTitle>More</DialogTitle>
            <DialogDescription className="sr-only">Other pages and settings</DialogDescription>
          </DialogHeader>
          <ul className="flex flex-col">
            {visibleMore.map((item) => {
              const Icon = item.icon;
              return (
                <li key={item.key}>
                  <button
                    type="button"
                    aria-current={route === item.key ? "page" : undefined}
                    onClick={() => {
                      onNavigate(item.key);
                      setMoreOpen(false);
                    }}
                    className="flex w-full cursor-pointer items-center gap-3.5 rounded-xl px-2 py-3 text-left active:bg-surface-hover"
                  >
                    <Icon className="size-5 shrink-0 text-ink-subtle" />
                    <span>
                      <span className="block text-[15px] font-semibold text-ink">{item.label}</span>
                      <span className="block text-[13px] text-ink-muted">{item.about}</span>
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
          {meta?.mode === "demo" ? (
            <label className="flex items-center justify-between gap-4 border-t border-line pt-4 text-sm text-ink">
              Workspace
              <SelectField
                value={workspace}
                onChange={(e) => {
                  onWorkspaceChange(e.target.value);
                  setMoreOpen(false);
                }}
              >
                <option value={meta.workspace}>{meta.workspace}</option>
                <option value="other-ws">other-ws</option>
              </SelectField>
            </label>
          ) : null}
          {meta?.mode === "local" && onLocalModeChange ? (
            <div className="flex flex-col gap-2 border-t border-line pt-4 text-sm text-ink">
              What to capture
              <Segmented
                className="flex"
                label="What to capture"
                value={localMode}
                onChange={(m) => {
                  onLocalModeChange(m);
                  setMoreOpen(false);
                }}
                options={LOCAL_SCOPES.map((sc) => ({ value: sc.key, label: sc.label }))}
              />
              {onToggleLocalAutoRefresh ? (
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="local-auto-refresh-toggle-mobile"
                  aria-pressed={localAutoRefresh}
                  className={cn("min-h-10 w-full", localAutoRefresh && "bg-surface-hover")}
                  onClick={onToggleLocalAutoRefresh}
                >
                  <RefreshCw className="size-3.5" />
                  Auto-refresh {localAutoRefresh ? "on" : "off"}
                </Button>
              ) : null}
            </div>
          ) : null}
          <p className="text-[13px] text-ink-subtle">
            {meta?.sampleData ? "Sample data. " : ""}
            {meta?.shadowOnly ? "Shadow mode, nothing is posted to GitHub. " : ""}
            Version <span className="font-mono text-xs">{meta?.version ?? "-"}</span>
          </p>
        </SheetContent>
      </Dialog>

      {/* No animation here: it opens from the keyboard, many times a day. */}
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
              placeholder="Page, pull request number or repository"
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

      {/* Keyboard Shortcuts Dialog */}
      <Dialog open={helpOpen} onOpenChange={setHelpOpen}>
        <DialogContent data-testid="shortcuts-dialog">
          <DialogHeader>
            <DialogTitle>Keyboard shortcuts</DialogTitle>
            <DialogDescription>They pause while you are typing in a field.</DialogDescription>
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
