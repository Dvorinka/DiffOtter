import React, { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import {
  api,
  ApiProblemError,
  getStoredToken,
  setStoredToken,
  type Installation,
  type MeResponse,
  type PullRequestRevision,
  type Repository,
  type ServerMeta,
} from "@/api/client";
import { AppShell, type RouteKey } from "@/components/AppShell";
import { InboxPage } from "@/pages/InboxPage";
import { EmptyState } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";
import { laneOf } from "@/lib/verdict";

const loadReviewDeskPage = () => import("@/pages/ReviewDeskPage").then((m) => ({ default: m.ReviewDeskPage }));
const ReviewDeskPage = lazy(loadReviewDeskPage);
const LandingPage = lazy(() => import("@/pages/LandingPage").then((m) => ({ default: m.LandingPage })));
const WorkbenchPage = lazy(() => import("@/pages/WorkbenchPage").then((m) => ({ default: m.WorkbenchPage })));

let reviewDeskPrefetched = false;
function prefetchReviewDesk() {
  if (reviewDeskPrefetched) return;
  reviewDeskPrefetched = true;
  void loadReviewDeskPage();
}
const QueuePage = lazy(() => import("@/pages/QueuePage").then((m) => ({ default: m.QueuePage })));
const DigestPage = lazy(() => import("@/pages/DigestPage").then((m) => ({ default: m.DigestPage })));
const SecurityPosturePage = lazy(() => import("@/pages/SecurityPosturePage").then((m) => ({ default: m.SecurityPosturePage })));
const InstallationsPage = lazy(() => import("@/pages/InstallationsPage").then((m) => ({ default: m.InstallationsPage })));
const PolicyPage = lazy(() => import("@/pages/PolicyPage").then((m) => ({ default: m.PolicyPage })));
const StudioPage = lazy(() => import("@/pages/StudioPage").then((m) => ({ default: m.StudioPage })));
const ReviewLookPage = lazy(() => import("@/pages/ReviewLookPage").then((m) => ({ default: m.ReviewLookPage })));
const PilotPage = lazy(() => import("@/pages/PilotPage").then((m) => ({ default: m.PilotPage })));
const SetupPage = lazy(() => import("@/pages/SetupPage").then((m) => ({ default: m.SetupPage })));
const ConnectPage = lazy(() => import("@/pages/ConnectPage").then((m) => ({ default: m.ConnectPage })));

export interface DeskTarget {
  file?: string;
  finding?: string;
}

interface ParsedHash {
  route: RouteKey;
  snapshotId?: string;
  target?: DeskTarget;
  project: string;
}

function parseHash(): ParsedHash {
  const [raw = "", query] = window.location.hash.replace(/^#\/?/, "").split("?");
  const params = new URLSearchParams(query);
  const project = params.get("project") ?? "";
  if (!raw || raw === "inbox") return { route: "inbox", project };
  if (raw.startsWith("desk/")) {
    const sid = decodeURIComponent(raw.slice("desk/".length));
    const target = { file: params.get("file") ?? undefined, finding: params.get("finding") ?? undefined };
    if (sid) return { route: "desk", snapshotId: sid, target, project };
    return { route: "inbox", project };
  }
  switch (raw) {
    case "workbench":
    case "queue":
    case "look":
    case "digest":
    case "posture":
    case "installations":
    case "policy":
    case "studio":
    case "pilot":
    case "setup":
    case "connect":
      return { route: raw, project };
    default:
      return { route: "missing", project };
  }
}

function buildHash(route: RouteKey, snapshotId: string | undefined, target: DeskTarget | undefined, project: string): string {
  const params = new URLSearchParams();
  if (route === "desk" && target) {
    if (target.file) params.set("file", target.file);
    if (target.finding) params.set("finding", target.finding);
  }
  if (project) params.set("project", project);
  const query = params.toString();
  if (route === "desk" && snapshotId) return `#/desk/${encodeURIComponent(snapshotId)}${query ? `?${query}` : ""}`;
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
  const [meta, setMeta] = useState<ServerMeta | null>(null);
  const [me, setMe] = useState<MeResponse | null>(null);
  const [workspace, setWorkspace] = useState<string>("");
  const [localMode, setLocalMode] = useState<"working_tree" | "staged" | "base">("working_tree");
  const [installations, setInstallations] = useState<Installation[]>([]);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  const [selectedRepo, setSelectedRepo] = useState<string>("");
  const [projectFilter, setProjectFilter] = useState<string>(initialHash.project);
  const [revisions, setRevisions] = useState<PullRequestRevision[]>([]);
  const [repoErrors, setRepoErrors] = useState<Record<string, ApiProblemError | Error>>({});
  const [loadingRev, setLoadingRev] = useState<boolean>(true);
  const [revError, setRevError] = useState<ApiProblemError | Error | null>(null);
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

  const goTo = useCallback((nextRoute: RouteKey, snapshotId?: string, target?: DeskTarget, project?: string) => {
    setRoute(nextRoute);
    setDeskTarget(target);
    if (nextRoute !== "desk") setActiveFiles([]);
    if (snapshotId !== undefined) {
      setSelectedSnapshotId(snapshotId);
    }
    const effectiveSnapshot = nextRoute === "desk" ? snapshotId || selectedSnapshotId : undefined;
    const effectiveProject = project ?? projectFilter;
    const targetHash = buildHash(nextRoute, effectiveSnapshot, target, effectiveProject);
    if (window.location.hash !== targetHash) {
      window.location.hash = targetHash;
    }
  }, [projectFilter, selectedSnapshotId]);

  const navigate = useCallback(
    (nextRoute: RouteKey, snapshotId?: string, target?: DeskTarget) => goTo(nextRoute, snapshotId, target, projectFilter),
    [goTo, projectFilter],
  );

  const changeProjectFilter = useCallback(
    (nextProject: string) => {
      setProjectFilter(nextProject);
      goTo(route, route === "desk" ? selectedSnapshotId : undefined, route === "desk" ? deskTarget : undefined, nextProject);
    },
    [deskTarget, goTo, route, selectedSnapshotId],
  );

  const openProjectFilter = useCallback(
    (fullName: string) => {
      setProjectFilter(fullName);
      goTo("inbox", undefined, undefined, fullName);
    },
    [goTo],
  );

  useEffect(() => {
    function onHashChange() {
      const parsed = parseHash();
      setRoute(parsed.route);
      setProjectFilter(parsed.project);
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

  const notify = useCallback((msg: string, kind: "ok" | "error" = "ok") => {
    setToast({ msg, kind });
    setTimeout(() => setToast((cur) => (cur?.msg === msg ? null : cur)), 3600);
  }, []);

  useEffect(() => {
    let active = true;
    async function boot() {
      try {
        const m = await api.meta();
        if (!active) return;
        setMeta(m);
        setWorkspace(m.workspace);
        if (m.localMode === "working_tree" || m.localMode === "staged" || m.localMode === "base") {
          setLocalMode(m.localMode);
        }
      } catch (err) {
        if (!active) return;
        setRevError(err instanceof Error ? err : new Error("Failed to connect to DiffOtter API"));
        setLoadingRev(false);
      }
    }
    void boot();
    return () => {
      active = false;
    };
  }, []);

  const loadMetaLists = useCallback(async (ws: string, caller: MeResponse | null, sampleData = false) => {
    try {
      const includeInstallations = !caller || !caller.teamMode || caller.operator;
      const [instRes, repoRes] = await Promise.all([
        includeInstallations ? api.listInstallations(ws) : Promise.resolve({ installations: [] as Installation[], count: 0 }),
        api.listRepositories(ws),
      ]);
      let repositories = repoRes.repositories;
      if (sampleData && !repositories.some((r) => r.fullName === "restricted/secret-core")) {
        // Demo mode keeps one repository that answers 403 so the denied state stays testable.
        repositories = [
          ...repositories,
          {
            id: "repo_restricted_demo",
            workspaceId: ws,
            installationId: 99,
            providerRepositoryId: "900001",
            owner: "restricted",
            name: "secret-core",
            fullName: "restricted/secret-core",
            repositorySelection: "selected",
            accessState: "active",
            publishEnabled: false,
            createdAt: new Date().toISOString(),
          } as Repository,
        ];
      }
      setNeedsAuth(false);
      setAuthError("");
      setInstallations(instRes.installations);
      setRepositories(repositories);
      setSelectedRepo((prev) => {
        if (prev === "restricted/secret-core") return prev;
        if (prev && repositories.some((r) => r.fullName === prev)) return prev;
        const preferred = repositories.find((r) => r.fullName === "octo/payments-api");
        return preferred?.fullName ?? repositories[0]?.fullName ?? "";
      });
    } catch (err) {
      if (err instanceof ApiProblemError && err.status === 401) {
        setMe(null);
        setNeedsAuth(true);
        setLoadingRev(false);
      }
    }
  }, []);

  useEffect(() => {
    if (!meta) return;
    // Only probe /v1/me without a bearer token when OIDC session cookies may
    // be active; otherwise show the sign-in screen without a spurious 401.
    if (meta.authRequired && !getStoredToken() && !meta.oidcEnabled) {
      setNeedsAuth(true);
      setLoadingRev(false);
      return;
    }
    let active = true;
    void (async () => {
      try {
        const caller = await api.me();
        if (!active) return;
        setMe(caller);
        await loadMetaLists(workspace, caller, Boolean(meta.sampleData));
      } catch (err) {
        if (!active) return;
        if (err instanceof ApiProblemError && err.status === 401) {
          setNeedsAuth(true);
          setLoadingRev(false);
          return;
        }
        setRevError(err instanceof Error ? err : new Error("Failed to connect to DiffOtter API"));
        setLoadingRev(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [meta, workspace, loadMetaLists]);

  useEffect(() => {
    function onUnauthorized() {
      const hadToken = Boolean(getStoredToken());
      setStoredToken("");
      setHasToken(false);
      setMe(null);
      setRepositories([]);
      setInstallations([]);
      setRevisions([]);
      setNeedsAuth(true);
      setLoadingRev(false);
      if (hadToken) {
        setAuthError("Session expired or access revoked. Sign in again.");
      }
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
      const caller = await api.me();
      setMe(caller);
      setNeedsAuth(false);
      setTokenInput("");
      await loadMetaLists(workspace, caller, Boolean(meta?.sampleData));
    } catch (err) {
      setStoredToken("");
      setHasToken(false);
      setMe(null);
      if (err instanceof ApiProblemError && err.status === 401) {
        setAuthError("Token rejected by server. Check your bearer token.");
      } else {
        setAuthError(err instanceof Error ? err.message : "Could not connect.");
      }
    } finally {
      setAuthBusy(false);
    }
  }

  async function handleSignOut() {
    if (meta?.oidcEnabled) {
      try {
        await api.oidcLogout();
      } catch {
        // Clear local state regardless; the session cookie may already be gone.
      }
    }
    setStoredToken("");
    setHasToken(false);
    setMe(null);
    setRepositories([]);
    setInstallations([]);
    setRevisions([]);
    setNeedsAuth(true);
  }

  const loadRevisions = useCallback(async (repoFullName: string, ws: string, silent = false) => {
    if (!repoFullName) {
      setRevisions([]);
      setLoadingRev(false);
      return;
    }
    const [owner, repo] = repoFullName.split("/");
    if (!owner || !repo) return;
    if (!silent) {
      setLoadingRev(true);
      setRevError(null);
    }
    try {
      const res = await api.listPullRevisions(owner, repo, { workspace: ws });
      setRevisions(res.revisions);
    } catch (err) {
      if (!silent) {
        setRevisions([]);
        setRevError(err instanceof Error ? err : new Error("Failed to fetch revisions"));
      }
      if (err instanceof ApiProblemError && err.status === 401) {
        setNeedsAuth(true);
        return;
      }
    } finally {
      if (!silent) setLoadingRev(false);
    }
  }, []);

  const loadWorkspaceRevisions = useCallback(async (repos: Repository[], ws: string, includeRestricted: boolean, silent = false) => {
    const targets = repos.filter(
      (r) => r.accessState === "active" && (r.lastSuccessAt || (includeRestricted && r.fullName === "restricted/secret-core")),
    );
    if (targets.length === 0) {
      setRevisions([]);
      setRepoErrors({});
      setLoadingRev(false);
      return;
    }
    if (!silent) {
      setLoadingRev(true);
      setRevError(null);
    }
    const settled = await Promise.allSettled(
      targets.map(async (repo) => {
        const [owner, name] = repo.fullName.split("/");
        if (!owner || !name) return { fullName: repo.fullName, revisions: [] as PullRequestRevision[] };
        const res = await api.listPullRevisions(owner, name, { workspace: ws });
        return { fullName: repo.fullName, revisions: res.revisions };
      }),
    );
    const merged: PullRequestRevision[] = [];
    const errors: Record<string, ApiProblemError | Error> = {};
    let succeeded = 0;
    let unauthorized = false;
    settled.forEach((result, idx) => {
      if (result.status === "fulfilled") {
        succeeded += 1;
        merged.push(...result.value.revisions);
      } else {
        const fullName = targets[idx]?.fullName ?? "";
        const reason = result.reason instanceof Error ? result.reason : new Error("Failed to fetch revisions");
        if (reason instanceof ApiProblemError && reason.status === 401) unauthorized = true;
        if (fullName) errors[fullName] = reason;
      }
    });
    if (unauthorized) {
      setNeedsAuth(true);
      setLoadingRev(false);
      return;
    }
    merged.sort((a, b) => Date.parse(b.createdAt ?? "") - Date.parse(a.createdAt ?? ""));
    setRepoErrors(errors);
    setRevisions(merged);
    if (succeeded === 0) {
      setRevError(Object.values(errors)[0] ?? new Error("Failed to fetch revisions"));
    } else if (!silent) {
      setRevError(null);
    }
    if (!silent) setLoadingRev(false);
  }, []);

  useEffect(() => {
    if (!meta || meta.mode !== "local" || !selectedRepo) return;
    void loadRevisions(selectedRepo, workspace);
  }, [meta, selectedRepo, workspace, loadRevisions]);

  useEffect(() => {
    if (!meta || meta.mode === "local" || repositories.length === 0) return;
    void loadWorkspaceRevisions(repositories, workspace, Boolean(meta.sampleData));
  }, [meta, repositories, workspace, loadWorkspaceRevisions]);

  const refreshWorkspaceRevisions = useCallback(
    (silent = false) => {
      if (meta?.mode === "local") return loadRevisions(selectedRepo, workspace, silent);
      return loadWorkspaceRevisions(repositories, workspace, Boolean(meta?.sampleData), silent);
    },
    [loadRevisions, loadWorkspaceRevisions, meta?.mode, meta?.sampleData, repositories, selectedRepo, workspace],
  );

  const refreshSeqRef = useRef(0);

  async function handleRefreshLocal(nextMode?: "working_tree" | "staged" | "base") {
    const modeToUse = nextMode ?? localMode;
    const seq = ++refreshSeqRef.current;
    const startHash = window.location.hash;
    setRefreshingLocal(true);
    try {
      const res = await api.refreshLocal({
        mode: modeToUse,
        baseRef: modeToUse === "base" ? (meta?.localBaseRef || "main") : undefined,
      });
      // A newer capture or a manual route change owns the screen now.
      if (seq !== refreshSeqRef.current || window.location.hash !== startHash) return;
      setLocalMode(modeToUse);
      await loadRevisions(selectedRepo, workspace);
      if (seq !== refreshSeqRef.current || window.location.hash !== startHash) return;
      navigate("desk", res.snapshotId);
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
        // ignore storage errors
      }
      return next;
    });
  }, []);

  function openRevision(rev: PullRequestRevision, repoFullName: string, target?: DeskTarget) {
    setSelectedRepo(repoFullName);
    navigate("desk", rev.snapshotId, target);
  }

  function handleJumpToState(
    target:
      | { kind: "snapshot"; repo: string; snapshotId: string }
      | { kind: "empty" }
      | { kind: "denied" },
  ) {
    if (target.kind === "empty") {
      setWorkspace(meta?.workspace ?? "shadow");
      openProjectFilter("octo/empty-service");
      return;
    }
    if (target.kind === "denied") {
      setWorkspace(meta?.workspace ?? "shadow");
      openProjectFilter("restricted/secret-core");
      return;
    }
    setWorkspace(meta?.workspace ?? "shadow");
    setSelectedRepo(target.repo);
    navigate("desk", target.snapshotId);
  }

  const resetToInbox = useCallback(() => {
    if (window.location.hash !== "#/inbox") window.location.hash = "#/inbox";
  }, []);
  const repoNameFor = useCallback(
    (rev: PullRequestRevision) =>
      repositories.find((r) => r.id === rev.repositoryId)?.fullName ?? (selectedRepo || ""),
    [repositories, selectedRepo],
  );
  const activeRevision = revisions.find((rev) => rev.snapshotId === selectedSnapshotId);
  const deskRepo = activeRevision ? repoNameFor(activeRevision) : selectedRepo;

  const attentionCount = revisions.filter((rev) => laneOf(rev) === "you").length;
  const capability = me?.capability ?? "operate";
  const canReview = capability !== "read";
  const canOperate = Boolean(me ? me.operator : true) && capability === "operate";
  const routeDenied =
    ((route === "installations" || route === "setup" || route === "connect") && !canOperate) ||
    (route === "workbench" && !canReview);

  useEffect(() => {
    if (!meta || needsAuth || route === "desk") return;
    const w = window as Window & {
      requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number;
      cancelIdleCallback?: (id: number) => void;
    };
    if (typeof w.requestIdleCallback === "function") {
      const id = w.requestIdleCallback(() => prefetchReviewDesk(), { timeout: 1800 });
      return () => w.cancelIdleCallback?.(id);
    }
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
      onNavigate={(next) => navigate(next)}
      meta={meta}
      caller={me}
      repositories={repositories}
      revisions={revisions}
      onOpenRevision={(rev) => openRevision(rev, repoNameFor(rev))}
      activeFiles={activeFiles}
      onOpenActiveFile={(filePath) => {
        if (selectedSnapshotId) navigate("desk", selectedSnapshotId, { file: filePath });
      }}
      onFilterProject={openProjectFilter}
      workspace={workspace}
      onWorkspaceChange={(ws) => {
        setWorkspace(ws);
        setProjectFilter("");
        resetToInbox();
      }}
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
      {route === "inbox" ? (
        <InboxPage
          repositories={repositories}
          projectFilter={projectFilter}
          onProjectFilterChange={changeProjectFilter}
          workspace={workspace}
          defaultWorkspace={meta?.workspace ?? "shadow"}
          onResetWorkspace={() => {
            setWorkspace(meta?.workspace ?? "shadow");
            setProjectFilter("");
            resetToInbox();
          }}
          revisions={revisions}
          loading={loadingRev}
          error={projectFilter && repoErrors[projectFilter] ? repoErrors[projectFilter] : revError}
          onRefresh={(silent) => void refreshWorkspaceRevisions(silent)}
          onOpenRevision={openRevision}
          onPrefetchDesk={prefetchReviewDesk}
          onNavigate={(next) => navigate(next)}
          onOpenSetup={() => navigate("setup")}
          dark={dark}
          sampleData={Boolean(meta?.sampleData)}
          localMode={meta?.mode === "local"}
          localAutoRefresh={Boolean(meta?.mode === "local" && localAutoRefresh)}
        />
      ) : null}

      {route === "desk" && selectedSnapshotId ? (
        <Suspense fallback={<PageFallback />}>
          <ReviewDeskPage
            repoFullName={deskRepo}
            snapshotId={selectedSnapshotId}
            target={deskTarget}
            allRevisions={revisions}
            workspace={workspace}
            onBack={() => {
              navigate("inbox");
              void refreshWorkspaceRevisions();
            }}
            onSelectSnapshot={(sid) => navigate("desk", sid)}
            onFilesLoaded={setActiveFiles}
            onNotify={notify}
            onOpenPolicy={() => navigate("policy")}
            localMode={meta?.mode === "local"}
            localCaptureMode={localMode}
            onSwitchLocalMode={meta?.mode === "local" ? (nextMode) => void handleRefreshLocal(nextMode) : undefined}
            localAutoRefresh={Boolean(meta?.mode === "local" && localAutoRefresh)}
            localStatePersistError={meta?.mode === "local" ? meta.localStatePersistError : undefined}
            onRefreshRevisions={() => void refreshWorkspaceRevisions(true)}
            localRoot={meta?.mode === "local" ? meta.localRoot : undefined}
            localStatePersisted={Boolean(meta?.localStatePersisted)}
            publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
            repoPublishEnabled={Boolean(repositories.find((r) => r.fullName === deskRepo)?.publishEnabled)}
            autoPublishMode={meta?.autoPublishMode}
            installations={installations}
            repoObj={repositories.find((r) => r.fullName === deskRepo)}
            canReview={canReview}
            canOperate={canOperate}
          />
        </Suspense>
      ) : null}

      {route === "missing" ? (
        <div className="panel" data-testid="missing-page">
          <EmptyState
            dark={dark}
            title="There is no page here"
            action={<Button onClick={() => navigate("inbox")}>Go to inbox</Button>}
          >
            Nothing in DiffOtter lives at <span className="break-all font-mono text-xs">{window.location.hash}</span>. The link may be cut
            short or from an older version.
          </EmptyState>
        </div>
      ) : null}

      {routeDenied ? (
        <div className="panel" data-testid="route-denied">
          <EmptyState
            title="This page needs more access"
            action={<Button onClick={() => navigate("inbox")}>Go to inbox</Button>}
          >
            Your verified role does not include this page. Ask an operator for the required capability.
          </EmptyState>
        </div>
      ) : null}

      <Suspense fallback={<PageFallback />}>
        {route === "workbench" && canReview ? (
          <WorkbenchPage onNotify={notify} />
        ) : null}

        {route === "queue" ? (
          <QueuePage
            workspace={workspace || meta?.workspace || "shadow"}
            repositories={repositories}
            canReview={canReview}
            onOpenSnapshot={(snapshotId, repoFullName) => {
              setSelectedRepo(repoFullName);
              navigate("desk", snapshotId);
            }}
            onPrefetchDesk={prefetchReviewDesk}
            onNotify={notify}
          />
        ) : null}

        {route === "digest" ? (
          <DigestPage workspace={workspace || meta?.workspace || "shadow"} onNotify={notify} onOpenInbox={() => navigate("inbox")} />
        ) : null}

        {route === "posture" ? (
          <SecurityPosturePage workspace={workspace || meta?.workspace || "shadow"} />
        ) : null}

        {route === "installations" && canOperate ? (
          <InstallationsPage
            installations={installations}
            repositories={repositories}
            workspace={workspace || meta?.workspace || "shadow"}
            publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
            onRepositoryUpdated={(updated) => {
              setRepositories((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
            }}
            onNotify={notify}
            onOpenRepo={(fullName) => openProjectFilter(fullName)}
            onOpenSetup={() => navigate("setup")}
            onRepositoryDataDeleted={(repo) => {
              if (projectFilter === repo.fullName) changeProjectFilter("");
              void refreshWorkspaceRevisions();
            }}
          />
        ) : null}

        {route === "policy" ? (
          <PolicyPage workspace={workspace || meta?.workspace || "shadow"} onNotify={notify} canOperate={canOperate} />
        ) : null}

        {route === "look" ? (
          <ReviewLookPage
            workspace={workspace || meta?.workspace || "shadow"}
            repositories={repositories}
            latestRunId={revisions.find((r) => r.latestRun?.state === "completed")?.latestRun?.id}
            dark={dark}
            onNotify={notify}
            canOperate={canOperate}
          />
        ) : null}

        {route === "studio" ? (
          <StudioPage
            workspace={workspace || meta?.workspace || "shadow"}
            repositories={repositories}
            onNotify={notify}
            canOperate={canOperate}
          />
        ) : null}

        {route === "pilot" ? (
          <PilotPage demo={meta?.mode === "demo"} onJumpToState={handleJumpToState} />
        ) : null}

        {route === "setup" && canOperate ? <SetupPage mode={meta?.mode} onNotify={notify} /> : null}
        {route === "connect" && canOperate ? <ConnectPage workspace={workspace} onNotify={notify} /> : null}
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
            className="opacity-70 hover:opacity-100 cursor-pointer shrink-0"
          >
            <X className="size-3.5" />
          </button>
        </div>
      ) : null}
    </AppShell>
  );
}
export default App;
