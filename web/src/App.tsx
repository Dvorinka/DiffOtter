import React, { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import {
  api,
  ApiProblemError,
  getStoredToken,
  setStoredToken,
  type Installation,
  type MeResponse,
  type OverviewPayload,
  type PullRequestRevision,
  type Repository,
  type ServerMeta,
} from "@/api/client";
import { AppShell, type RouteKey } from "@/components/AppShell";
import { EmptyState } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/primitives";
import { OverviewPage } from "@/pages/OverviewPage";
import type { StatsTabKey } from "@/pages/StatsPage";
import type { SettingsSectionKey } from "@/pages/SettingsPage";
import { cn } from "@/lib/utils";
import { useEventStream } from "@/lib/useEventStream";
import { laneOf } from "@/lib/verdict";

const loadReviewDeskPage = () => import("@/pages/ReviewDeskPage").then((m) => ({ default: m.ReviewDeskPage }));
const ReviewDeskPage = lazy(loadReviewDeskPage);
const LandingPage = lazy(() => import("@/pages/LandingPage").then((m) => ({ default: m.LandingPage })));
const StatsPage = lazy(() => import("@/pages/StatsPage").then((m) => ({ default: m.StatsPage })));
const SettingsPage = lazy(() => import("@/pages/SettingsPage").then((m) => ({ default: m.SettingsPage })));
const WorktreesPage = lazy(() => import("@/pages/WorktreesPage").then((m) => ({ default: m.WorktreesPage })));

let reviewDeskPrefetched = false;
function prefetchReviewDesk() {
  if (reviewDeskPrefetched) return;
  reviewDeskPrefetched = true;
  void loadReviewDeskPage();
}

export interface DeskTarget {
  file?: string;
  finding?: string;
}

interface ParsedHash {
  route: RouteKey;
  snapshotId?: string;
  target?: DeskTarget;
  project: string;
  statsTab: StatsTabKey;
  settingsSection: SettingsSectionKey;
  providersSubTab: "providers" | "routing" | "budget";
  integrationsTab: "issues" | "mcp";
  actTab: "queue" | "patch";
  forceWorkMode?: "overview" | "triage";
  redirectTo?: string;
}

function isSettingsSection(s: string): s is SettingsSectionKey {
  return (
    s === "providers" ||
    s === "repositories" ||
    s === "integrations" ||
    s === "review" ||
    s === "approval" ||
    s === "look" ||
    s === "server"
  );
}

function isStatsTab(s: string): s is StatsTabKey {
  return (
    s === "summary" ||
    s === "delivered" ||
    s === "productivity" ||
    s === "hotspots" ||
    s === "debt" ||
    s === "spend" ||
    s === "security"
  );
}

function parseHash(): ParsedHash {
  const [raw = "", query] = window.location.hash.replace(/^#\/?/, "").split("?");
  const params = new URLSearchParams(query);
  const project = params.get("project") ?? "";
  const qSuffix = project ? `?project=${encodeURIComponent(project)}` : "";
  const base: ParsedHash = {
    route: "overview",
    project,
    statsTab: "summary",
    settingsSection: "providers",
    providersSubTab: "providers",
    integrationsTab: "issues",
    actTab: "queue",
  };

  if (!raw || raw === "overview") return base;
  if (raw === "worktrees" || raw === "worktree") return { ...base, route: "worktrees" };
  if (raw === "inbox") return { ...base, redirectTo: `#/overview${qSuffix}` };
  if (raw === "reviews" || raw === "queue" || raw === "pilot") {
    return { ...base, forceWorkMode: "triage", actTab: "queue", redirectTo: `#/overview${qSuffix}` };
  }
  if (raw === "workbench") {
    return { ...base, forceWorkMode: "triage", actTab: "patch", redirectTo: `#/overview${qSuffix}` };
  }
  if (raw.startsWith("review/") || raw.startsWith("desk/")) {
    const prefix = raw.startsWith("review/") ? "review/" : "desk/";
    const sid = decodeURIComponent(raw.slice(prefix.length));
    const target = { file: params.get("file") ?? undefined, finding: params.get("finding") ?? undefined };
    if (sid) {
      return {
        ...base,
        route: "review",
        snapshotId: sid,
        target,
        redirectTo: raw.startsWith("desk/") ? `#/review/${encodeURIComponent(sid)}${query ? `?${query}` : ""}` : undefined,
      };
    }
    return { ...base, redirectTo: `#/overview${qSuffix}` };
  }
  if (raw === "stats") return { ...base, route: "stats", statsTab: "summary" };
  if (raw.startsWith("stats/")) {
    const st = raw.slice("stats/".length);
    if (st === "rules") {
      return { ...base, route: "stats", statsTab: "summary", redirectTo: `#/stats${qSuffix}` };
    }
    return { ...base, route: "stats", statsTab: isStatsTab(st) ? st : "summary" };
  }
  if (raw === "quality") return { ...base, route: "stats", statsTab: "summary", redirectTo: `#/stats${qSuffix}` };
  if (raw === "digest") return { ...base, route: "stats", statsTab: "security", redirectTo: `#/stats/security${qSuffix}` };
  if (raw === "posture") return { ...base, route: "stats", statsTab: "security", redirectTo: `#/stats/security${qSuffix}` };
  if (raw === "usage") return { ...base, route: "stats", statsTab: "spend", redirectTo: `#/stats/spend${qSuffix}` };
  if (raw === "look") return { ...base, route: "settings", settingsSection: "look", redirectTo: `#/settings/look${qSuffix}` };
  if (raw === "settings") return { ...base, route: "settings", settingsSection: "providers" };
  if (raw.startsWith("settings/")) {
    const sec = raw.slice("settings/".length);
    if (sec === "budget") {
      return { ...base, route: "settings", settingsSection: "providers", providersSubTab: "budget", redirectTo: `#/settings/providers${qSuffix}` };
    }
    if (sec === "connections" || sec === "projects") {
      return { ...base, route: "settings", settingsSection: "repositories", redirectTo: `#/settings/repositories${qSuffix}` };
    }
    if (sec === "agents") {
      return { ...base, route: "settings", settingsSection: "integrations", integrationsTab: "mcp", redirectTo: `#/settings/integrations${qSuffix}` };
    }
    return { ...base, route: "settings", settingsSection: isSettingsSection(sec) ? sec : "providers" };
  }
  switch (raw) {
    case "setup":
      return { ...base, route: "settings", settingsSection: "providers", redirectTo: `#/settings/providers${qSuffix}` };
    case "policy":
    case "studio":
      return { ...base, route: "settings", settingsSection: "review", redirectTo: `#/settings/review${qSuffix}` };
    case "installations":
      return { ...base, route: "settings", settingsSection: "repositories", redirectTo: `#/settings/repositories${qSuffix}` };
    case "connect":
      return { ...base, route: "settings", settingsSection: "integrations", integrationsTab: "mcp", redirectTo: `#/settings/integrations${qSuffix}` };
    default:
      return { ...base, route: "missing" };
  }
}

function buildHash(
  route: RouteKey,
  snapshotId: string | undefined,
  target: DeskTarget | undefined,
  project: string,
  statsTab: StatsTabKey,
  settingsSection: SettingsSectionKey,
): string {
  const params = new URLSearchParams();
  if (route === "review" && target) {
    if (target.file) params.set("file", target.file);
    if (target.finding) params.set("finding", target.finding);
  }
  if (project) params.set("project", project);
  const query = params.toString();
  if (route === "review" && snapshotId) return `#/review/${encodeURIComponent(snapshotId)}${query ? `?${query}` : ""}`;
  if (route === "stats") return statsTab === "summary" ? `#/stats${query ? `?${query}` : ""}` : `#/stats/${statsTab}${query ? `?${query}` : ""}`;
  if (route === "settings") return `#/settings/${settingsSection}${query ? `?${query}` : ""}`;
  return `#/${route}${query ? `?${query}` : ""}`;
}

function readInitialTheme(): boolean {
  try {
    const saved = localStorage.getItem("diffotter-theme");
    if (saved === "dark") return true;
    if (saved === "light") return false;
  } catch {
    // ignore storage errors
  }
  return document.documentElement.classList.contains("dark");
}

function readInitialWorkMode(forced?: "overview" | "triage"): "overview" | "triage" {
  if (forced) return forced;
  try {
    const saved = localStorage.getItem("diffotter-work-mode");
    if (saved === "overview" || saved === "triage") return saved;
  } catch {
    // ignore storage errors
  }
  return "overview";
}

function PageFallback(): React.ReactElement {
  return (
    <div className="flex flex-col gap-4">
      <Skeleton className="h-12 w-64" />
      <Skeleton className="h-64 w-full" />
    </div>
  );
}

export function App(): React.ReactElement {
  const initialHash = parseHash();
  const [dark, setDark] = useState<boolean>(readInitialTheme);
  const [route, setRoute] = useState<RouteKey>(initialHash.route);
  const [statsTab, setStatsTab] = useState<StatsTabKey>(initialHash.statsTab);
  const [settingsSection, setSettingsSection] = useState<SettingsSectionKey>(initialHash.settingsSection);
  const [providersSubTab, setProvidersSubTab] = useState<"providers" | "routing" | "budget">(initialHash.providersSubTab);
  const [integrationsTab, setIntegrationsTab] = useState<"issues" | "mcp">(initialHash.integrationsTab);
  const [actTab, setActTab] = useState<"queue" | "patch">(initialHash.actTab);
  const [meta, setMeta] = useState<ServerMeta | null>(null);
  const [me, setMe] = useState<MeResponse | null>(null);
  const [workspace, setWorkspace] = useState<string>("");
  const [workMode, setWorkMode] = useState<"overview" | "triage">(() => readInitialWorkMode(initialHash.forceWorkMode));
  const [localMode, setLocalMode] = useState<"working_tree" | "staged" | "base">("working_tree");
  const [installations, setInstallations] = useState<Installation[]>([]);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  const [allRepositories, setAllRepositories] = useState<Repository[]>([]);
  const [overview, setOverview] = useState<OverviewPayload | null>(null);
  const [overviewLoading, setOverviewLoading] = useState<boolean>(true);
  const [overviewError, setOverviewError] = useState<string>("");
  const [selectedRepo, setSelectedRepo] = useState<string>("");
  const [projectFilter, setProjectFilter] = useState<string>(initialHash.project);
  const [revisions, setRevisions] = useState<PullRequestRevision[]>([]);
  const [selectedSnapshotId, setSelectedSnapshotId] = useState<string>(initialHash.snapshotId ?? "");
  const [deskTarget, setDeskTarget] = useState<DeskTarget | undefined>(initialHash.target);
  const [activeFiles, setActiveFiles] = useState<string[]>([]);
  const [refreshingLocal, setRefreshingLocal] = useState<boolean>(false);
  const [localAutoRefresh, setLocalAutoRefresh] = useState<boolean>(() => {
    try {
      return localStorage.getItem("diffotter-local-auto-refresh") === "1";
    } catch {
      return false;
    }
  });
  const [toast, setToast] = useState<{ msg: string; kind: "ok" | "error" } | null>(null);
  const [needsAuth, setNeedsAuth] = useState<boolean>(false);
  const [tokenInput, setTokenInput] = useState<string>("");
  const [authError, setAuthError] = useState<string>("");
  const [authBusy, setAuthBusy] = useState<boolean>(false);
  const [hasToken, setHasToken] = useState<boolean>(() => Boolean(getStoredToken()));

  // Apply legacy hash redirect once on mount.
  useEffect(() => {
    if (initialHash.redirectTo && window.location.hash !== initialHash.redirectTo) {
      window.history.replaceState(null, "", initialHash.redirectTo);
    }
  }, []);

  const goTo = useCallback(
    (
      nextRoute: RouteKey,
      snapshotId?: string,
      target?: DeskTarget,
      project?: string,
      nextSection?: SettingsSectionKey,
      nextStatsTab?: StatsTabKey,
    ) => {
      const effSection = nextSection ?? settingsSection;
      const effStatsTab = nextStatsTab ?? statsTab;
      setRoute(nextRoute);
      if (nextSection) setSettingsSection(nextSection);
      if (nextStatsTab) setStatsTab(nextStatsTab);
      setDeskTarget(target);
      if (nextRoute !== "review") setActiveFiles([]);
      if (snapshotId !== undefined) setSelectedSnapshotId(snapshotId);
      const effectiveSnapshot = nextRoute === "review" ? snapshotId || selectedSnapshotId : undefined;
      const effectiveProject = project ?? projectFilter;
      const targetHash = buildHash(nextRoute, effectiveSnapshot, target, effectiveProject, effStatsTab, effSection);
      if (window.location.hash !== targetHash) {
        window.location.hash = targetHash;
      }
    },
    [projectFilter, selectedSnapshotId, settingsSection, statsTab],
  );

  const notify = useCallback((msg: string, kind: "ok" | "error" = "ok") => {
    setToast({ msg, kind });
    setTimeout(() => setToast((cur) => (cur?.msg === msg ? null : cur)), 3600);
  }, []);

  const capability = me?.capability ?? "operate";
  const canReview = capability !== "read";
  const canOperate = Boolean(me ? me.operator : true) && capability === "operate";

  const changeWorkMode = useCallback(
    (next: "overview" | "triage", silent = false) => {
      setWorkMode(next);
      try {
        localStorage.setItem("diffotter-work-mode", next);
      } catch {
        // ignore storage errors
      }
      if (canOperate) {
        void api.patchRuntimeSettings({ workMode: next }).catch(() => {});
      }
      if (!silent) {
        notify(
          next === "overview"
            ? "Switched to Watch mode (calm read-only overview)."
            : "Switched to Act mode (manual triage and patch desk).",
          "ok",
        );
      }
    },
    [canOperate, notify],
  );

  const navigate = useCallback(
    (
      nextRoute: RouteKey,
      opts?: {
        settingsSection?: string;
        statsTab?: StatsTabKey;
        actTab?: "queue" | "patch";
        workMode?: "overview" | "triage";
        providersSubTab?: "providers" | "routing" | "budget";
        integrationsTab?: "issues" | "mcp";
      },
    ) => {
      if (opts?.workMode) changeWorkMode(opts.workMode, true);
      if (opts?.actTab) setActTab(opts.actTab);
      if (opts?.providersSubTab) setProvidersSubTab(opts.providersSubTab);
      if (opts?.integrationsTab) setIntegrationsTab(opts.integrationsTab);
      const sec = opts?.settingsSection && isSettingsSection(opts.settingsSection) ? opts.settingsSection : undefined;
      goTo(nextRoute, undefined, undefined, projectFilter, sec, opts?.statsTab);
    },
    [changeWorkMode, goTo, projectFilter],
  );

  const changeProjectFilter = useCallback(
    (nextProject: string) => {
      setProjectFilter(nextProject);
      goTo(route, route === "review" ? selectedSnapshotId : undefined, route === "review" ? deskTarget : undefined, nextProject);
    },
    [deskTarget, goTo, route, selectedSnapshotId],
  );

  useEffect(() => {
    function onHashChange() {
      const parsed = parseHash();
      if (parsed.redirectTo && window.location.hash !== parsed.redirectTo) {
        window.history.replaceState(null, "", parsed.redirectTo);
      }
      setRoute(parsed.route);
      setProjectFilter(parsed.project);
      setStatsTab(parsed.statsTab);
      setSettingsSection(parsed.settingsSection);
      setProvidersSubTab(parsed.providersSubTab);
      setIntegrationsTab(parsed.integrationsTab);
      setActTab(parsed.actTab);
      if (parsed.forceWorkMode) {
        setWorkMode(parsed.forceWorkMode);
      }
      if (parsed.snapshotId) {
        setSelectedSnapshotId(parsed.snapshotId);
        setDeskTarget(parsed.target);
      }
    }
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
    try {
      localStorage.setItem("diffotter-theme", dark ? "dark" : "light");
    } catch {
      // ignore storage errors
    }
  }, [dark]);

  const lastOverviewKeyRef = useRef<string>("");
  const bootedRef = useRef<boolean>(false);

  const refreshOverview = useCallback(
    async (ws = workspace, proj = projectFilter) => {
      lastOverviewKeyRef.current = `${ws}|${proj}`;
      setOverviewLoading(true);
      setOverviewError("");
      try {
        const ov = await api.getOverview({ workspace: ws || undefined, project: proj || undefined });
        setOverview(ov);
      } catch (err) {
        setOverviewError(err instanceof ApiProblemError ? err.detail : err instanceof Error ? err.message : "Failed to load overview");
      } finally {
        setOverviewLoading(false);
      }
    },
    [workspace, projectFilter],
  );

  const loadAuxLists = useCallback(async (ws: string, caller: MeResponse | null) => {
    try {
      const includeInstallations = !caller || !caller.teamMode || caller.operator;
      const [instRes, repoRes, allRepoRes] = await Promise.all([
        includeInstallations ? api.listInstallations(ws) : Promise.resolve({ installations: [] as Installation[], count: 0 }),
        api.listRepositories(ws),
        api.listRepositories(ws, { includeInactive: true }),
      ]);
      setInstallations(instRes.installations);
      setRepositories(repoRes.repositories);
      setAllRepositories(allRepoRes.repositories);
      setSelectedRepo((prev) => {
        if (prev && repoRes.repositories.some((r) => r.fullName === prev)) return prev;
        return repoRes.repositories[0]?.fullName ?? "";
      });
      if (!initialHash.forceWorkMode && (caller?.operator || !caller?.teamMode)) {
        void api.getRuntimeSettings().then((rt) => {
          const wm = rt.fields.find((f) => f.key === "workMode")?.value;
          const hasLocal = (() => {
            try {
              return Boolean(localStorage.getItem("diffotter-work-mode"));
            } catch {
              return false;
            }
          })();
          if (!hasLocal && (wm === "overview" || wm === "triage")) setWorkMode(wm);
        }).catch(() => {});
      }
    } catch {
      // Handled by boot/auth listeners.
    }
  }, [initialHash.forceWorkMode]);

  // Single startup boot call (R50-16)
  useEffect(() => {
    let active = true;
    async function startup() {
      try {
        const m = await api.meta();
        if (!active) return;
        setMeta(m);
        setWorkspace(m.workspace);
        if (m.localMode === "working_tree" || m.localMode === "staged" || m.localMode === "base") {
          setLocalMode(m.localMode);
        }
        if (m.authRequired && !getStoredToken() && !m.oidcEnabled) {
          setNeedsAuth(true);
          setOverviewLoading(false);
          return;
        }
        const [boot, caller] = await Promise.all([api.boot(), api.me()]);
        if (!active) return;
        setMe(caller);
        setNeedsAuth(false);
        if (boot.overview && !initialHash.project) {
          lastOverviewKeyRef.current = `${m.workspace}|${initialHash.project}`;
          setOverview(boot.overview);
          setOverviewLoading(false);
        } else {
          await refreshOverview(m.workspace, initialHash.project);
        }
        bootedRef.current = true;
        await loadAuxLists(m.workspace, caller);
      } catch (err) {
        if (!active) return;
        if (err instanceof ApiProblemError && err.status === 401) {
          setNeedsAuth(true);
          setOverviewLoading(false);
          return;
        }
        setOverviewError(err instanceof Error ? err.message : "Failed to connect to DiffOtter API");
        setOverviewLoading(false);
      }
    }
    void startup();
    return () => {
      active = false;
    };
  }, []);

  // Refresh overview whenever project filter changes after initial boot.
  useEffect(() => {
    if (!bootedRef.current || !meta || needsAuth) return;
    if (lastOverviewKeyRef.current === `${workspace}|${projectFilter}`) return;
    void refreshOverview(workspace, projectFilter);
  }, [projectFilter, workspace, meta, needsAuth, refreshOverview]);

  const loadRevisions = useCallback(async (repoFullName: string, ws: string) => {
    if (!repoFullName) return;
    const [owner, repo] = repoFullName.split("/");
    if (!owner || !repo) return;
    try {
      const res = await api.listPullRevisions(owner, repo, { workspace: ws });
      setRevisions(res.revisions);
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    if (!meta || needsAuth || !selectedRepo) return;
    void loadRevisions(selectedRepo, workspace);
  }, [meta, needsAuth, selectedRepo, workspace, loadRevisions]);

  useEventStream({
    workspace,
    active: route === "overview" && meta?.mode === "local" && localAutoRefresh && !needsAuth,
    watch: route === "overview" && meta?.mode === "local" && localAutoRefresh && !needsAuth,
    onEvent: (event) => {
      if (event.type === "local.checkout.changed" || event.type === "snapshot.captured") {
        void refreshOverview(workspace, projectFilter);
        if (selectedRepo) void loadRevisions(selectedRepo, workspace);
      }
    },
    onFallback: () => {
      void refreshOverview(workspace, projectFilter);
    },
  });

  useEffect(() => {
    function onUnauthorized() {
      const hadToken = Boolean(getStoredToken());
      setStoredToken("");
      setHasToken(false);
      setMe(null);
      setRepositories([]);
      setAllRepositories([]);
      setInstallations([]);
      setRevisions([]);
      setNeedsAuth(true);
      setOverviewLoading(false);
      if (hadToken) setAuthError("Session expired or access revoked. Sign in again.");
    }
    window.addEventListener("diffotter:unauthorized", onUnauthorized);
    return () => window.removeEventListener("diffotter:unauthorized", onUnauthorized);
  }, []);

  async function handleSignIn(e: React.FormEvent) {
    e.preventDefault();
    const candidate = tokenInput.trim();
    if (!candidate) {
      setAuthError("Enter the API bearer token.");
      return;
    }
    setAuthBusy(true);
    setStoredToken(candidate);
    setHasToken(true);
    setAuthError("");
    try {
      const [caller, boot] = await Promise.all([api.me(), api.boot()]);
      setMe(caller);
      setNeedsAuth(false);
      setTokenInput("");
      if (boot.overview) setOverview(boot.overview);
      setOverviewLoading(false);
      bootedRef.current = true;
      await loadAuxLists(workspace, caller);
    } catch (err) {
      setStoredToken("");
      setHasToken(false);
      setMe(null);
      setAuthError(
        err instanceof ApiProblemError && err.status === 401
          ? "Token rejected by server. Check your bearer token."
          : err instanceof Error ? err.message : "Could not connect.",
      );
    } finally {
      setAuthBusy(false);
    }
  }

  async function handleSignOut() {
    if (meta?.oidcEnabled) {
      try {
        await api.oidcLogout();
      } catch {
        // ignore
      }
    }
    setStoredToken("");
    setHasToken(false);
    setMe(null);
    setRepositories([]);
    setAllRepositories([]);
    setInstallations([]);
    setRevisions([]);
    setNeedsAuth(true);
  }

  const refreshSeqRef = useRef(0);
  async function handleRefreshLocal(nextMode?: "working_tree" | "staged" | "base") {
    const modeToUse = nextMode ?? localMode;
    const seq = ++refreshSeqRef.current;
    setRefreshingLocal(true);
    try {
      const res = await api.refreshLocal({
        mode: modeToUse,
        baseRef: modeToUse === "base" ? meta?.localBaseRef || "main" : undefined,
      });
      if (seq !== refreshSeqRef.current) return;
      setLocalMode(modeToUse);
      await Promise.all([loadRevisions(selectedRepo, workspace), refreshOverview(workspace, projectFilter)]);
      goTo("review", res.snapshotId);
      notify(`Captured ${modeToUse.replace("_", " ")} (${res.snapshotId})`, "ok");
    } catch (err) {
      if (seq === refreshSeqRef.current) {
        notify(err instanceof Error ? err.message : "Failed to re-capture checkout", "error");
      }
    } finally {
      if (seq === refreshSeqRef.current) setRefreshingLocal(false);
    }
  }

  const toggleLocalAutoRefresh = useCallback(() => {
    setLocalAutoRefresh((prev) => {
      const next = !prev;
      try {
        localStorage.setItem("diffotter-local-auto-refresh", next ? "1" : "0");
      } catch {
        // ignore
      }
      return next;
    });
  }, []);

  const repoNameFor = useCallback(
    (rev: PullRequestRevision) => repositories.find((r) => r.id === rev.repositoryId)?.fullName ?? (selectedRepo || ""),
    [repositories, selectedRepo],
  );
  const activeRevision = revisions.find((rev) => rev.snapshotId === selectedSnapshotId);
  const deskRepo = activeRevision ? repoNameFor(activeRevision) : selectedRepo;
  const attentionCount = overview?.prs.filter((p) => p.verdict === "needs_attention").length ?? revisions.filter((rev) => laneOf(rev) === "you").length;

  useEffect(() => {
    if (!meta || needsAuth || route === "review") return;
    const timer = window.setTimeout(prefetchReviewDesk, 1200);
    return () => window.clearTimeout(timer);
  }, [meta, needsAuth, route]);

  if (needsAuth) {
    return (
      <Suspense fallback={<PageFallback />}>
        <LandingPage
          dark={dark}
          onToggleTheme={() => setDark((d) => !d)}
          tokenInput={tokenInput}
          onTokenChange={setTokenInput}
          authError={authError}
          busy={authBusy}
          onSubmit={(e) => void handleSignIn(e)}
          oidcLoginUrl={meta?.oidcEnabled ? meta.oidcLoginUrl : undefined}
        />
      </Suspense>
    );
  }

  return (
    <AppShell
      route={route}
      onNavigate={navigate}
      workMode={workMode}
      onWorkModeChange={(m) => changeWorkMode(m)}
      meta={meta}
      caller={me}
      repositories={repositories}
      revisions={revisions}
      onOpenRevision={(rev) => {
        setSelectedRepo(repoNameFor(rev));
        goTo("review", rev.snapshotId);
      }}
      activeFiles={activeFiles}
      onOpenActiveFile={(filePath) => {
        if (selectedSnapshotId) goTo("review", selectedSnapshotId, { file: filePath });
      }}
      onFilterProject={changeProjectFilter}
      dark={dark}
      onToggleTheme={() => setDark((d) => !d)}
      localMode={localMode}
      onLocalModeChange={meta?.mode === "local" ? (m) => void handleRefreshLocal(m) : undefined}
      onRefreshLocal={meta?.mode === "local" ? () => void handleRefreshLocal() : undefined}
      refreshingLocal={refreshingLocal}
      localAutoRefresh={localAutoRefresh}
      onToggleLocalAutoRefresh={meta?.mode === "local" ? toggleLocalAutoRefresh : undefined}
      attentionCount={attentionCount}
      onSignOut={meta?.authRequired && (hasToken || Boolean(me)) ? () => void handleSignOut() : undefined}
    >
      {route === "overview" ? (
        <OverviewPage
          workMode={workMode}
          actTab={actTab}
          onActTabChange={setActTab}
          workspace={workspace || meta?.workspace || "shadow"}
          canReview={canReview}
          overview={overview}
          repositories={repositories}
          projectFilter={projectFilter}
          onProjectFilterChange={changeProjectFilter}
          loading={overviewLoading}
          error={overviewError}
          onRefresh={() => void refreshOverview(workspace, projectFilter)}
          onOpenSnapshot={(sid, fullName) => {
            setSelectedRepo(fullName);
            goTo("review", sid);
          }}
          onOpenStats={(tab) => navigate("stats", { statsTab: tab ?? "summary" })}
          onOpenSettings={(sec, opts) =>
            navigate("settings", {
              settingsSection: sec ?? "providers",
              providersSubTab: opts?.providersSubTab,
              integrationsTab: opts?.integrationsTab,
            })
          }
          onDismissNotice={async (owner, repo) => {
            await api.dismissRepoNotice(owner, repo);
            await refreshOverview(workspace, projectFilter);
          }}
          onPrefetchDesk={prefetchReviewDesk}
          onNotify={notify}
          localMode={meta?.mode === "local"}
          meta={meta}
          installations={installations}
          onOpenWorktrees={() => goTo("worktrees")}
        />
      ) : null}

      {route === "review" && selectedSnapshotId ? (
        <Suspense fallback={<PageFallback />}>
          <ReviewDeskPage
            repoFullName={deskRepo}
            snapshotId={selectedSnapshotId}
            target={deskTarget}
            allRevisions={revisions}
            workspace={workspace}
            onBack={() => {
              goTo("overview");
              void refreshOverview(workspace, projectFilter);
            }}
            onSelectSnapshot={(sid) => goTo("review", sid)}
            onFilesLoaded={setActiveFiles}
            onNotify={notify}
            onOpenPolicy={() => navigate("settings", { settingsSection: "review" })}
            localMode={meta?.mode === "local"}
            localCaptureMode={localMode}
            onSwitchLocalMode={meta?.mode === "local" ? (nextMode) => void handleRefreshLocal(nextMode) : undefined}
            localAutoRefresh={Boolean(meta?.mode === "local" && localAutoRefresh)}
            localStatePersistError={meta?.mode === "local" ? meta.localStatePersistError : undefined}
            onRefreshRevisions={() => void refreshOverview(workspace, projectFilter)}
            localRoot={meta?.mode === "local" ? meta.localRoot : undefined}
            localStatePersisted={Boolean(meta?.localStatePersisted)}
            publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
            repoPublishEnabled={Boolean(repositories.find((r) => r.fullName === deskRepo)?.publishEnabled)}
            autoPublishMode={meta?.autoPublishMode}
            installations={installations}
            repoObj={repositories.find((r) => r.fullName === deskRepo)}
            canReview={canReview}
            canOperate={canOperate}
            workMode={workMode}
          />
        </Suspense>
      ) : null}

      {route === "missing" ? (
        <div className="panel" data-testid="missing-page">
          <EmptyState
            dark={dark}
            title="There is no page here"
            action={<Button onClick={() => goTo("overview")}>Go to overview</Button>}
          >
            Nothing in DiffOtter lives at <span className="break-all font-mono text-xs">{window.location.hash}</span>.
          </EmptyState>
        </div>
      ) : null}

      <Suspense fallback={<PageFallback />}>
        {route === "worktrees" ? (
          <WorktreesPage
            meta={meta}
            overview={overview}
            repositories={repositories}
            allRepositories={allRepositories}
            installations={installations}
            localScope={localMode}
            localRoot={meta?.mode === "local" ? meta.localRoot : undefined}
            localAutoRefresh={localAutoRefresh}
            refreshingLocal={refreshingLocal}
            loading={overviewLoading}
            onLocalScopeChange={
              meta?.mode === "local" ? (mode) => void handleRefreshLocal(mode) : undefined
            }
            onRefreshLocal={meta?.mode === "local" ? () => void handleRefreshLocal() : undefined}
            onToggleLocalAutoRefresh={meta?.mode === "local" ? toggleLocalAutoRefresh : undefined}
            onOpenRepo={(fullName) => {
              setProjectFilter(fullName);
              goTo("overview", undefined, undefined, fullName);
            }}
            onOpenSnapshot={(sid, fullName) => {
              setSelectedRepo(fullName);
              goTo("review", sid);
            }}
            onOpenSettings={(sec) => navigate("settings", { settingsSection: sec ?? "repositories" })}
            onRefresh={() => void refreshOverview(workspace, projectFilter)}
            onNotify={notify}
          />
        ) : null}

        {route === "stats" ? (
          <StatsPage
            workspace={workspace || meta?.workspace || "shadow"}
            projectFilter={projectFilter}
            onProjectFilterChange={changeProjectFilter}
            repositories={repositories}
            overview={overview}
            tab={statsTab}
            onTabChange={(nextTab) => goTo("stats", undefined, undefined, projectFilter, settingsSection, nextTab)}
            onNotify={notify}
            onOpenSnapshot={(sid, fullName) => {
              setSelectedRepo(fullName);
              goTo("review", sid);
            }}
            onOpenOverview={() => goTo("overview")}
            onOpenSettings={(sec, opts) =>
              navigate("settings", {
                settingsSection: sec ?? "providers",
                providersSubTab: opts?.providersSubTab,
                integrationsTab: opts?.integrationsTab,
              })
            }
            canOperate={canOperate}
          />
        ) : null}

        {route === "settings" ? (
          <SettingsPage
            section={settingsSection}
            onSectionChange={(sec) => goTo("settings", undefined, undefined, projectFilter, sec)}
            providersSubTab={providersSubTab}
            onProvidersSubTabChange={setProvidersSubTab}
            integrationsTab={integrationsTab}
            onIntegrationsTabChange={setIntegrationsTab}
            workMode={workMode}
            onWorkModeChange={(m) => changeWorkMode(m)}
            workspace={workspace || meta?.workspace || "shadow"}
            installations={installations}
            repositories={repositories}
            allRepositories={allRepositories}
            latestRunId={
              revisions.find((r) => r.latestRun?.state === "completed")?.latestRun?.id ??
              overview?.prs.find((p) => p.runId)?.runId
            }
            dark={dark}
            publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
            onRepositoryUpdated={(updated) => {
              setRepositories((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
              setAllRepositories((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
            }}
            onRepositoryDataDeleted={(repo) => {
              setRepositories((prev) => prev.filter((r) => r.id !== repo.id));
              setAllRepositories((prev) => prev.filter((r) => r.id !== repo.id));
              if (projectFilter === repo.fullName) changeProjectFilter("");
              void refreshOverview(workspace, projectFilter);
            }}
            onOpenRepo={(fullName) => {
              setProjectFilter(fullName);
              goTo("overview", undefined, undefined, fullName);
            }}
            onNotify={notify}
            canOperate={canOperate}
          />
        ) : null}
      </Suspense>

      {toast ? (
        <div
          role="status"
          data-testid="toast"
          className={cn(
            "toast-enter fixed bottom-5 right-5 z-50 flex max-w-sm items-center gap-2 rounded-[10px] border px-4 py-2.5 text-[13px] font-medium shadow-[var(--shadow-pop)] max-lg:bottom-[88px] max-sm:inset-x-4 max-sm:max-w-none max-sm:justify-between",
            toast.kind === "error"
              ? "bg-surface border-danger text-ink"
              : "bg-ink border-ink text-surface",
          )}
        >
          <span>{toast.msg}</span>
          <button
            type="button"
            aria-label="Dismiss notification"
            data-testid="toast-dismiss"
            onClick={() => setToast(null)}
            className="shrink-0 cursor-pointer opacity-70 hover:opacity-100"
          >
            <X className="size-3.5" />
          </button>
        </div>
      ) : null}
    </AppShell>
  );
}
export default App;
