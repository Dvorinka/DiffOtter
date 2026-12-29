import React, { useMemo, useState } from "react";
import {
  Bot,
  Cpu,
  FolderGit2,
  Plug,
  Search,
  Server,
  ShieldCheck,
  Wallet,
} from "lucide-react";
import {
  api,
  type Installation,
  type Repository,
} from "@/api/client";
import { EmptyState, PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";
import { ConnectPage } from "@/pages/ConnectPage";
import { InstallationsPage } from "@/pages/InstallationsPage";
import { BudgetSection } from "@/pages/settings/BudgetSection";
import { ProvidersSection } from "@/pages/settings/ProvidersSection";
import { ReviewRulesSection } from "@/pages/settings/ReviewRulesSection";
import { ServerSection } from "@/pages/settings/ServerSection";

export type SettingsSectionKey =
  | "providers"
  | "review"
  | "budget"
  | "projects"
  | "agents"
  | "server";

interface SettingsPageProps {
  section: SettingsSectionKey;
  onSectionChange: (section: SettingsSectionKey) => void;
  workspace: string;
  installations: Installation[];
  repositories: Repository[];
  allRepositories: Repository[];
  publishGloballyEnabled: boolean;
  onRepositoryUpdated: (updated: Repository) => void;
  onRepositoryDataDeleted: (repo: Repository) => void;
  onOpenRepo: (fullName: string) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

const SECTIONS: Array<{
  key: SettingsSectionKey;
  label: string;
  hint: string;
  icon: React.ComponentType<{ className?: string }>;
  keywords: string;
}> = [
  {
    key: "providers",
    label: "AI providers",
    hint: "Protocols, failover order, models",
    icon: Cpu,
    keywords: "openai anthropic gemini ollama local command key model fallback routing",
  },
  {
    key: "review",
    label: "What to review",
    hint: "Work mode, rules, library, import",
    icon: ShieldCheck,
    keywords: "rules library agents.md claude.md cursor noise pause overview triage policy",
  },
  {
    key: "budget",
    label: "Budget",
    hint: "Monthly caps and stop actions",
    icon: Wallet,
    keywords: "spend limit cost usd warning free local deterministic",
  },
  {
    key: "projects",
    label: "Projects",
    hint: "Connected and disconnected repos",
    icon: FolderGit2,
    keywords: "repositories installations github gitlab reconnect remove inactive",
  },
  {
    key: "agents",
    label: "Agents & integrations",
    hint: "MCP tokens, forges, outbox",
    icon: Plug,
    keywords: "mcp connect token cursor codex claude github gitlab forgejo bitbucket azure parcelot webhook",
  },
  {
    key: "server",
    label: "This server",
    hint: "Runtime registry, ENV sync, audit",
    icon: Server,
    keywords: "env oidc scim retention sovereignty audit restart bootstrap",
  },
];

export function SettingsPage({
  section,
  onSectionChange,
  workspace,
  installations,
  repositories,
  allRepositories,
  publishGloballyEnabled,
  onRepositoryUpdated,
  onRepositoryDataDeleted,
  onOpenRepo,
  onNotify,
  canOperate,
}: SettingsPageProps): React.ReactElement {
  const [query, setQuery] = useState("");
  const [confirmRemoveId, setConfirmRemoveId] = useState("");

  const matchingSections = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return SECTIONS;
    return SECTIONS.filter((s) =>
      `${s.label} ${s.hint} ${s.keywords}`.toLowerCase().includes(q),
    );
  }, [query]);

  const inactiveRepos = useMemo(
    () => allRepositories.filter((r) => r.accessState !== "active"),
    [allRepositories],
  );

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

  return (
    <div className="flex flex-col gap-5" data-testid="settings-page">
      <PageHead
        title="Settings"
        actions={
          <div className="relative w-64 max-sm:w-full">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 size-4 text-ink-subtle" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search settings"
              aria-label="Search settings"
              data-testid="settings-search"
              className="pl-8"
            />
          </div>
        }
      >
        Configure providers, review rules, budgets, projects, agents, and server settings without hand-editing ENV files.
      </PageHead>

      <div className="grid gap-5 lg:grid-cols-[232px_1fr]">
        <nav aria-label="Settings sections" tabIndex={0} className="flex flex-col gap-1 max-lg:flex-row max-lg:overflow-x-auto max-lg:pb-1">
          {matchingSections.map((item) => {
            const Icon = item.icon;
            const active = section === item.key;
            return (
              <button
                key={item.key}
                type="button"
                data-testid={`settings-nav-${item.key}`}
                aria-current={active ? "page" : undefined}
                onClick={() => onSectionChange(item.key)}
                className={cn(
                  "flex cursor-pointer items-start gap-2.5 rounded-[10px] border px-3 py-2 text-left transition-colors max-lg:shrink-0",
                  active
                    ? "border-line-strong bg-surface text-ink shadow-[0_1px_0_rgba(23,25,20,0.04)]"
                    : "border-transparent text-ink-muted hover:bg-surface-hover hover:text-ink",
                )}
              >
                <Icon className="mt-0.5 size-4 shrink-0" />
                <span className="min-w-0">
                  <span className="block text-[13.5px] font-medium">{item.label}</span>
                  <span className="block text-[11.5px] text-ink-subtle max-lg:hidden">{item.hint}</span>
                </span>
              </button>
            );
          })}
        </nav>

        <div className="min-w-0">
          {section === "providers" ? (
            <ProvidersSection workspace={workspace} onNotify={onNotify} canOperate={canOperate} />
          ) : null}

          {section === "review" ? (
            <ReviewRulesSection workspace={workspace} onNotify={onNotify} canOperate={canOperate} />
          ) : null}

          {section === "budget" ? (
            <BudgetSection
              workspace={workspace}
              repositories={repositories}
              onNotify={onNotify}
              canOperate={canOperate}
            />
          ) : null}

          {section === "projects" ? (
            <div className="flex flex-col gap-5" data-testid="settings-projects">
              <InstallationsPage
                installations={installations}
                repositories={repositories}
                workspace={workspace}
                publishGloballyEnabled={publishGloballyEnabled}
                onRepositoryUpdated={onRepositoryUpdated}
                onNotify={onNotify}
                onOpenRepo={onOpenRepo}
                onOpenSetup={() => onSectionChange("providers")}
                onRepositoryDataDeleted={onRepositoryDataDeleted}
              />

              <section className="panel p-4" data-testid="settings-disconnected-repos">
                <PanelHead
                  title="No longer connected"
                  hint="Suspended, archived, or uninstalled repositories stay hidden from active lists. Reconnecting the same forge ID continues their history."
                />
                {inactiveRepos.length === 0 ? (
                  <EmptyState title="No disconnected repositories">
                    All tracked repositories are currently active.
                  </EmptyState>
                ) : (
                  <ul className="mt-3 divide-y divide-line text-[13px]">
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
                          <Button variant="outline" size="sm" onClick={() => onSectionChange("agents")}>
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
                              <Button variant="ghost" size="sm" className="text-danger" onClick={() => setConfirmRemoveId(repo.id)}>
                                Remove
                              </Button>
                            )
                          ) : null}
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            </div>
          ) : null}

          {section === "agents" ? (
            <div className="flex flex-col gap-5" data-testid="settings-agents">
              <ConnectPage workspace={workspace} onNotify={onNotify} />
              <section className="panel p-4">
                <PanelHead
                  title="Forges, Parcelot, and outbound webhooks"
                  hint="Configure GitHub, GitLab, Forgejo, Bitbucket, Azure DevOps, Parcelot, and OIDC in This server without manual ENV edits."
                >
                  <Button variant="outline" size="sm" onClick={() => onSectionChange("server")}>
                    <Bot className="size-3.5" /> Open runtime registry
                  </Button>
                </PanelHead>
              </section>
            </div>
          ) : null}

          {section === "server" ? (
            <ServerSection query={query} onNotify={onNotify} canOperate={canOperate} />
          ) : null}
        </div>
      </div>
    </div>
  );
}
