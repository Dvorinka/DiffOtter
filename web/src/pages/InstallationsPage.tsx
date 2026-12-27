import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Check, ChevronDown, Copy, Download, RefreshCw, Search, Trash2, X } from "lucide-react";
import { api, type DeliveryInfo, type Installation, type Repository } from "@/api/client";
import { EmptyState, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Alert, Input, Label, SelectField } from "@/components/ui/primitives";
import { AccessBadge } from "@/components/StatusBadges";
import { PrCommandsGuide } from "@/components/PrCommandsGuide";
import { asSentence, cn, formatRelativeTime } from "@/lib/utils";
import { plural } from "@/lib/verdict";

interface InstallationsPageProps {
  installations: Installation[];
  repositories: Repository[];
  workspace?: string;
  publishGloballyEnabled?: boolean;
  onRepositoryUpdated?: (repo: Repository) => void;
  onNotify?: (msg: string, kind?: "ok" | "error") => void;
  onOpenRepo: (fullName: string) => void;
  onOpenSetup?: () => void;
  onRepositoryDataDeleted?: (repo: Repository) => void;
}

function appManifest(): string {
  // ponytail: webhook URL derives from the origin serving this UI, so a
  // self-hosted instance generates a manifest pointing at itself. GitHub's
  // manifest flow has no logo field; upload assets/diffotter-mark.png (512x512)
  // in the App settings UI after creation.
  const origin = typeof window !== "undefined" && window.location.origin.startsWith("http")
    ? window.location.origin
    : "https://your-host.example";
  return JSON.stringify(
    {
      name: "DiffOtter Shadow Reviewer",
      url: "https://github.com/Dvorinka/DiffOtter",
      hook_attributes: { url: `${origin}/v1/hooks/github` },
      public: false,
      default_permissions: {
        metadata: "read",
        contents: "read",
        pull_requests: "read",
        // Required by GitHub before it accepts the issue_comment event.
        issues: "read",
      },
      default_events: [
        "pull_request",
        "installation",
        "installation_repositories",
        "repository",
        "issue_comment",
      ],
    },
    null,
    2,
  );
}

const REQUIRED_PERMISSIONS = [
  { key: "metadata", label: "Repository list" },
  { key: "contents", label: "Code" },
  { key: "pull_requests", label: "Pull requests" },
] as const;

export function InstallationsPage({
  installations,
  repositories,
  workspace,
  publishGloballyEnabled = false,
  onRepositoryUpdated,
  onNotify,
  onOpenRepo,
  onOpenSetup,
  onRepositoryDataDeleted,
}: InstallationsPageProps): React.ReactElement {
  const [accessFilter, setAccessFilter] = useState<"all" | "active" | "inactive">("all");
  const [search, setSearch] = useState("");
  const [deliveries, setDeliveries] = useState<DeliveryInfo[]>([]);
  const [deliveryFilter, setDeliveryFilter] = useState<string>("all");
  const [manifestOpen, setManifestOpen] = useState(false);
  const [copiedManifest, setCopiedManifest] = useState(false);
  const [togglingRepo, setTogglingRepo] = useState<string | null>(null);
  const [exportingRepo, setExportingRepo] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Repository | null>(null);
  const [deleteConfirmText, setDeleteConfirmText] = useState("");
  const [deletingRepo, setDeletingRepo] = useState(false);

  const loadDeliveries = useCallback(async () => {
    try {
      const res = await api.listDeliveries(deliveryFilter === "all" ? undefined : deliveryFilter);
      setDeliveries(res.deliveries);
    } catch {
      setDeliveries([]);
    }
  }, [deliveryFilter]);

  useEffect(() => {
    void loadDeliveries();
  }, [loadDeliveries]);

  async function togglePublishOptIn(repo: Repository) {
    setTogglingRepo(repo.id);
    try {
      const updated = await api.updateRepository(repo.owner, repo.name, !repo.publishEnabled, workspace);
      onRepositoryUpdated?.(updated);
      onNotify?.(
        updated.publishEnabled
          ? `${repo.fullName} opted in to publishing${publishGloballyEnabled ? "" : " (still blocked by global shadow mode)"}`
          : `${repo.fullName} returned to shadow-only`,
        "ok",
      );
    } catch (err) {
      onNotify?.(err instanceof Error ? err.message : "Failed to update repository", "error");
    } finally {
      setTogglingRepo(null);
    }
  }

  async function exportRepo(repo: Repository) {
    setExportingRepo(repo.id);
    try {
      await api.downloadRepoExport(repo.owner, repo.name, workspace);
      onNotify?.(`Exported JSON audit bundle for ${repo.fullName}`, "ok");
    } catch (err) {
      onNotify?.(err instanceof Error ? err.message : "Failed to export repository", "error");
    } finally {
      setExportingRepo(null);
    }
  }

  async function confirmDeleteRepoData() {
    if (!deleteTarget || deleteConfirmText.trim() !== deleteTarget.fullName) return;
    setDeletingRepo(true);
    try {
      const res = await api.deleteRepoData(deleteTarget.owner, deleteTarget.name, deleteConfirmText.trim(), workspace);
      onNotify?.(
        `Deleted ${res.snapshotsDeleted} snapshot(s) and ${res.learnedRulesDeleted} learned rule(s) for ${deleteTarget.fullName}`,
        "ok",
      );
      const removed = deleteTarget;
      setDeleteTarget(null);
      setDeleteConfirmText("");
      onRepositoryDataDeleted?.(removed);
    } catch (err) {
      onNotify?.(err instanceof Error ? err.message : "Failed to delete repository data", "error");
    } finally {
      setDeletingRepo(false);
    }
  }

  async function copyManifest() {
    try {
      await navigator.clipboard.writeText(appManifest());
      setCopiedManifest(true);
      onNotify?.("App manifest copied", "ok");
      setTimeout(() => setCopiedManifest(false), 1400);
    } catch {
      onNotify?.("Clipboard unavailable", "error");
    }
  }

  const filteredRepos = useMemo(() => {
    const q = search.trim().toLowerCase();
    return repositories.filter((repo) => {
      if (accessFilter !== "all" && repo.accessState !== accessFilter) return false;
      if (q && !repo.fullName.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [repositories, accessFilter, search]);

  const broken = installations.filter((i) => i.accessState !== "active").length;

  return (
    <div className="flex flex-col gap-6" data-testid="installations-page">
      <PageHead title="Installations">
        {installations.length === 0 ? (
          "Where DiffOtter is allowed to read, and whether that still works."
        ) : (
          <>
            <strong className="font-semibold text-ink">
              {broken === 0 ? "Every installation is working." : `${plural(broken, "installation")} lost access.`}
            </strong>{" "}
            {plural(repositories.filter((r) => r.accessState === "active").length, "repository", "repositories")} readable.
          </>
        )}
      </PageHead>

      {installations.length === 0 ? (
        <div className="panel">
          <EmptyState
            title="No GitHub App connected"
            action={onOpenSetup ? <Button onClick={onOpenSetup}>Open Setup</Button> : undefined}
          >
            Local checkouts and the workbench work without one. Install the App to review pull requests as they open.
          </EmptyState>
        </div>
      ) : (
        <section className="panel divide-y divide-line overflow-hidden" aria-label="GitHub App installations">
          {installations.map((inst) => (
            <article key={inst.id} className="grid gap-x-8 gap-y-4 p-4 sm:p-5 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1.3fr)_minmax(0,1fr)]">
              <div className="flex min-w-0 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-x-3">
                  <h2 className="text-base font-semibold tracking-[-0.01em] text-ink">{inst.accountLogin}</h2>
                  <AccessBadge state={inst.accessState} />
                </div>
                <p className="text-[13px] text-ink-subtle">
                  {inst.accountType || "Account"}, {inst.repositorySelection === "all" ? "all repositories" : "selected repositories"}
                </p>
                <p className="text-[13px] text-ink-subtle">
                  {inst.lastEventAt
                    ? `Last event ${formatRelativeTime(inst.lastEventAt)}${inst.lastEventAction ? ` (${inst.lastEventAction})` : ""}`
                    : "No events yet"}
                </p>
              </div>

              <ul className="flex flex-col gap-1 text-[13px]" aria-label="Permissions">
                {REQUIRED_PERMISSIONS.map((perm) => {
                  const val = inst.permissions?.[perm.key];
                  const ok = val === "read" || val === "write";
                  return (
                    <li key={perm.key} className="flex items-center gap-2">
                      {ok ? <Check className="size-3.5 text-ok" /> : <X className="size-3.5 text-danger" />}
                      <span className="text-ink-muted">{perm.label}</span>
                      <span className={cn(ok ? "text-ink-subtle" : "font-medium text-danger")}>
                        {ok ? (val === "write" ? "can write" : "can read") : val || "not granted"}
                      </span>
                    </li>
                  );
                })}
              </ul>

              <dl className="grid grid-cols-[max-content_minmax(0,1fr)] content-start gap-x-4 gap-y-1 text-[13px] tabular-nums">
                <dt className="text-ink-subtle">Repositories</dt>
                <dd className="text-ink">
                  {inst.repositories?.active ?? 0} active
                  {inst.repositories?.inactive ? `, ${inst.repositories.inactive} not` : ""}
                </dd>
                <dt className="text-ink-subtle">Snapshots</dt>
                <dd className="text-ink">{inst.snapshots ?? 0}</dd>
                <dt className="text-ink-subtle">Runs</dt>
                <dd className="text-ink">
                  {inst.runsTerminal ?? 0} finished, {inst.runsPending ?? 0} waiting
                </dd>
              </dl>

              {inst.lastError ? (
                <Alert variant="danger" className="lg:col-span-3">
                  <p className="text-[13px]">
                    <span className="font-semibold">Last error: </span>
                    {asSentence(inst.lastError)}
                  </p>
                </Alert>
              ) : null}
            </article>
          ))}
        </section>
      )}

      <PrCommandsGuide publishGloballyEnabled={publishGloballyEnabled} />

      <section className="panel overflow-hidden">
        <PanelHead title="Repositories">
          <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
            <div className="relative flex-1 sm:w-56">
              <Search className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-subtle" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter by name"
                aria-label="Filter repositories by name"
                className="h-8 pl-8 text-[13px]"
              />
            </div>
            <SelectField
              aria-label="Filter repositories by access"
              value={accessFilter}
              onChange={(e) => setAccessFilter(e.target.value as typeof accessFilter)}
            >
              <option value="all">Any access</option>
              <option value="active">Active</option>
              <option value="inactive">Inactive</option>
            </SelectField>
          </div>
        </PanelHead>
        {filteredRepos.length === 0 ? (
          <p className="px-4 py-10 text-center text-sm text-ink-muted">
            {repositories.length === 0 ? "No repositories yet." : "No repository matches."}
          </p>
        ) : (
          <ul className="divide-y divide-line">
            {filteredRepos.map((repo) => (
              <li
                key={repo.id}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 px-4 py-2.5 sm:grid-cols-[minmax(0,1fr)_100px_130px_150px_auto]"
              >
                <span className="truncate text-sm font-medium text-ink">{repo.fullName}</span>
                <span className="col-start-1 row-start-2 sm:col-start-auto sm:row-start-auto">
                  <AccessBadge state={repo.accessState} />
                </span>
                <span className="hidden text-[13px] text-ink-subtle sm:block">
                  {repo.lastSuccessAt ? `Read ${formatRelativeTime(repo.lastSuccessAt)}` : "Never read"}
                </span>
                <button
                  type="button"
                  data-testid={`repo-publish-toggle-${repo.id}`}
                  disabled={togglingRepo === repo.id}
                  onClick={() => void togglePublishOptIn(repo)}
                  className={cn(
                    "hidden h-7 cursor-pointer items-center justify-center rounded-md border px-2.5 text-xs font-medium transition-colors sm:inline-flex",
                    repo.publishEnabled
                      ? "border-amber-border bg-amber-soft text-amber-ink"
                      : "border-line text-ink-subtle hover:border-line-strong hover:text-ink",
                  )}
                >
                  {repo.publishEnabled ? "Publish opt-in" : "Shadow only"}
                </button>
                <div className="row-span-2 flex items-center gap-1 sm:row-span-1">
                  <Button
                    variant="outline"
                    size="sm"
                    aria-label={`Export JSON for ${repo.fullName}`}
                    disabled={exportingRepo === repo.id}
                    data-testid={`repo-export-${repo.id}`}
                    onClick={() => void exportRepo(repo)}
                  >
                    <Download className="size-3.5" />
                    <span className="hidden md:inline">{exportingRepo === repo.id ? "Exporting" : "Export JSON"}</span>
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={`Delete stored data for ${repo.fullName}`}
                    data-testid={`repo-delete-${repo.id}`}
                    onClick={() => {
                      setDeleteTarget(repo);
                      setDeleteConfirmText("");
                    }}
                  >
                    <Trash2 className="size-3.5 text-danger" />
                    <span className="hidden xl:inline text-danger">Delete data</span>
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => onOpenRepo(repo.fullName)}>
                    Open inbox
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="panel overflow-hidden" data-testid="deliveries-panel">
        <PanelHead title="Recent webhook deliveries" hint="Payload bodies are never returned here.">
          <div className="flex items-center gap-2">
            <SelectField
              aria-label="Filter deliveries by state"
              value={deliveryFilter}
              onChange={(e) => setDeliveryFilter(e.target.value)}
            >
              <option value="all">All states</option>
              <option value="pending">Pending</option>
              <option value="claimed">Claimed</option>
              <option value="done">Done</option>
              <option value="dead">Dead</option>
            </SelectField>
            <Button variant="outline" size="sm" onClick={() => void loadDeliveries()}>
              <RefreshCw className="size-3.5" />
              Refresh
            </Button>
          </div>
        </PanelHead>
        {deliveries.length === 0 ? (
          <p className="px-4 py-8 text-center text-sm text-ink-muted">No deliveries recorded.</p>
        ) : (
          <ul className="divide-y divide-line">
            {deliveries.map((d) => (
              <li key={d.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 px-4 py-2.5 text-[13px] sm:grid-cols-[150px_minmax(0,1fr)_80px_90px_auto]">
                <span className="font-mono text-xs text-ink">{d.event}</span>
                <span className="truncate font-mono text-xs text-ink-muted" title={d.deliveryId}>
                  {d.deliveryId}
                </span>
                <span className="hidden tabular-nums text-xs text-ink-subtle sm:block">
                  {plural(d.attempts, "try", "tries")}
                </span>
                <span
                  className={cn(
                    "font-medium",
                    d.workState === "dead" ? "text-danger" : d.workState === "pending" || d.workState === "claimed" ? "text-amber-ink" : "text-ok",
                  )}
                >
                  {d.workState}
                </span>
                <span className="hidden text-xs text-ink-subtle sm:block">{formatRelativeTime(d.createdAt)}</span>
                {d.lastError ? (
                  <p className="col-span-full text-xs text-danger">{asSentence(d.lastError)}</p>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="panel overflow-hidden" data-testid="github-app-manifest-panel">
        <button
          type="button"
          aria-expanded={manifestOpen}
          onClick={() => setManifestOpen((o) => !o)}
          className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left hover:bg-surface-hover"
        >
          <div>
            <h2 className="text-[15px] font-semibold text-ink">GitHub App setup and manifest</h2>
            <p className="text-[13px] text-ink-subtle">Least-privilege shadow permissions (read-only metadata, contents, pull requests, issues for comment commands).</p>
          </div>
          <ChevronDown className={cn("size-4 shrink-0 text-ink-subtle transition-transform", !manifestOpen && "-rotate-90")} />
        </button>
        {manifestOpen ? (
          <div className="flex flex-col gap-3 border-t border-line p-4">
            <div className="flex flex-wrap justify-end gap-2">
              {onOpenSetup ? (
                <Button size="sm" variant="outline" onClick={onOpenSetup}>
                  Open Setup
                </Button>
              ) : null}
              <Button size="sm" variant="outline" data-testid="copy-manifest-btn" onClick={() => void copyManifest()}>
                {copiedManifest ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                {copiedManifest ? "Copied" : "Copy manifest"}
              </Button>
            </div>
            <pre className="m-0 overflow-x-auto rounded-[10px] border border-line bg-surface-inset p-3.5 font-mono text-xs leading-relaxed text-ink">
              {appManifest()}
            </pre>
            <p className="m-0 text-[12px] leading-relaxed text-ink-subtle">
              Paste this manifest when GitHub asks for one (Settings - Developer settings - GitHub Apps - New GitHub App), set a webhook secret, then
              copy the App ID, private key, and webhook secret into your server environment. After creation, upload the DiffOtter logo
              (assets/diffotter-mark.png in the repo) under the App settings logo field.
            </p>
          </div>
        ) : null}
      </section>

      <Dialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setDeleteTarget(null);
            setDeleteConfirmText("");
          }
        }}
      >
        <DialogContent data-testid="repo-delete-dialog">
          <DialogHeader>
            <DialogTitle>Delete stored data for {deleteTarget?.fullName}</DialogTitle>
            <DialogDescription>
              This permanently removes stored snapshots, runs, findings, audit history, file reviews, inline notes, publish intents, and repo-scoped learned rules while keeping the repository record.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="repo-delete-confirm-input">
                Type <span className="font-mono text-xs">{deleteTarget?.fullName}</span> to confirm
              </Label>
              <Input
                id="repo-delete-confirm-input"
                data-testid="repo-delete-confirm-input"
                value={deleteConfirmText}
                onChange={(e) => setDeleteConfirmText(e.target.value)}
                placeholder={deleteTarget?.fullName ?? "owner/repo"}
                autoComplete="off"
              />
            </div>
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  setDeleteTarget(null);
                  setDeleteConfirmText("");
                }}
              >
                Cancel
              </Button>
              <Button
                type="button"
                size="sm"
                data-testid="repo-delete-confirm-btn"
                disabled={deletingRepo || !deleteTarget || deleteConfirmText.trim() !== deleteTarget.fullName}
                onClick={() => void confirmDeleteRepoData()}
              >
                {deletingRepo ? "Deleting" : "Delete stored data"}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
