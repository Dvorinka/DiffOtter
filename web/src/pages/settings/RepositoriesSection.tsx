import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Check, ChevronRight, Copy, Plus, X } from "lucide-react";
import { api, type Installation, type Repository } from "@/api/client";
import { EmptyState, PanelHead, Segmented, UnderlineTabs } from "@/components/Page";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";
import { InstallationsPage } from "@/pages/InstallationsPage";

interface RepositoriesSectionProps {
  workspace: string;
  installations: Installation[];
  repositories: Repository[];
  allRepositories: Repository[];
  publishGloballyEnabled: boolean;
  onRepositoryUpdated: (updated: Repository) => void;
  onRepositoryDataDeleted: (repo: Repository) => void;
  onOpenRepo: (fullName: string) => void;
  onOpenProviders: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

const FORGE_LABELS: Array<{ id: string; name: string; hint: string }> = [
  { id: "github", name: "GitHub / GHES", hint: "GitHub App manifest or PAT webhook flow" },
  { id: "gitlab", name: "GitLab", hint: "gitlab.com or self-managed API v4 token + webhook secret" },
  { id: "forgejo", name: "Forgejo / Gitea", hint: "Self-hosted Forgejo/Gitea API token + HMAC secret" },
  { id: "bitbucket", name: "Bitbucket Cloud", hint: "App password / token + HMAC webhook" },
  { id: "azure", name: "Azure DevOps", hint: "Organization URL + PAT + service hook" },
];

const BOT_PRESETS = ["dependabot[bot]", "renovate[bot]", "github-actions[bot]", "pre-commit-ci[bot]"];

function appManifestSnippet(): string {
  const origin =
    typeof window !== "undefined" && window.location.origin.startsWith("http")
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

export function RepositoriesSection({
  workspace,
  installations,
  repositories,
  allRepositories,
  publishGloballyEnabled,
  onRepositoryUpdated,
  onRepositoryDataDeleted,
  onOpenRepo,
  onOpenProviders,
  onNotify,
  canOperate,
}: RepositoriesSectionProps): React.ReactElement {
  const [subTab, setSubTab] = useState<"repos" | "authors">("repos");
  const [reviewEveryRepo, setReviewEveryRepo] = useState(false);
  const [authorMode, setAuthorMode] = useState<"all" | "exclude" | "include">("all");
  const [authorList, setAuthorList] = useState<string[]>([]);
  const [authorInput, setAuthorInput] = useState("");
  const [addConnOpen, setAddConnOpen] = useState(false);
  const [copiedManifest, setCopiedManifest] = useState(false);
  const [confirmRemoveId, setConfirmRemoveId] = useState("");

  const loadSettings = useCallback(async () => {
    if (!canOperate) return;
    try {
      const rt = await api.getRuntimeSettings();
      setReviewEveryRepo(rt.fields.find((f) => f.key === "reviewEveryRepository")?.value === "true");
      const mode = rt.fields.find((f) => f.key === "prAuthorFilterMode")?.value;
      if (mode === "all" || mode === "exclude" || mode === "include") setAuthorMode(mode);
      const raw = rt.fields.find((f) => f.key === "prAuthorFilterList")?.value ?? "";
      setAuthorList(
        raw
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      );
    } catch {
      // Backend settings may not be merged yet; keep defaults cleanly.
    }
  }, [canOperate]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const inactiveRepos = useMemo(
    () => allRepositories.filter((r) => r.accessState !== "active"),
    [allRepositories],
  );

  async function toggleReviewEvery(next: boolean) {
    setReviewEveryRepo(next);
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ reviewEveryRepository: String(next) });
      onNotify(`Review every repository ${next ? "enabled" : "disabled"}.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save setting", "error");
    }
  }

  async function saveAuthorMode(next: "all" | "exclude" | "include") {
    setAuthorMode(next);
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ prAuthorFilterMode: next });
      onNotify(`PR author filter mode set to ${next}.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save author filter mode", "error");
    }
  }

  async function persistAuthors(nextList: string[]) {
    setAuthorList(nextList);
    if (!canOperate) return;
    try {
      await api.patchRuntimeSettings({ prAuthorFilterList: nextList.join(",") });
      onNotify("Saved PR author filter list.", "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save author list", "error");
    }
  }

  function addAuthor(raw: string) {
    const clean = raw.trim().replace(/^@/, "");
    if (!clean || authorList.includes(clean)) {
      setAuthorInput("");
      return;
    }
    setAuthorInput("");
    void persistAuthors([...authorList, clean]);
  }

  async function removeInactive(repo: Repository) {
    try {
      await api.deleteRepoData(repo.owner, repo.name, repo.fullName, workspace);
      setConfirmRemoveId("");
      onNotify(`Removed history for ${repo.fullName}.`, "ok");
      onRepositoryDataDeleted(repo);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to remove repository history", "error");
    }
  }

  async function copyManifest() {
    try {
      await navigator.clipboard.writeText(appManifestSnippet());
      setCopiedManifest(true);
      onNotify("GitHub App manifest copied.", "ok");
      window.setTimeout(() => setCopiedManifest(false), 1600);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="settings-repositories">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="font-serif text-[30px] font-normal leading-none tracking-[-0.005em] text-ink">Repositories</h2>
          <p className="mt-0.5 text-[13px] text-ink-muted">
            Choose which repositories DiffOtter reviews and which pull request authors it includes or skips.
          </p>
        </div>
        <Button size="sm" onClick={() => setAddConnOpen(true)} disabled={!canOperate}>
          <Plus className="size-3.5" /> Add connection
        </Button>
      </div>

      <UnderlineTabs
        label="Repositories view"
        value={subTab}
        onChange={setSubTab}
        options={[
          { value: "repos", label: "Repositories", count: repositories.length, testId: "repos-tab-list" },
          { value: "authors", label: "PR author filters", count: authorList.length || undefined, testId: "repos-tab-authors" },
        ]}
      />

      {subTab === "repos" ? (
        <div className="flex flex-col gap-4">
          {/* Forge coverage summary card */}
          <section className="panel overflow-hidden">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
              <div>
                <h3 className="text-[14px] font-semibold text-ink">Automatic discovery</h3>
                <p className="text-[12.5px] text-ink-subtle">
                  {repositories.length} active repositor{repositories.length === 1 ? "y" : "ies"} across {Math.max(1, installations.length)} connection{installations.length === 1 ? "" : "s"}.
                </p>
              </div>
              <Button variant="outline" size="sm" onClick={() => setAddConnOpen(true)}>
                <Plus className="size-3.5" /> Add repository
              </Button>
            </div>
            <div className="px-4 py-2">
              <SwitchRow
                label="Review every repository"
                hint="Review every repository your forge connections can see, including ones created later. Archived repositories, forks, and mirrors are skipped."
                checked={reviewEveryRepo}
                onChange={(v) => void toggleReviewEvery(v)}
                disabled={!canOperate}
              />
            </div>
          </section>

          <InstallationsPage
            installations={installations}
            repositories={repositories}
            workspace={workspace}
            publishGloballyEnabled={publishGloballyEnabled}
            onRepositoryUpdated={onRepositoryUpdated}
            onNotify={onNotify}
            onOpenRepo={onOpenRepo}
            onOpenSetup={onOpenProviders}
            onRepositoryDataDeleted={onRepositoryDataDeleted}
          />

          <details className="panel group overflow-hidden" data-testid="settings-disconnected-repos">
            <summary className="flex cursor-pointer items-center justify-between px-4 py-3 text-[13.5px] font-semibold text-ink hover:bg-surface-hover">
              <span>No longer connected ({inactiveRepos.length})</span>
              <ChevronRight className="size-4 text-ink-subtle transition-transform group-open:rotate-90" />
            </summary>
            <div className="border-t border-line p-4">
              {inactiveRepos.length === 0 ? (
                <EmptyState title="No disconnected repositories">
                  All tracked repositories are currently active.
                </EmptyState>
              ) : (
                <ul className="divide-y divide-line text-[13px]">
                  {inactiveRepos.map((repo) => (
                    <li key={repo.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                      <div className="min-w-0">
                        <p className="font-mono font-medium text-ink">{repo.fullName}</p>
                        <p className="text-[12px] text-ink-subtle">
                          State: {repo.accessState}
                          {repo.lastError ? ` | ${repo.lastError}` : ""}
                        </p>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        <Button variant="outline" size="sm" onClick={() => setAddConnOpen(true)}>
                          Reconnect
                        </Button>
                        {canOperate ? (
                          confirmRemoveId === repo.id ? (
                            <>
                              <Button variant="destructive" size="sm" onClick={() => void removeInactive(repo)}>
                                Confirm remove
                              </Button>
                              <Button variant="ghost" size="sm" onClick={() => setConfirmRemoveId("")}>
                                Cancel
                              </Button>
                            </>
                          ) : (
                            <Button variant="ghost" size="sm" onClick={() => setConfirmRemoveId(repo.id)}>
                              Remove
                            </Button>
                          )
                        ) : null}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </details>
        </div>
      ) : (
        <section className="panel p-4 sm:p-5" data-testid="settings-author-filters">
          <PanelHead
            title="PR author filters"
            hint="Control whether bots or specific GitHub/GitLab usernames are reviewed automatically."
          />
          <div className="mt-4 flex flex-col gap-4">
            <Segmented
              label="PR author filter mode"
              value={authorMode}
              onChange={(v) => void saveAuthorMode(v as "all" | "exclude" | "include")}
              options={[
                { value: "all", label: "Review all authors" },
                { value: "exclude", label: "Exclude listed" },
                { value: "include", label: "Include only listed" },
              ]}
            />

            <div className="flex flex-col gap-2">
              <Label htmlFor="author-filter-input">Authors</Label>
              <div className="flex flex-wrap gap-2">
                <Input
                  id="author-filter-input"
                  value={authorInput}
                  onChange={(e) => setAuthorInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      addAuthor(authorInput);
                    }
                  }}
                  placeholder="dependabot[bot] or username"
                  className="max-w-xs font-mono text-xs"
                  disabled={!canOperate}
                />
                <Button variant="outline" size="sm" onClick={() => addAuthor(authorInput)} disabled={!canOperate || !authorInput.trim()}>
                  Add author
                </Button>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {BOT_PRESETS.filter((b) => !authorList.includes(b)).map((bot) => (
                  <button
                    key={bot}
                    type="button"
                    disabled={!canOperate}
                    onClick={() => addAuthor(bot)}
                    className="cursor-pointer rounded-full border border-line bg-surface-inset px-2.5 py-0.5 font-mono text-[11.5px] text-ink-muted hover:border-line-strong hover:text-ink disabled:opacity-50"
                  >
                    + {bot}
                  </button>
                ))}
              </div>
            </div>

            {authorList.length === 0 ? (
              <p className="text-[12.5px] text-ink-subtle">No authors listed yet.</p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {authorList.map((author) => (
                  <span
                    key={author}
                    className="inline-flex items-center gap-1.5 rounded-full border border-line-strong bg-surface-inset px-2.5 py-1 font-mono text-[12px] text-ink"
                  >
                    @{author}
                    {canOperate ? (
                      <button
                        type="button"
                        aria-label={`Remove ${author}`}
                        onClick={() => void persistAuthors(authorList.filter((a) => a !== author))}
                        className="cursor-pointer text-ink-subtle hover:text-ink"
                      >
                        <X className="size-3" />
                      </button>
                    ) : null}
                  </span>
                ))}
              </div>
            )}
          </div>
        </section>
      )}

      <Dialog open={addConnOpen} onOpenChange={setAddConnOpen}>
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>Add forge connection</DialogTitle>
            <DialogDescription>
              DiffOtter supports five git forges in shadow-safe read-only mode by default. Configure credentials in Settings -&gt; System or copy the GitHub App manifest below.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3 text-[13px]">
            <ul className="divide-y divide-line rounded-[10px] border border-line">
              {FORGE_LABELS.map((f) => (
                <li key={f.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5">
                  <div>
                    <p className="font-medium text-ink">{f.name}</p>
                    <p className="text-[12px] text-ink-subtle">{f.hint}</p>
                  </div>
                  <span className="rounded-full border border-line bg-surface-inset px-2 py-0.5 text-[11px] text-ink-muted">
                    Self-hosted
                  </span>
                </li>
              ))}
            </ul>
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" size="sm" onClick={() => void copyManifest()}>
                {copiedManifest ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                {copiedManifest ? "Copied manifest" : "Copy GitHub App manifest"}
              </Button>
              <Button size="sm" onClick={() => setAddConnOpen(false)}>
                Done
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
