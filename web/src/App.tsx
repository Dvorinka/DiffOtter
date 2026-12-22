import React, { Suspense, lazy, useCallback, useEffect, useState } from "react";
import { X } from "lucide-react";
import {
  api,
  ApiProblemError,
  getStoredToken,
  setStoredToken,
  type Installation,
  type PullRequestRevision,
  type Repository,
  type ServerMeta,
} from "@/api/client";
import { AppShell, type RouteKey } from "@/components/AppShell";
import { InboxPage } from "@/pages/InboxPage";
import { ReviewDeskPage } from "@/pages/ReviewDeskPage";
import { EmptyState } from "@/components/Page";
import { BrandLogo } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import { Input, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";
import { laneOf } from "@/lib/verdict";

const WorkbenchPage = lazy(() => import("@/pages/WorkbenchPage").then((m) => ({ default: m.WorkbenchPage })));
const DigestPage = lazy(() => import("@/pages/DigestPage").then((m) => ({ default: m.DigestPage })));
const InstallationsPage = lazy(() => import("@/pages/InstallationsPage").then((m) => ({ default: m.InstallationsPage })));
const PolicyPage = lazy(() => import("@/pages/PolicyPage").then((m) => ({ default: m.PolicyPage })));
const PilotPage = lazy(() => import("@/pages/PilotPage").then((m) => ({ default: m.PilotPage })));
const SetupPage = lazy(() => import("@/pages/SetupPage").then((m) => ({ default: m.SetupPage })));

export interface DeskTarget {
  file?: string;
  finding?: string;
}

function parseHash(): { route: RouteKey; snapshotId?: string; target?: DeskTarget } {
  const [raw = "", query] = window.location.hash.replace(/^#\/?/, "").split("?");
  if (!raw || raw === "inbox") return { route: "inbox" };
  if (raw.startsWith("desk/")) {
    const sid = decodeURIComponent(raw.slice("desk/".length));
    const params = new URLSearchParams(query);
    const target = { file: params.get("file") ?? undefined, finding: params.get("finding") ?? undefined };
    if (sid) return { route: "desk", snapshotId: sid, target };
    return { route: "inbox" };
  }
  switch (raw) {
    case "workbench":
    case "digest":
    case "installations":
    case "policy":
    case "pilot":
    case "setup":
      return { route: raw };
    default:
      return { route: "missing" };
  }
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
  const [workspace, setWorkspace] = useState<string>("");
  const [localMode, setLocalMode] = useState<"working_tree" | "staged" | "base">("working_tree");
  const [installations, setInstallations] = useState<Installation[]>([]);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  const [selectedRepo, setSelectedRepo] = useState<string>("");
  const [revisions, setRevisions] = useState<PullRequestRevision[]>([]);
  const [loadingRev, setLoadingRev] = useState<boolean>(true);
  const [revError, setRevError] = useState<ApiProblemError | Error | null>(null);
  const [selectedSnapshotId, setSelectedSnapshotId] = useState<string>(initialHash.snapshotId ?? "");
  const [deskTarget, setDeskTarget] = useState<DeskTarget | undefined>(initialHash.target);
  const [refreshingLocal, setRefreshingLocal] = useState<boolean>(false);
  const [toast, setToast] = useState<{ msg: string; kind: "ok" | "error" } | null>(null);
  const [needsAuth, setNeedsAuth] = useState<boolean>(false);
  const [tokenInput, setTokenInput] = useState<string>("");
  const [authError, setAuthError] = useState<string>("");
  const [hasToken, setHasToken] = useState<boolean>(() => Boolean(getStoredToken()));

  const navigate = useCallback((nextRoute: RouteKey, snapshotId?: string, target?: DeskTarget) => {
    setRoute(nextRoute);
    setDeskTarget(target);
    if (snapshotId !== undefined) {
      setSelectedSnapshotId(snapshotId);
    }
    const targetHash =
      nextRoute === "desk" && (snapshotId || selectedSnapshotId)
        ? `#/desk/${encodeURIComponent(snapshotId || selectedSnapshotId)}${target ? `?${new URLSearchParams(target as Record<string, string>).toString()}` : ""}`
        : `#/${nextRoute}`;
    if (window.location.hash !== targetHash) {
      window.location.hash = targetHash;
    }
  }, [selectedSnapshotId]);

  useEffect(() => {
    function onHashChange() {
      const parsed = parseHash();
      setRoute(parsed.route);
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

  const loadMetaLists = useCallback(async (ws: string) => {
    try {
      const [instRes, repoRes] = await Promise.all([
        api.listInstallations(ws),
        api.listRepositories(ws),
      ]);
      setNeedsAuth(false);
      setAuthError("");
      setInstallations(instRes.installations);
      setRepositories(repoRes.repositories);
      setSelectedRepo((prev) => {
        if (prev === "restricted/secret-core") return prev;
        if (prev && repoRes.repositories.some((r) => r.fullName === prev)) return prev;
        const preferred = repoRes.repositories.find((r) => r.fullName === "octo/payments-api");
        return preferred?.fullName ?? repoRes.repositories[0]?.fullName ?? "";
      });
    } catch (err) {
      if (err instanceof ApiProblemError && err.status === 401) {
        setNeedsAuth(true);
        setLoadingRev(false);
      }
    }
  }, []);

  useEffect(() => {
    if (!meta) return;
    if (meta.authRequired && !getStoredToken()) {
      setNeedsAuth(true);
      setLoadingRev(false);
      return;
    }
    void loadMetaLists(workspace);
  }, [meta, workspace, loadMetaLists]);

  async function handleSignIn(e: React.FormEvent) {
    e.preventDefault();
    const candidate = tokenInput.trim();
    if (!candidate) {
      setAuthError("Enter the API bearer token.");
      return;
    }
    setStoredToken(candidate);
    setHasToken(true);
    setAuthError("");
    try {
      await api.listRepositories(workspace);
      setNeedsAuth(false);
      setTokenInput("");
      await loadMetaLists(workspace);
    } catch (err) {
      setStoredToken("");
      setHasToken(false);
      if (err instanceof ApiProblemError && err.status === 401) {
        setAuthError("Token rejected by server. Check DIFFOTTER_API_TOKEN.");
      } else {
        setAuthError(err instanceof Error ? err.message : "Could not connect.");
      }
    }
  }

  function handleSignOut() {
    setStoredToken("");
    setHasToken(false);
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

  useEffect(() => {
    if (!meta || !selectedRepo) return;
    void loadRevisions(selectedRepo, workspace);
  }, [meta, selectedRepo, workspace, loadRevisions]);

  async function handleRefreshLocal(nextMode?: "working_tree" | "staged" | "base") {
    const modeToUse = nextMode ?? localMode;
    setRefreshingLocal(true);
    try {
      const res = await api.refreshLocal({
        mode: modeToUse,
        baseRef: modeToUse === "base" ? (meta?.localBaseRef || "main") : undefined,
      });
      setLocalMode(modeToUse);
      await loadRevisions(selectedRepo, workspace);
      navigate("desk", res.snapshotId);
      notify(`Captured ${modeToUse.replace("_", " ")} (${res.snapshotId})`, "ok");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to re-capture checkout", "error");
    } finally {
      setRefreshingLocal(false);
    }
  }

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
      setSelectedRepo("octo/empty-service");
      navigate("inbox");
      return;
    }
    if (target.kind === "denied") {
      setWorkspace(meta?.workspace ?? "shadow");
      setSelectedRepo("restricted/secret-core");
      navigate("inbox");
      return;
    }
    setWorkspace(meta?.workspace ?? "shadow");
    setSelectedRepo(target.repo);
    navigate("desk", target.snapshotId);
  }

  const attentionCount = revisions.filter((rev) => laneOf(rev) === "you").length;

  if (needsAuth) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-canvas px-4 text-ink" data-testid="signin-screen">
        <form onSubmit={(e) => void handleSignIn(e)} className="panel flex w-full max-w-sm flex-col gap-5 p-6">
          <div className="flex flex-col items-start gap-3">
            <BrandLogo dark={dark} />
            <div>
              <h1 className="text-[20px] font-semibold tracking-[-0.02em] text-ink">Sign in to DiffOtter</h1>
              <p className="mt-1 text-sm text-ink-muted">
                This server requires an API bearer token (<span className="font-mono text-xs">DIFFOTTER_API_TOKEN</span>).
                It stays in this tab&apos;s session storage only.
              </p>
            </div>
          </div>
          <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
            Bearer token
            <Input
              type="password"
              data-testid="signin-token-input"
              value={tokenInput}
              onChange={(e) => setTokenInput(e.target.value)}
              placeholder="Paste API token"
              autoFocus
            />
          </label>
          {authError ? (
            <p className="text-[13px] font-medium text-danger" role="alert" data-testid="signin-error">
              {authError}
            </p>
          ) : null}
          <Button type="submit" data-testid="signin-submit-btn">
            Connect
          </Button>
        </form>
      </div>
    );
  }

  return (
    <AppShell
      route={route}
      onNavigate={(next) => navigate(next)}
      meta={meta}
      repositories={repositories}
      revisions={revisions}
      onOpenRevision={(rev) => openRevision(rev, selectedRepo)}
      selectedRepo={selectedRepo}
      onSelectRepo={(fullName) => {
        setSelectedRepo(fullName);
      }}
      workspace={workspace}
      onWorkspaceChange={(ws) => {
        setWorkspace(ws);
        navigate("inbox");
      }}
      dark={dark}
      onToggleTheme={() => setDark((d) => !d)}
      localMode={localMode}
      onLocalModeChange={meta?.mode === "local" ? (m) => void handleRefreshLocal(m) : undefined}
      onRefreshLocal={meta?.mode === "local" ? () => void handleRefreshLocal() : undefined}
      refreshingLocal={refreshingLocal}
      attentionCount={attentionCount}
      onSignOut={hasToken && meta?.authRequired ? handleSignOut : undefined}
    >
      {route === "inbox" ? (
        <InboxPage
          repositories={repositories}
          selectedRepo={selectedRepo}
          onSelectRepo={setSelectedRepo}
          workspace={workspace}
          defaultWorkspace={meta?.workspace ?? "shadow"}
          onResetWorkspace={() => {
            setWorkspace(meta?.workspace ?? "shadow");
            setSelectedRepo(repositories.find((r) => r.fullName === "octo/payments-api")?.fullName ?? repositories[0]?.fullName ?? "");
          }}
          revisions={revisions}
          loading={loadingRev}
          error={revError}
          onRefresh={(silent) => void loadRevisions(selectedRepo, workspace, silent)}
          onOpenRevision={openRevision}
          onNavigate={(next) => navigate(next)}
          onOpenSetup={() => navigate("setup")}
          dark={dark}
          sampleData={Boolean(meta?.sampleData)}
          localMode={meta?.mode === "local"}
        />
      ) : null}

      {route === "desk" && selectedSnapshotId ? (
        <ReviewDeskPage
          repoFullName={selectedRepo}
          snapshotId={selectedSnapshotId}
          target={deskTarget}
          allRevisions={revisions}
          workspace={workspace}
          onBack={() => {
            navigate("inbox");
            void loadRevisions(selectedRepo, workspace);
          }}
          onSelectSnapshot={(sid) => navigate("desk", sid)}
          onNotify={notify}
          onOpenPolicy={() => navigate("policy")}
          localMode={meta?.mode === "local"}
          publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
          repoPublishEnabled={Boolean(repositories.find((r) => r.fullName === selectedRepo)?.publishEnabled)}
          autoPublishMode={meta?.autoPublishMode}
          installations={installations}
          repoObj={repositories.find((r) => r.fullName === selectedRepo)}
        />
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

      <Suspense fallback={<PageFallback />}>
        {route === "workbench" ? (
          <WorkbenchPage onNotify={notify} />
        ) : null}

        {route === "digest" ? (
          <DigestPage workspace={workspace || meta?.workspace || "shadow"} onNotify={notify} onOpenInbox={() => navigate("inbox")} />
        ) : null}

        {route === "installations" ? (
          <InstallationsPage
            installations={installations}
            repositories={repositories}
            workspace={workspace || meta?.workspace || "shadow"}
            publishGloballyEnabled={Boolean(meta?.publishGloballyEnabled)}
            onRepositoryUpdated={(updated) => {
              setRepositories((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
            }}
            onNotify={notify}
            onOpenRepo={(fullName) => {
              setSelectedRepo(fullName);
              navigate("inbox");
            }}
            onOpenSetup={() => navigate("setup")}
            onRepositoryDataDeleted={(repo) => {
              if (selectedRepo === repo.fullName) {
                void loadRevisions(repo.fullName, workspace);
              }
            }}
          />
        ) : null}

        {route === "policy" ? (
          <PolicyPage workspace={workspace || meta?.workspace || "shadow"} onNotify={notify} />
        ) : null}

        {route === "pilot" ? (
          <PilotPage demo={meta?.mode === "demo"} onJumpToState={handleJumpToState} />
        ) : null}

        {route === "setup" ? <SetupPage mode={meta?.mode} onNotify={notify} /> : null}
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
