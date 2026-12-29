import React, { Suspense, lazy, useMemo, useState } from "react";
import {
  Cpu,
  FolderGit2,
  Palette,
  Plug,
  Search,
  Server,
  ShieldCheck,
  Stamp,
} from "lucide-react";
import type { Installation, Repository } from "@/api/client";
import { PageHead } from "@/components/Page";
import { Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";
import { ApprovalSection } from "@/pages/settings/ApprovalSection";
import { IntegrationsSection } from "@/pages/settings/IntegrationsSection";
import { ProvidersSection } from "@/pages/settings/ProvidersSection";
import { RepositoriesSection } from "@/pages/settings/RepositoriesSection";
import { ReviewRulesSection } from "@/pages/settings/ReviewRulesSection";
import { ServerSection } from "@/pages/settings/ServerSection";

const ReviewLookPage = lazy(() => import("@/pages/ReviewLookPage").then((m) => ({ default: m.ReviewLookPage })));

export type SettingsSectionKey =
  | "providers"
  | "repositories"
  | "integrations"
  | "review"
  | "approval"
  | "look"
  | "server";

interface SettingsPageProps {
  section: SettingsSectionKey;
  onSectionChange: (section: SettingsSectionKey) => void;
  providersSubTab: "providers" | "routing" | "budget";
  onProvidersSubTabChange: (tab: "providers" | "routing" | "budget") => void;
  integrationsTab: "issues" | "mcp";
  onIntegrationsTabChange: (tab: "issues" | "mcp") => void;
  workMode: "overview" | "triage";
  onWorkModeChange: (mode: "overview" | "triage") => void;
  workspace: string;
  installations: Installation[];
  repositories: Repository[];
  allRepositories: Repository[];
  latestRunId?: string;
  dark: boolean;
  publishGloballyEnabled: boolean;
  onRepositoryUpdated: (updated: Repository) => void;
  onRepositoryDataDeleted: (repo: Repository) => void;
  onOpenRepo: (fullName: string) => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

interface SectionItem {
  key: SettingsSectionKey;
  group: "workspace" | "review";
  label: string;
  hint: string;
  icon: React.ComponentType<{ className?: string }>;
  keywords: string;
}

const SECTIONS: SectionItem[] = [
  {
    key: "providers",
    group: "workspace",
    label: "AI providers",
    hint: "Models, failover, budget",
    icon: Cpu,
    keywords: "openai anthropic gemini ollama local lmstudio groq mistral deepseek xai bedrock vertex azure key model fallback routing budget spend limit",
  },
  {
    key: "repositories",
    group: "workspace",
    label: "Repositories",
    hint: "Forges, discovery, authors",
    icon: FolderGit2,
    keywords: "repositories installations github gitlab forgejo bitbucket azure author filter bots dependabot renovate disconnected reconnect",
  },
  {
    key: "integrations",
    group: "workspace",
    label: "Integrations",
    hint: "Issues, errors, MCP agents",
    icon: Plug,
    keywords: "git issues linear sentry jira parcelot sarif webhook slack discord mcp connect token cursor codex claude",
  },
  {
    key: "review",
    group: "review",
    label: "Review & rules",
    hint: "Lens, standards, learning",
    icon: ShieldCheck,
    keywords: "rules library agents.md claude.md cursor copilot instructions categories bugs security performance learn weekly authors pause watch act cadence",
  },
  {
    key: "approval",
    group: "review",
    label: "Approval & policies",
    hint: "Auto-approve, labels, debt",
    icon: Stamp,
    keywords: "approval auto approve clean protected files human review label debt issues",
  },
  {
    key: "look",
    group: "review",
    label: "Review look",
    hint: "PR comment style & preview",
    icon: Palette,
    keywords: "look theme artwork hero otter charts scorecard labels confidence preview template",
  },
  {
    key: "server",
    group: "review",
    label: "System",
    hint: "Runtime settings & ENV",
    icon: Server,
    keywords: "env oidc scim retention sovereignty audit restart bootstrap",
  },
];

export function SettingsPage({
  section,
  onSectionChange,
  providersSubTab,
  onProvidersSubTabChange,
  integrationsTab,
  onIntegrationsTabChange,
  workMode,
  onWorkModeChange,
  workspace,
  installations,
  repositories,
  allRepositories,
  latestRunId,
  dark,
  publishGloballyEnabled,
  onRepositoryUpdated,
  onRepositoryDataDeleted,
  onOpenRepo,
  onNotify,
  canOperate,
}: SettingsPageProps): React.ReactElement {
  const [query, setQuery] = useState("");
  const [scopedRepo, setScopedRepo] = useState("");

  const matchingSections = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return SECTIONS;
    return SECTIONS.filter((s) => `${s.label} ${s.hint} ${s.keywords}`.toLowerCase().includes(q));
  }, [query]);

  const workspaceItems = matchingSections.filter((s) => s.group === "workspace");
  const reviewItems = matchingSections.filter((s) => s.group === "review");
  const activeRepos = useMemo(() => repositories.filter((r) => r.accessState === "active"), [repositories]);

  function renderNavItem(item: SectionItem) {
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
          "group flex cursor-pointer items-start gap-2.5 rounded-[12px] border px-2 py-2 text-left transition-all duration-150 max-lg:shrink-0 max-lg:items-center",
          active
            ? "border-line-strong bg-surface text-ink shadow-[var(--panel-shadow)]"
            : "border-transparent text-ink-muted hover:bg-surface/70 hover:text-ink",
        )}
      >
        <span
          className={cn(
            "mt-0.5 grid size-7 shrink-0 place-items-center rounded-[8px] border transition-colors duration-150",
            active
              ? "border-ink bg-ink text-surface"
              : "border-line bg-surface-inset/60 text-ink-subtle group-hover:border-line-strong group-hover:text-ink",
          )}
        >
          <Icon className="size-3.5" />
        </span>
        <span className="min-w-0">
          <span className="block text-[13px] font-medium leading-tight">{item.label}</span>
          <span className="mt-0.5 block text-[11px] leading-tight text-ink-subtle max-lg:hidden">{item.hint}</span>
        </span>
      </button>
    );
  }

  return (
    <div className="flex flex-col gap-5" data-testid="settings-page">
      <PageHead
        title="Settings"
        actions={
          <div className="relative w-64 max-sm:w-full">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 size-4 text-ink-subtle" aria-hidden="true" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search settings"
              aria-label="Search settings"
              data-testid="settings-search"
              className="h-9 rounded-full pl-8 text-[12.5px]"
            />
          </div>
        }
      >
        Configure AI providers, repositories, integrations, review rules, approval guardrails, comment look, and system runtime.
      </PageHead>

      <div className="grid gap-6 lg:grid-cols-[252px_minmax(0,1fr)]">
        <aside className="flex flex-col gap-4 lg:sticky lg:top-[84px] lg:self-start">
          {activeRepos.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              <span className="eyebrow px-1">Scope</span>
              <SelectField
                aria-label="Settings scope"
                data-testid="settings-scope-select"
                value={scopedRepo}
                onChange={(e) => setScopedRepo(e.target.value)}
                searchable
                className="h-9 text-[12.5px]"
              >
                <option value="">Global (all repositories)</option>
                {activeRepos.map((r) => (
                  <option key={r.id} value={r.fullName}>
                    {r.fullName}
                  </option>
                ))}
              </SelectField>
            </div>
          ) : null}

          <nav
            aria-label="Settings sections"
            tabIndex={0}
            className="flex flex-col gap-4 max-lg:flex-row max-lg:gap-1 max-lg:overflow-x-auto max-lg:pb-1"
          >
            {workspaceItems.length > 0 ? (
              <div className="flex flex-col gap-0.5 max-lg:flex-row">
                <p className="eyebrow px-2.5 pb-1.5 max-lg:hidden">
                  Workspace
                </p>
                {workspaceItems.map(renderNavItem)}
              </div>
            ) : null}

            {reviewItems.length > 0 ? (
              <div className="flex flex-col gap-0.5 max-lg:flex-row">
                <p className="eyebrow px-2.5 pb-1.5 max-lg:hidden">
                  Code review
                </p>
                {reviewItems.map(renderNavItem)}
              </div>
            ) : null}
          </nav>
        </aside>

        <div className="min-w-0">
          {section === "providers" ? (
            <ProvidersSection
              workspace={workspace}
              repositories={repositories}
              initialSubTab={providersSubTab}
              onSubTabChange={onProvidersSubTabChange}
              onNotify={onNotify}
              canOperate={canOperate}
            />
          ) : null}

          {section === "repositories" ? (
            <RepositoriesSection
              workspace={workspace}
              installations={installations}
              repositories={repositories}
              allRepositories={allRepositories}
              publishGloballyEnabled={publishGloballyEnabled}
              onRepositoryUpdated={onRepositoryUpdated}
              onRepositoryDataDeleted={onRepositoryDataDeleted}
              onOpenRepo={onOpenRepo}
              onOpenProviders={() => onSectionChange("providers")}
              onNotify={onNotify}
              canOperate={canOperate}
            />
          ) : null}

          {section === "integrations" ? (
            <IntegrationsSection
              workspace={workspace}
              initialTab={integrationsTab}
              onTabChange={onIntegrationsTabChange}
              onOpenSystem={() => onSectionChange("server")}
              onNotify={onNotify}
              canOperate={canOperate}
            />
          ) : null}

          {section === "review" ? (
            <ReviewRulesSection
              workspace={workspace}
              scopedRepo={scopedRepo || undefined}
              workMode={workMode}
              onWorkModeChange={onWorkModeChange}
              onNotify={onNotify}
              canOperate={canOperate}
            />
          ) : null}

          {section === "approval" ? (
            <ApprovalSection
              publishGloballyEnabled={publishGloballyEnabled}
              scopedRepo={scopedRepo || undefined}
              canOperate={canOperate}
              onNotify={onNotify}
            />
          ) : null}

          {section === "look" ? (
            <Suspense fallback={<Skeleton className="h-64 w-full" />}>
              <ReviewLookPage
                workspace={workspace}
                repositories={repositories}
                latestRunId={latestRunId}
                dark={dark}
                headingLevel={2}
                onNotify={onNotify}
                canOperate={canOperate}
              />
            </Suspense>
          ) : null}

          {section === "server" ? (
            <ServerSection query={query} onNotify={onNotify} canOperate={canOperate} />
          ) : null}
        </div>
      </div>
    </div>
  );
}
