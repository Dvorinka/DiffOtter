import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronRight,
  Download,
  GripVertical,
  Laptop,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldCheck,
  Trash2,
  Zap,
} from "lucide-react";
import {
  api,
  type BudgetConfig,
  type FailoverConditions,
  type ProviderLegacySummary,
  type ProviderModelRecord,
  type ProviderRecord,
  type ProviderRoutingRule,
  type Repository,
  type UsageSummary,
} from "@/api/client";
import { ModelIcon } from "@/components/ModelIcon";
import { ProviderLogo } from "@/components/ProviderLogo";
import { modelVendor } from "@/lib/providerDisplay";
import { EmptyState, PanelHead, Segmented, UnderlineTabs } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Alert, Input, Label, SelectField, Skeleton } from "@/components/ui/primitives";
import {
  formatProviderLatency,
  formatProviderPercent,
  formatProviderTokens,
  formatProviderUsd,
  providerHealthLabel,
} from "@/lib/providerDisplay";
import { PROVIDER_PRESETS, type ProviderPreset } from "@/lib/providerPresets";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";
import { BudgetSection } from "@/pages/settings/BudgetSection";

interface ProvidersSectionProps {
  workspace: string;
  repositories: Repository[];
  initialSubTab?: "providers" | "routing" | "budget";
  onSubTabChange?: (tab: "providers" | "routing" | "budget") => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

type CatalogCategory = "all" | "cloud" | "local" | "custom";
type SubTab = "providers" | "routing" | "budget";

const PROTOCOL_OPTIONS = [
  { value: "openai_chat", label: "OpenAI chat completions" },
  { value: "openai_responses", label: "OpenAI responses" },
  { value: "anthropic", label: "Anthropic messages" },
  { value: "gemini", label: "Google Gemini" },
  { value: "ollama", label: "Ollama (local)" },
  { value: "local_command", label: "Local command" },
];

const STEP_OPTIONS = [
  { value: "first_read", label: "First read" },
  { value: "second_look", label: "Second look" },
  { value: "summary", label: "Summary" },
  { value: "comment_reply", label: "Comment reply" },
];

const DEFAULT_FAILOVER: FailoverConditions = {
  timeout: true,
  rateLimit: true,
  serverError: true,
  authRefused: true,
  invalidResponse: true,
  contextTooSmall: true,
  budgetSpent: true,
};

const FAILOVER_ROWS: Array<{ key: keyof FailoverConditions; label: string; hint: string }> = [
  { key: "timeout", label: "Timeout", hint: "Advance when a provider request times out." },
  { key: "rateLimit", label: "Rate limit", hint: "Advance on 429 or quota throttling." },
  { key: "serverError", label: "Server error", hint: "Advance on 5xx or connection failure." },
  { key: "authRefused", label: "Auth refused", hint: "Advance when a key is rejected." },
  { key: "invalidResponse", label: "Invalid response", hint: "Advance on malformed or incomplete JSON." },
  { key: "contextTooSmall", label: "Context too small", hint: "Advance when the patch exceeds the model window." },
  { key: "budgetSpent", label: "Budget spent", hint: "Advance when a provider is marked out of budget." },
];

function healthStamp(tone: "ok" | "amber" | "info" | "muted" | "danger"): string {
  if (tone === "ok") return "stamp-ok";
  if (tone === "amber") return "stamp-attn";
  if (tone === "danger") return "stamp-danger";
  if (tone === "muted") return "stamp-muted";
  return "stamp-neutral";
}

function stepLabel(step: string): string {
  return STEP_OPTIONS.find((o) => o.value === step)?.label ?? step;
}

export function ProvidersSection({
  workspace,
  repositories,
  initialSubTab = "providers",
  onSubTabChange,
  onNotify,
  canOperate,
}: ProvidersSectionProps): React.ReactElement {
  const [subTab, setSubTab] = useState<SubTab>(initialSubTab);
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [legacy, setLegacy] = useState<ProviderLegacySummary | null>(null);
  const [activeSource, setActiveSource] = useState<"registry" | "environment" | "none">("none");
  const [routing, setRouting] = useState<ProviderRoutingRule[]>([]);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [budgets, setBudgets] = useState<BudgetConfig[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [modelsByProv, setModelsByProv] = useState<Record<string, ProviderModelRecord[]>>({});
  const [expandedProv, setExpandedProv] = useState("");
  const [priceEdit, setPriceEdit] = useState<{ key: string; providerId: string; modelId: string; input: string; cached: string; output: string } | null>(null);
  const [savingPrice, setSavingPrice] = useState("");
  const [importing, setImporting] = useState(false);

  const [modalOpen, setModalOpen] = useState(false);
  const [activePreset, setActivePreset] = useState<ProviderPreset | null>(null);
  const [pasteInput, setPasteInput] = useState("");
  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState("openai_chat");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [modelId, setModelId] = useState("");
  const [allowPrivateHttp, setAllowPrivateHttp] = useState(false);
  const [freeOnly, setFreeOnly] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; msg: string; models?: string[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [localDetected, setLocalDetected] = useState<Array<{ name: string; protocol: string; baseUrl: string; models: string[] }>>([]);
  const [dragId, setDragId] = useState<string | null>(null);

  const [catalogQuery, setCatalogQuery] = useState("");
  const [catalogCategory, setCatalogCategory] = useState<CatalogCategory>("all");
  const [stepPick, setStepPick] = useState("first_read");
  const [stepIds, setStepIds] = useState<string[]>([]);
  const [stepConditions, setStepConditions] = useState<FailoverConditions>(DEFAULT_FAILOVER);
  const [routingSaving, setRoutingSaving] = useState(false);

  useEffect(() => {
    setSubTab(initialSubTab);
  }, [initialSubTab]);

  const handleSubTab = (next: SubTab) => {
    setSubTab(next);
    onSubTabChange?.(next);
  };

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const now = new Date();
      const monthStart = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1)).toISOString().slice(0, 10);
      const today = now.toISOString().slice(0, 10);
      const [p, r, u, b] = await Promise.all([
        api.listProviders(workspace),
        api.listProviderRouting(workspace),
        api.getUsageSummary({ workspace, from: monthStart, to: today }).catch(() => null),
        api.listBudgets(workspace).catch(() => ({ budgets: [] as BudgetConfig[], count: 0 })),
      ]);
      setProviders(p.providers);
      setLegacy(p.legacy ?? null);
      setActiveSource(p.activeSource ?? (p.providers.some((row) => row.enabled) ? "registry" : "none"));
      setRouting(r.rules);
      setUsage(u);
      setBudgets(b.budgets);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load providers");
    } finally {
      setLoading(false);
    }
  }, [workspace]);

  useEffect(() => {
    void load();
  }, [load]);

  const activeStepRule = useMemo(
    () => routing.find((r) => r.step === stepPick && !r.repositoryId),
    [routing, stepPick],
  );

  useEffect(() => {
    const known = new Set(providers.map((p) => p.id));
    const base = activeStepRule?.providerIds?.filter((id) => known.has(id)) ?? [];
    const next = [...base];
    for (const p of providers) {
      if (!next.includes(p.id)) next.push(p.id);
    }
    setStepIds(next);
    setStepConditions(activeStepRule?.failoverConditions ? { ...DEFAULT_FAILOVER, ...activeStepRule.failoverConditions } : { ...DEFAULT_FAILOVER });
  }, [stepPick, routing, providers, activeStepRule]);

  const enabledProviders = useMemo(() => providers.filter((p) => p.enabled), [providers]);
  const activeSetupLabel =
    activeSource === "registry" ? "Managed providers" : activeSource === "environment" ? "Operator ENV" : "Not configured";
  const chainCount = activeSource === "environment" && legacy ? legacy.modelCount : enabledProviders.length;
  const conditionsCount = Object.values(stepConditions).filter(Boolean).length;
  const budgetLimit = usage?.budgetLimitUsd ?? budgets.find((b) => b.enabled && !b.repositoryId)?.monthlyLimitUsd ?? null;
  const budgetPct = Math.min(
    100,
    Math.round(usage?.budgetPercentUsed ?? (budgetLimit && budgetLimit > 0 ? ((usage?.totalCostUsd ?? 0) / budgetLimit) * 100 : 0)),
  );
  const budgetRemaining = usage?.budgetRemainingUsd ?? (budgetLimit != null ? Math.max(0, budgetLimit - (usage?.totalCostUsd ?? 0)) : null);

  function openPresetModal(preset: ProviderPreset | null) {
    setActivePreset(preset);
    setPasteInput("");
    setName(preset ? preset.name : "");
    setProtocol(preset ? preset.protocol : "openai_chat");
    setBaseUrl(preset ? preset.baseUrl : "");
    setApiKey("");
    setModelId("");
    setAllowPrivateHttp(preset ? preset.allowPrivateDefault : false);
    setFreeOnly(preset?.id === "openrouter");
    setTestResult(null);
    setModalOpen(true);
  }

  async function detectPaste(value: string) {
    setPasteInput(value);
    const trimmed = value.trim();
    if (!trimmed) return;
    const isUrl = trimmed.startsWith("http://") || trimmed.startsWith("https://");
    try {
      const res = await api.detectProvider(isUrl ? { url: trimmed } : { key: trimmed });
      setProtocol(res.protocol);
      if (res.baseUrl) setBaseUrl(res.baseUrl);
      if (!name) setName(res.name);
      if (isUrl) setBaseUrl(trimmed);
      else setApiKey(trimmed);
      if (res.name === "OpenRouter") setFreeOnly(true);
    } catch {
      // Offline heuristic is optional; keep user input untouched.
    }
  }

  async function scanLocal() {
    setBusy(true);
    try {
      const res = await api.localDetectProviders();
      setLocalDetected(res.detected);
      onNotify(
        res.count > 0
          ? `Found ${res.count} local provider${res.count === 1 ? "" : "s"} on loopback.`
          : "No Ollama or LM Studio detected on localhost.",
        "ok",
      );
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Local scan failed", "error");
    } finally {
      setBusy(false);
    }
  }

  async function testConnection() {
    if (!baseUrl.trim() && protocol !== "local_command") {
      onNotify("Enter an endpoint URL before testing.", "error");
      return;
    }
    setBusy(true);
    setTestResult(null);
    try {
      const res = await api.testProvider({
        protocol,
        baseUrl: baseUrl.trim(),
        apiKey: apiKey.trim() || undefined,
        model: modelId.trim() || undefined,
        allowPrivateHttp,
      });
      if (res.ok) {
        setTestResult({
          ok: true,
          msg: `Connected in ${res.durationMs ?? 0} ms (${res.count ?? 0} models visible).`,
          models: (res.models ?? []).slice(0, 12).map((m) => m.id),
        });
      } else {
        setTestResult({ ok: false, msg: res.error || "Connection refused." });
      }
    } catch (err) {
      setTestResult({ ok: false, msg: err instanceof Error ? err.message : "Test failed" });
    } finally {
      setBusy(false);
    }
  }

  async function saveProvider() {
    if (!name.trim()) {
      onNotify("Give this provider a name.", "error");
      return;
    }
    setBusy(true);
    try {
      const saved = await api.saveProvider(
        {
          name: name.trim(),
          protocol,
          baseUrl: baseUrl.trim(),
          apiKey: apiKey.trim() || undefined,
          allowPrivateHttp,
          freeOnly,
          enabled: true,
        },
        workspace,
      );
      if (modelId.trim()) {
        await api.updateModelPrice(saved.id, modelId.trim(), { displayName: modelId.trim() });
      }
      setModalOpen(false);
      onNotify(`Saved provider ${saved.name}. Active immediately without restart.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save provider", "error");
    } finally {
      setBusy(false);
    }
  }

  async function importLegacySetup() {
    if (!canOperate) return;
    setImporting(true);
    try {
      const res = await api.importLegacyProviders(workspace);
      onNotify(
        `Imported ${plural(res.count, "provider")} and the fallback chain into managed providers. Active now.`,
        "ok",
      );
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to import operator provider setup", "error");
    } finally {
      setImporting(false);
    }
  }

  async function moveProvider(idx: number, dir: -1 | 1) {
    const nextIdx = idx + dir;
    if (nextIdx < 0 || nextIdx >= providers.length) return;
    const copy = [...providers];
    const [item] = copy.splice(idx, 1);
    if (!item) return;
    copy.splice(nextIdx, 0, item);
    setProviders(copy);
    try {
      await api.reorderProviders(copy.map((p) => p.id), workspace);
      onNotify("Updated global fallback order.", "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to reorder", "error");
      await load();
    }
  }

  async function handleDrop(targetId: string) {
    if (!dragId || dragId === targetId) return;
    const fromIdx = providers.findIndex((p) => p.id === dragId);
    const toIdx = providers.findIndex((p) => p.id === targetId);
    if (fromIdx < 0 || toIdx < 0) return;
    const copy = [...providers];
    const [item] = copy.splice(fromIdx, 1);
    if (!item) return;
    copy.splice(toIdx, 0, item);
    setDragId(null);
    setProviders(copy);
    try {
      await api.reorderProviders(copy.map((p) => p.id), workspace);
      onNotify("Updated global fallback order.", "ok");
    } catch {
      await load();
    }
  }

  async function toggleEnabled(p: ProviderRecord) {
    try {
      await api.saveProvider(
        {
          id: p.id,
          name: p.name,
          protocol: p.protocol,
          baseUrl: p.baseUrl,
          enabled: !p.enabled,
          position: p.position,
          freeOnly: p.freeOnly,
          timeoutSeconds: p.timeoutSeconds,
          maxRetries: p.maxRetries,
        },
        workspace,
      );
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update provider", "error");
    }
  }

  async function removeProvider(p: ProviderRecord) {
    try {
      await api.deleteProvider(p.id);
      onNotify(`Removed ${p.name}.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to remove provider", "error");
    }
  }

  async function toggleModels(providerId: string) {
    if (expandedProv === providerId) {
      setExpandedProv("");
      return;
    }
    setExpandedProv(providerId);
    if (!modelsByProv[providerId]) {
      try {
        const res = await api.listProviderModels(providerId);
        setModelsByProv((prev) => ({ ...prev, [providerId]: res.models }));
      } catch {
        setModelsByProv((prev) => ({ ...prev, [providerId]: [] }));
      }
    }
  }

  async function refreshModels(providerId: string) {
    try {
      const res = await api.listProviderModels(providerId);
      setModelsByProv((prev) => ({ ...prev, [providerId]: res.models }));
    } catch {
      // Keep the previously loaded list on transient failure.
    }
  }

  function beginPriceEdit(providerId: string, model: ProviderModelRecord) {
    const key = `${providerId}|${model.modelId}`;
    setPriceEdit({
      key,
      providerId,
      modelId: model.modelId,
      input: model.inputPricePer1m != null ? String(model.inputPricePer1m) : "",
      cached: model.cachedInputPricePer1m != null ? String(model.cachedInputPricePer1m) : "",
      output: model.outputPricePer1m != null ? String(model.outputPricePer1m) : "",
    });
  }

  async function savePriceEdit() {
    if (!priceEdit) return;
    const parse = (raw: string): number | null | undefined => {
      const t = raw.trim();
      if (t === "") return null;
      const n = Number(t);
      if (!Number.isFinite(n) || n < 0) return undefined;
      return n;
    };
    const input = parse(priceEdit.input);
    const cached = parse(priceEdit.cached);
    const output = parse(priceEdit.output);
    if (input === undefined || cached === undefined || output === undefined) {
      onNotify("Prices must be zero or positive numbers.", "error");
      return;
    }
    setSavingPrice(priceEdit.key);
    try {
      await api.updateModelPrice(priceEdit.providerId, priceEdit.modelId, {
        inputPricePer1m: input,
        cachedInputPricePer1m: cached,
        outputPricePer1m: output,
      });
      onNotify(`Saved pricing for ${priceEdit.modelId}.`, "ok");
      setPriceEdit(null);
      await refreshModels(priceEdit.providerId);
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save price", "error");
    } finally {
      setSavingPrice("");
    }
  }

  async function saveStepRule(ids: string[] = stepIds, conditions: FailoverConditions = stepConditions) {
    if (!canOperate) return;
    setRoutingSaving(true);
    try {
      await api.saveProviderRouting(
        {
          id: activeStepRule?.id,
          step: stepPick,
          providerIds: ids,
          failoverConditions: conditions,
        },
        workspace,
      );
      onNotify(`Saved ${stepLabel(stepPick)} fallback rule.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save step routing", "error");
    } finally {
      setRoutingSaving(false);
    }
  }

  function moveStepProvider(idx: number, dir: -1 | 1) {
    const nextIdx = idx + dir;
    if (nextIdx < 0 || nextIdx >= stepIds.length) return;
    const copy = [...stepIds];
    const [item] = copy.splice(idx, 1);
    if (!item) return;
    copy.splice(nextIdx, 0, item);
    setStepIds(copy);
  }

  function resetStepRule() {
    const ids = providers.map((p) => p.id);
    setStepIds(ids);
    setStepConditions({ ...DEFAULT_FAILOVER });
    void saveStepRule(ids, { ...DEFAULT_FAILOVER });
  }

  const filteredPresets = useMemo(() => {
    const q = catalogQuery.trim().toLowerCase();
    return PROVIDER_PRESETS.filter((preset) => {
      if (catalogCategory !== "all" && preset.category !== catalogCategory) return false;
      if (!q) return true;
      return `${preset.name} ${preset.subtitle} ${preset.docHint} ${preset.id}`.toLowerCase().includes(q);
    });
  }, [catalogQuery, catalogCategory]);
  const visibleCloud = filteredPresets.filter((p) => p.category === "cloud");
  const visibleLocal = filteredPresets.filter((p) => p.category === "local");
  const visibleCustom = filteredPresets.filter((p) => p.category === "custom");

  const stepProviders = useMemo(() => {
    const map = new Map(providers.map((p) => [p.id, p]));
    const ordered: ProviderRecord[] = [];
    for (const id of stepIds) {
      const p = map.get(id);
      if (p) ordered.push(p);
    }
    for (const p of providers) {
      if (!ordered.some((row) => row.id === p.id)) ordered.push(p);
    }
    return ordered;
  }, [providers, stepIds]);

  const legacyProviderIdentity = legacy
    ? { name: legacy.name, baseUrl: legacy.providerUrl, protocol: legacy.protocol }
    : { name: "", baseUrl: "", protocol: "" };

  const legacyChain = useMemo(() => {
    if (!legacy) return [] as Array<{ key: string; model: string; endpoint?: string; credential?: string }>;
    if (legacy.routes.length > 0) {
      return legacy.routes.map((route, i) => ({
        key: route.id || `${route.model}-${i}`,
        model: route.model,
        endpoint: route.endpoint,
        credential: route.credential,
      }));
    }
    return legacy.models.map((model, i) => ({
      key: `${model}-${i}`,
      model,
      endpoint: i === 0 ? legacy.providerUrl : legacy.fallbackProviderUrl || legacy.providerUrl,
      credential: i === 0 ? "primary" : "fallback",
    }));
  }, [legacy]);

  function renderPresetCard(preset: ProviderPreset): React.ReactElement {
    return (
      <button
        key={preset.id}
        type="button"
        data-testid={`preset-${preset.id}`}
        disabled={!canOperate}
        onClick={() => openPresetModal(preset)}
        className="provider-tile group flex cursor-pointer items-center gap-3 p-3 text-left disabled:opacity-60"
      >
        <ProviderLogo slug={preset.logo} tone={preset.accentTone} size="md" />
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-2">
            <span className="truncate text-[13.5px] font-semibold text-ink">{preset.name}</span>
            {preset.id === "openrouter" ? <span className="stamp stamp-muted">Free option</span> : null}
          </span>
          <span className="mt-0.5 block truncate text-[12px] text-ink-subtle">{preset.subtitle}</span>
        </span>
        <ChevronRight className="size-4 shrink-0 text-ink-subtle opacity-0 transition-opacity group-hover:opacity-100" aria-hidden="true" />
      </button>
    );
  }

  return (
    <div className="flex flex-col gap-5" data-testid="settings-providers">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-[20px] font-semibold tracking-[-0.015em] text-ink">AI providers</h2>
          <p className="mt-1.5 max-w-[76ch] text-[13px] leading-relaxed text-ink-muted">
            Connect providers, order fallback chains, and control spend. Keys stay sealed on your host, and deterministic checks always work offline.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="ghost" size="sm" onClick={() => void load()} disabled={loading} aria-label="Refresh providers and usage">
            <RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
          </Button>
          <Button variant="outline" size="sm" onClick={() => void scanLocal()} disabled={busy || !canOperate}>
            <Laptop className="size-3.5" /> Detect local
          </Button>
          <Button size="sm" onClick={() => openPresetModal(null)} disabled={!canOperate}>
            <Plus className="size-3.5" /> Add provider
          </Button>
        </div>
      </div>

      <UnderlineTabs
        label="AI providers view"
        value={subTab}
        onChange={handleSubTab}
        options={[
          { value: "providers", label: "Providers", count: providers.length + (legacy?.active ? 1 : 0), testId: "providers-tab-list" },
          { value: "routing", label: "Fallback chain", testId: "providers-tab-routing" },
          { value: "budget", label: "Budget & spend", testId: "providers-tab-budget" },
        ]}
      />

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {subTab === "providers" ? (
        <div className="flex flex-col gap-4">
          <section className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-5" aria-label="Provider overview">
            <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5" data-testid="provider-stat-source">
              <p className="eyebrow">Active setup</p>
              <p className="text-[17px] font-semibold leading-tight tracking-[-0.01em] text-ink">{activeSetupLabel}</p>
              <p className="text-[11.5px] text-ink-subtle">
                {activeSource === "environment" && legacy
                  ? `${plural(legacy.modelCount, "model")} in the operator chain`
                  : `${enabledProviders.length} of ${providers.length} enabled`}
              </p>
            </div>
            <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5" data-testid="provider-stat-chain">
              <p className="eyebrow">Fallback chain</p>
              <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
                {chainCount}
              </p>
              <p className="text-[11.5px] text-ink-subtle">
                {conditionsCount} failover triggers, ordered top to bottom
              </p>
            </div>
            <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5" data-testid="provider-stat-spend">
              <p className="eyebrow">This month</p>
              <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
                {formatProviderUsd(usage?.totalCostUsd ?? 0)}
              </p>
              <p className="text-[11.5px] text-ink-subtle">
                {usage ? `${usage.totalCalls} calls, ${formatProviderTokens(usage.totalTokens)} tokens` : "No usage yet"}
              </p>
            </div>
            <div className="plate provider-stat-plate flex flex-col justify-between gap-1.5 p-3.5" data-testid="provider-stat-reliability">
              <p className="eyebrow">Reliability</p>
              <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
                {usage && usage.totalCalls > 0 ? formatProviderPercent(usage.successRate) : "—"}
              </p>
              <p className="text-[11.5px] text-ink-subtle">
                {usage && usage.totalCalls > 0
                  ? `${formatProviderLatency(usage.avgLatencyMs)} avg, ${usage.failedCalls} failed`
                  : "No calls this month yet"}
              </p>
            </div>
            <button
              type="button"
              onClick={() => handleSubTab("budget")}
              className="plate provider-stat-plate flex cursor-pointer flex-col justify-between gap-1.5 p-3.5 text-left"
              data-testid="provider-stat-budget"
            >
              <p className="eyebrow">Monthly budget</p>
              {budgetLimit != null ? (
                <>
                  <p className="text-[24px] font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink">
                    {budgetPct}% used
                  </p>
                  <div className="flex flex-col gap-1">
                    <span className="h-1.5 w-full overflow-hidden rounded-full bg-surface-inset">
                      <span
                        className={cn("block h-full rounded-full", budgetPct >= 100 ? "bg-danger" : budgetPct >= 80 ? "bg-amber-brand" : "bg-[var(--seg-done)]")}
                        style={{ width: `${budgetPct}%` }}
                      />
                    </span>
                    <span className="text-[11.5px] text-ink-subtle">
                      {formatProviderUsd(budgetRemaining ?? 0)} remaining
                    </span>
                  </div>
                </>
              ) : (
                <>
                  <p className="text-[24px] font-semibold leading-none tracking-[-0.02em] text-ink">No cap</p>
                  <span className="text-[11.5px] text-ink-subtle">Set a monthly ceiling in Budget</span>
                </>
              )}
            </button>
          </section>

          {localDetected.length > 0 ? (
            <div className="panel flex flex-wrap items-center justify-between gap-3 px-4 py-3">
              <span className="text-[13px] font-medium text-ink">Detected on local loopback:</span>
              <div className="flex flex-wrap gap-2">
                {localDetected.map((loc) => (
                  <Button
                    key={loc.baseUrl}
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      setActivePreset(null);
                      setName(loc.name);
                      setProtocol(loc.protocol);
                      setBaseUrl(loc.baseUrl);
                      setApiKey("");
                      setModelId(loc.models[0] ?? "");
                      setAllowPrivateHttp(true);
                      setTestResult(null);
                      setModalOpen(true);
                    }}
                  >
                    Connect {loc.name} ({loc.models.length} models)
                  </Button>
                ))}
              </div>
            </div>
          ) : null}

          {legacy?.configured ? (
            <section className="panel overflow-hidden" data-testid="providers-legacy">
              <div className="flex flex-col gap-4 p-4 sm:p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-1 items-start gap-3">
                    <ProviderLogo provider={legacyProviderIdentity} size="lg" />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-[15px] font-semibold text-ink">{legacy.name || "Operator provider setup"}</h3>
                        <span className={cn("stamp", legacy.active ? "stamp-ok" : "stamp-neutral")}>
                          {legacy.active ? "Active" : "Standby"}
                        </span>
                        <span className="stamp stamp-muted">Operator ENV / config</span>
                        {legacy.freeOnly ? <span className="stamp stamp-neutral">Zero-price only</span> : null}
                      </div>
                      <p className="mt-1.5 max-w-[64ch] text-[12.5px] leading-relaxed text-ink-muted">
                        {legacy.active
                          ? "This operator fallback chain comes from environment or config and is active while no managed providers exist. Import it to edit models, prices, and routing in this page without losing its fallback order."
                          : "Managed providers are active, so this operator chain is on standby. Import it to take it over in the managed registry, or disable the managed providers to use it again."}
                      </p>
                      {legacy.validationError ? <p className="mt-1.5 text-[12.5px] text-danger">{legacy.validationError}</p> : null}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    {canOperate ? (
                      <Button
                        size="sm"
                        data-testid="import-legacy-providers"
                        disabled={importing}
                        onClick={() => void importLegacySetup()}
                      >
                        <Download className="size-3.5" />
                        {importing ? "Importing…" : "Import to managed providers"}
                      </Button>
                    ) : null}
                    <Button variant="outline" size="sm" onClick={() => handleSubTab("routing")}>
                      View fallback chain
                    </Button>
                  </div>
                </div>
                <div className="grid gap-2 text-[12.5px] sm:grid-cols-2 xl:grid-cols-4">
                  <div className="bento-well p-3">
                    <span className="eyebrow">Primary model</span>
                    <p className="mt-1 break-all font-mono text-ink">{legacy.providerModel || "Not set"}</p>
                  </div>
                  <div className="bento-well p-3">
                    <span className="eyebrow">Endpoint</span>
                    <p className="mt-1 break-all font-mono text-[11.5px] text-ink-muted">{legacy.providerUrl || "Not set"}</p>
                  </div>
                  <div className="bento-well p-3">
                    <span className="eyebrow">Fallback chain</span>
                    <p className="mt-1 text-ink">
                      {legacy.modelCount} models, {Math.max(0, legacy.modelCount - 1)} fallback
                    </p>
                  </div>
                  <div className="bento-well p-3">
                    <span className="eyebrow">Auth &amp; policy</span>
                    <p className="mt-1 text-ink">
                      Primary key {legacy.providerApiKeySet ? "set" : "not set"}
                      {legacy.fallbackApiKeySet ? ", fallback key set" : ""}
                      {legacy.allowPrivateHttp ? ", private HTTP allowed" : ""}
                    </p>
                  </div>
                </div>
                {legacyChain.length > 0 ? (
                  <div className="overflow-hidden rounded-lg border border-line bg-surface-inset/35">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-3 py-2">
                      <div className="flex items-center gap-2">
                        <span className="eyebrow">Configured fallback chain</span>
                        <span className="stamp stamp-neutral">{legacy.modelCount} models</span>
                      </div>
                      <span className="text-[11.5px] text-ink-subtle">Tried top to bottom</span>
                    </div>
                    <ol className="max-h-72 divide-y divide-line overflow-y-auto" data-testid="legacy-fallback-chain">
                      {legacyChain.map((step, i) => (
                        <li key={step.key} className="flex items-center gap-2.5 px-3 py-2">
                          <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-line-strong bg-surface font-mono text-[10.5px] font-semibold text-ink-subtle">
                            {i + 1}
                          </span>
                          <ModelIcon model={step.model} size="sm" />
                          <div className="min-w-0 flex-1">
                            <p className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                              <span className="truncate font-mono text-[12.5px] font-medium text-ink">{step.model}</span>
                              {modelVendor(step.model) ? (
                                <span className="truncate text-[10.5px] text-ink-subtle">{modelVendor(step.model)}</span>
                              ) : null}
                            </p>
                            <p className="truncate font-mono text-[10.5px] text-ink-subtle">
                              {step.endpoint || "Inherited endpoint"}
                            </p>
                          </div>
                          <span className={cn("stamp shrink-0", i === 0 ? "stamp-ok" : "stamp-muted")}>
                            {i === 0 ? "Primary" : "Fallback"}
                          </span>
                          {step.credential ? (
                            <span className="stamp stamp-muted shrink-0 max-sm:hidden">{step.credential}</span>
                          ) : null}
                        </li>
                      ))}
                    </ol>
                  </div>
                ) : null}
              </div>
            </section>
          ) : null}

          {loading && providers.length === 0 ? (
            <Skeleton className="h-28 w-full" />
          ) : providers.length > 0 ? (
            <section className="panel overflow-hidden" data-testid="providers-connected">
              <PanelHead
                title={`Managed providers (${providers.length})`}
                hint="Tried top to bottom during reviews. Changes take effect immediately without restart."
              >
                <Button variant="outline" size="sm" onClick={() => openPresetModal(null)} disabled={!canOperate}>
                  <Plus className="size-3.5" /> Paste key or URL
                </Button>
              </PanelHead>
              <ul className="flex flex-col gap-2 p-3 sm:p-4">
                {providers.map((p, idx) => {
                  const health = providerHealthLabel(p);
                  return (
                    <li
                      key={p.id}
                      draggable={canOperate}
                      onDragStart={() => setDragId(p.id)}
                      onDragOver={(e) => e.preventDefault()}
                      onDrop={() => void handleDrop(p.id)}
                      className={cn(
                        "rounded-[11px] border border-line bg-surface p-3 transition-colors hover:border-line-strong",
                        dragId === p.id && "border-ink opacity-70",
                      )}
                    >
                      <div className="flex flex-wrap items-start justify-between gap-3">
                        <div className="flex min-w-0 items-start gap-2.5">
                          <GripVertical className="mt-2 size-4 shrink-0 text-ink-subtle" aria-hidden />
                          <span className="relative shrink-0">
                            <ProviderLogo provider={p} size="md" />
                            <span className="absolute -left-1.5 -top-1.5 inline-flex size-4 items-center justify-center rounded-full border border-line-strong bg-surface font-mono text-[9.5px] font-semibold text-ink-subtle">
                              {idx + 1}
                            </span>
                          </span>
                          <div className="min-w-0">
                            <div className="flex flex-wrap items-center gap-2">
                              <p className="truncate text-[14px] font-semibold text-ink">{p.name}</p>
                              <span className={cn("stamp", healthStamp(health.tone))}>{health.label}</span>
                              {p.freeOnly ? <span className="stamp stamp-neutral">Zero-price</span> : null}
                            </div>
                            <p className="mt-0.5 truncate font-mono text-[11.5px] text-ink-subtle">
                              {p.protocol} / {p.baseUrl || "local command"}
                              {p.keySet ? ` / key ${p.keyHint || "set"}` : " / no key"}
                            </p>
                            {p.lastError ? (
                              <p className="mt-1 text-[12px] text-danger">
                                Last error: {p.lastError}
                                {p.cooldownUntil && Date.parse(p.cooldownUntil) > Date.now()
                                  ? `, cooling down until ${new Date(p.cooldownUntil).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`
                                  : ""}
                              </p>
                            ) : p.lastCheckAt ? (
                              <p className="mt-1 text-[12px] text-ink-subtle">
                                Last checked {new Date(p.lastCheckAt).toLocaleString()}, {formatProviderLatency(p.lastCheckMs ?? 0)}
                                {p.freeOnly ? ", zero-price policy enforced" : ""}
                              </p>
                            ) : null}
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button variant="ghost" size="sm" onClick={() => void toggleModels(p.id)} aria-expanded={expandedProv === p.id}>
                            Models
                          </Button>
                          {canOperate ? (
                            <>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="size-8"
                                aria-label={`Move ${p.name} up`}
                                disabled={idx === 0}
                                onClick={() => void moveProvider(idx, -1)}
                              >
                                <ArrowUp className="size-3.5" />
                              </Button>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="size-8"
                                aria-label={`Move ${p.name} down`}
                                disabled={idx === providers.length - 1}
                                onClick={() => void moveProvider(idx, 1)}
                              >
                                <ArrowDown className="size-3.5" />
                              </Button>
                              <Button
                                variant={p.enabled ? "outline" : "ghost"}
                                size="sm"
                                aria-pressed={p.enabled}
                                onClick={() => void toggleEnabled(p)}
                              >
                                {p.enabled ? "Enabled" : "Disabled"}
                              </Button>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="size-8 text-danger"
                                aria-label={`Remove ${p.name}`}
                                onClick={() => void removeProvider(p)}
                              >
                                <Trash2 className="size-3.5" />
                              </Button>
                            </>
                          ) : null}
                        </div>
                      </div>
                      {expandedProv === p.id ? (
                        <div className="mt-3 border-t border-line pt-2.5 text-[12px]">
                          {(modelsByProv[p.id] ?? []).length === 0 ? (
                            <p className="text-ink-subtle">No models recorded for this provider yet. Add a default model or set pricing from Usage.</p>
                          ) : (
                            <ul className="divide-y divide-line">
                              {(modelsByProv[p.id] ?? []).map((m) => {
                                const editKey = `${p.id}|${m.modelId}`;
                                const editing = priceEdit?.key === editKey;
                                return (
                                  <li key={m.modelId} className="flex flex-col gap-2 py-2">
                                    <div className="flex flex-wrap items-center justify-between gap-2">
                                      <span className="flex min-w-0 items-center gap-2">
                                        <ModelIcon model={m.modelId} size="xs" />
                                        <span className="break-all font-mono text-ink">{m.modelId}</span>
                                      </span>
                                      <div className="flex flex-wrap items-center gap-2">
                                        <span className="font-mono text-ink-subtle">
                                          {m.inputPricePer1m != null || m.outputPricePer1m != null
                                            ? `${m.inputPricePer1m != null ? `$${m.inputPricePer1m}` : "-"} / ${m.cachedInputPricePer1m != null ? `$${m.cachedInputPricePer1m}` : "-"} / ${m.outputPricePer1m != null ? `$${m.outputPricePer1m}` : "-"} per 1M`
                                            : "price unknown"}
                                          {m.priceSource ? ` (${m.priceSource})` : ""}
                                        </span>
                                        {canOperate && !editing ? (
                                          <Button variant="ghost" size="sm" className="h-7 px-2 text-[12px]" onClick={() => beginPriceEdit(p.id, m)}>
                                            Edit price
                                          </Button>
                                        ) : null}
                                      </div>
                                    </div>
                                    {editing && priceEdit ? (
                                      <div className="flex flex-wrap items-end gap-2 rounded-lg bg-surface-inset p-2.5">
                                        <div>
                                          <Label htmlFor={`price-${editKey}-in`} className="text-[11px]">Input $/1M</Label>
                                          <Input
                                            id={`price-${editKey}-in`}
                                            value={priceEdit.input}
                                            onChange={(e) => setPriceEdit((cur) => (cur ? { ...cur, input: e.target.value } : cur))}
                                            placeholder="0.00"
                                            className="mt-1 h-8 w-24 font-mono text-xs"
                                          />
                                        </div>
                                        <div>
                                          <Label htmlFor={`price-${editKey}-cached`} className="text-[11px]">Cached $/1M</Label>
                                          <Input
                                            id={`price-${editKey}-cached`}
                                            value={priceEdit.cached}
                                            onChange={(e) => setPriceEdit((cur) => (cur ? { ...cur, cached: e.target.value } : cur))}
                                            placeholder="0.00"
                                            className="mt-1 h-8 w-24 font-mono text-xs"
                                          />
                                        </div>
                                        <div>
                                          <Label htmlFor={`price-${editKey}-out`} className="text-[11px]">Output $/1M</Label>
                                          <Input
                                            id={`price-${editKey}-out`}
                                            value={priceEdit.output}
                                            onChange={(e) => setPriceEdit((cur) => (cur ? { ...cur, output: e.target.value } : cur))}
                                            placeholder="0.00"
                                            className="mt-1 h-8 w-24 font-mono text-xs"
                                          />
                                        </div>
                                        <Button size="sm" disabled={savingPrice === editKey} onClick={() => void savePriceEdit()}>
                                          <Save className="size-3.5" /> Save
                                        </Button>
                                        <Button variant="ghost" size="sm" onClick={() => setPriceEdit(null)}>
                                          Cancel
                                        </Button>
                                      </div>
                                    ) : null}
                                  </li>
                                );
                              })}
                            </ul>
                          )}
                        </div>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : null}

          <section className="panel p-4 sm:p-5" data-testid="provider-preset-catalog">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <h3 className="text-[16px] font-semibold leading-tight text-ink">
                  {legacy?.active
                    ? "Add a managed provider"
                    : providers.length === 0
                      ? "Connect your first provider"
                      : "Add another provider"}
                </h3>
                <p className="mt-1 max-w-[80ch] text-[12.5px] leading-relaxed text-ink-muted">
                  {legacy?.active
                    ? "Adding a managed provider makes the managed registry active and puts the operator ENV chain on standby. Import the ENV setup above to keep its full fallback chain, or pick a provider below."
                    : "Pick a provider below or paste any API key or endpoint URL. Keys are sent only to the endpoint you choose, and deterministic checks always work offline."}
                </p>
              </div>
              <Button variant="outline" size="sm" onClick={() => openPresetModal(null)} disabled={!canOperate}>
                <Plus className="size-3.5" /> Quick paste key
              </Button>
            </div>

            <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
              <div className="relative min-w-[220px] flex-1 sm:max-w-sm">
                <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-ink-subtle" aria-hidden="true" />
                <Input
                  value={catalogQuery}
                  onChange={(e) => setCatalogQuery(e.target.value)}
                  placeholder="Search providers"
                  aria-label="Search provider presets"
                  data-testid="provider-preset-search"
                  className="h-9 pl-9 text-[13px]"
                />
              </div>
              <Segmented
                label="Provider catalog category"
                value={catalogCategory}
                onChange={(v) => setCatalogCategory(v as CatalogCategory)}
                options={[
                  { value: "all", label: "All", testId: "provider-catalog-all" },
                  { value: "cloud", label: "Cloud", testId: "provider-catalog-cloud" },
                  { value: "local", label: "Local", testId: "provider-catalog-local" },
                  { value: "custom", label: "Custom & enterprise", testId: "provider-catalog-custom" },
                ]}
              />
            </div>

            {filteredPresets.length === 0 ? (
              <p className="py-8 text-center text-[13px] text-ink-subtle">No provider matches “{catalogQuery}”.</p>
            ) : (
              <div className="mt-4 flex flex-col gap-5">
                {visibleCloud.length > 0 ? (
                  <div>
                    <p className="eyebrow mb-2">Cloud providers</p>
                    <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-3">
                      {visibleCloud.map(renderPresetCard)}
                    </div>
                  </div>
                ) : null}
                {visibleLocal.length > 0 ? (
                  <div>
                    <p className="eyebrow mb-2">Local &amp; self-hosted</p>
                    <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-3">
                      {visibleLocal.map(renderPresetCard)}
                    </div>
                  </div>
                ) : null}
                {visibleCustom.length > 0 ? (
                  <div>
                    <p className="eyebrow mb-2">Custom &amp; enterprise</p>
                    <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-3">
                      {visibleCustom.map(renderPresetCard)}
                    </div>
                  </div>
                ) : null}
              </div>
            )}
          </section>
        </div>
      ) : null}

      {subTab === "routing" ? (
        <div className="flex flex-col gap-4" data-testid="providers-routing">
          {legacy?.configured && providers.length === 0 ? (
            <section className="panel overflow-hidden" data-testid="legacy-routing">
              <PanelHead
                title={`Active operator chain (${legacy.name || "provider"})`}
                hint="This chain is live from operator ENV/config. Import it into managed providers to edit per-step rules and failover triggers."
              >
                {canOperate ? (
                  <Button size="sm" disabled={importing} onClick={() => void importLegacySetup()}>
                    <Download className="size-3.5" /> {importing ? "Importing…" : "Import to managed providers"}
                  </Button>
                ) : null}
              </PanelHead>
              <ol className="flex flex-col gap-2 p-4 sm:p-5">
                {(legacy.routes.length > 0
                  ? legacy.routes.map((route, i) => ({ key: `${route.id}-${i}`, model: route.model, endpoint: route.endpoint, credential: route.credential }))
                  : legacy.models.map((model, i) => ({
                      key: `${model}-${i}`,
                      model,
                      endpoint: i === 0 ? legacy.providerUrl : legacy.fallbackProviderUrl || legacy.providerUrl,
                      credential: i === 0 ? "primary" : "fallback",
                    }))
                ).map((attempt, i) => (
                  <li key={attempt.key} className="provider-fallback-step flex items-center gap-3 rounded-[10px] border border-line bg-surface p-3">
                    <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-line-strong bg-surface-inset font-mono text-[11px] font-semibold text-ink-subtle">
                      {i + 1}
                    </span>
                    <ModelIcon model={attempt.model} size="sm" />
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-mono text-[13px] text-ink">{attempt.model}</p>
                      <p className="truncate font-mono text-[11.5px] text-ink-subtle">{attempt.endpoint || "Inherited endpoint"}</p>
                    </div>
                    <span className="stamp stamp-muted">{attempt.credential || "none"}</span>
                  </li>
                ))}
              </ol>
            </section>
          ) : providers.length === 0 ? (
            <section className="panel">
              <EmptyState
                title="No providers to route yet"
                action={
                  <Button size="sm" onClick={() => handleSubTab("providers")}>
                    Add provider
                  </Button>
                }
              >
                Connect two or more providers to enable automatic multi-protocol failover.
              </EmptyState>
            </section>
          ) : (
            <>
              <section className="panel overflow-hidden">
                <PanelHead
                  title="Ordered fallback chain"
                  hint="DiffOtter tries providers top to bottom on the triggers you enable below. Changes take effect immediately."
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <SelectField aria-label="Step override" value={stepPick} onChange={(e) => setStepPick(e.target.value)}>
                      {STEP_OPTIONS.map((opt) => (
                        <option key={opt.value} value={opt.value}>
                          Step: {opt.label}
                        </option>
                      ))}
                    </SelectField>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!canOperate || routingSaving}
                      onClick={() => resetStepRule()}
                    >
                      <RotateCcw className="size-3.5" /> Use global order
                    </Button>
                  </div>
                </PanelHead>
                <div className="flex flex-col gap-3 p-4 sm:p-5">
                  <p className="text-[12.5px] text-ink-subtle">
                    {activeStepRule && activeStepRule.providerIds.length > 0
                      ? `Custom chain saved for ${stepLabel(stepPick)}.`
                      : `Using the global provider order for ${stepLabel(stepPick)}.`}
                  </p>
                  <ol className="flex flex-col gap-2">
                    {stepProviders.map((p, idx) => (
                      <li key={p.id} className="provider-fallback-step flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-line bg-surface p-3">
                        <div className="flex min-w-0 items-center gap-3">
                          <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-line-strong bg-surface-inset font-mono text-[11px] font-semibold text-ink-subtle">
                            {idx + 1}
                          </span>
                          <ProviderLogo provider={p} size="sm" />
                          <div className="min-w-0">
                            <p className="truncate text-[13.5px] font-semibold text-ink">{p.name}</p>
                            <p className="truncate font-mono text-[11.5px] text-ink-subtle">
                              {p.protocol}, {p.enabled ? "active" : "disabled"}
                            </p>
                          </div>
                        </div>
                        {canOperate ? (
                          <div className="flex items-center gap-1">
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-8"
                              aria-label={`Move ${p.name} earlier in ${stepLabel(stepPick)} chain`}
                              disabled={idx === 0 || routingSaving}
                              onClick={() => moveStepProvider(idx, -1)}
                            >
                              <ArrowUp className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-8"
                              aria-label={`Move ${p.name} later in ${stepLabel(stepPick)} chain`}
                              disabled={idx === stepProviders.length - 1 || routingSaving}
                              onClick={() => moveStepProvider(idx, 1)}
                            >
                              <ArrowDown className="size-3.5" />
                            </Button>
                          </div>
                        ) : null}
                      </li>
                    ))}
                  </ol>
                  <div className="flex flex-wrap items-center justify-end gap-2">
                    <Button size="sm" disabled={!canOperate || routingSaving} onClick={() => void saveStepRule(stepIds, stepConditions)}>
                      <Save className="size-3.5" /> {routingSaving ? "Saving…" : `Save ${stepLabel(stepPick)} chain`}
                    </Button>
                  </div>
                </div>
              </section>

              <section className="panel overflow-hidden" data-testid="provider-failover-triggers">
                <PanelHead
                  title="Failover triggers"
                  hint="Choose which failures advance to the next provider. Unknown errors and invalid requests stop immediately."
                >
                  <span className="stamp stamp-neutral">{conditionsCount} of {FAILOVER_ROWS.length} enabled</span>
                </PanelHead>
                <div className="grid gap-2 p-4 sm:grid-cols-2 sm:p-5">
                  {FAILOVER_ROWS.map((row) => (
                    <label
                      key={row.key}
                      className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-line bg-surface p-3 transition-colors hover:border-line-strong"
                    >
                      <Checkbox
                        checked={stepConditions[row.key]}
                        disabled={!canOperate}
                        onCheckedChange={(checked) =>
                          setStepConditions((cur) => ({ ...cur, [row.key]: checked }))
                        }
                        aria-label={`Failover on ${row.label}`}
                      />
                      <span className="min-w-0">
                        <span className="block text-[13px] font-medium text-ink">{row.label}</span>
                        <span className="mt-0.5 block text-[12px] leading-snug text-ink-subtle">{row.hint}</span>
                      </span>
                    </label>
                  ))}
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 sm:px-5">
                  <p className="text-[12px] text-ink-subtle">
                    Applies to <span className="font-medium text-ink">{stepLabel(stepPick)}</span> and is saved with the chain above.
                  </p>
                  <Button size="sm" disabled={!canOperate || routingSaving} onClick={() => void saveStepRule(stepIds, stepConditions)}>
                    <ShieldCheck className="size-3.5" /> Save triggers
                  </Button>
                </div>
              </section>
            </>
          )}
        </div>
      ) : null}

      {subTab === "budget" ? (
        <BudgetSection
          workspace={workspace}
          repositories={repositories}
          onNotify={onNotify}
          canOperate={canOperate}
          onChanged={() => void load()}
        />
      ) : null}

      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        <DialogContent className="max-w-lg" data-testid="provider-connect-dialog">
          <DialogHeader>
            <div className="flex items-start gap-3">
              {activePreset ? (
                <ProviderLogo slug={activePreset.logo} tone={activePreset.accentTone} size="lg" />
              ) : null}
              <div className="min-w-0">
                <DialogTitle>{activePreset ? `Connect ${activePreset.name}` : "Connect an AI provider"}</DialogTitle>
                <DialogDescription>
                  {activePreset
                    ? activePreset.docHint
                    : "Paste an API key or base URL. Detection stays offline; keys are only sent to the URL below after you press Test or Save."}
                </DialogDescription>
              </div>
            </div>
          </DialogHeader>

          <div className="grid gap-3 sm:grid-cols-2">
            {!activePreset ? (
              <div className="sm:col-span-2">
                <Label htmlFor="prov-paste">Quick paste (API key or URL)</Label>
                <Input
                  id="prov-paste"
                  value={pasteInput}
                  onChange={(e) => void detectPaste(e.target.value)}
                  placeholder="sk-... / sk-ant-... / sk-or-... / AIza... / http://127.0.0.1:11434"
                  className="mt-1 font-mono text-xs"
                  disabled={!canOperate}
                />
              </div>
            ) : null}
            <div>
              <Label htmlFor="prov-name">Display name</Label>
              <Input
                id="prov-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Primary OpenAI"
                className="mt-1"
                disabled={!canOperate}
              />
            </div>
            <div>
              <Label htmlFor="prov-protocol">Protocol</Label>
              <div className="mt-1">
                <SelectField id="prov-protocol" value={protocol} onChange={(e) => setProtocol(e.target.value)} disabled={!canOperate}>
                  {PROTOCOL_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </SelectField>
              </div>
            </div>
            <div className="sm:col-span-2">
              <Label htmlFor="prov-url">Endpoint URL</Label>
              <Input
                id="prov-url"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
                placeholder="https://api.openai.com/v1/chat/completions"
                className="mt-1 font-mono text-xs"
                disabled={!canOperate}
              />
            </div>
            <div>
              <Label htmlFor="prov-key">API key (write-only)</Label>
              <Input
                id="prov-key"
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={activePreset?.keyPlaceholder ?? "Optional for local Ollama"}
                className="mt-1 font-mono text-xs"
                disabled={!canOperate}
              />
            </div>
            <div>
              <Label htmlFor="prov-model">Default model (optional)</Label>
              <Input
                id="prov-model"
                value={modelId}
                onChange={(e) => setModelId(e.target.value)}
                placeholder="gpt-4.1-mini or qwen2.5-coder:32b"
                className="mt-1 font-mono text-xs"
                disabled={!canOperate}
              />
            </div>
            <div className="flex flex-wrap items-center gap-4 pt-1 sm:col-span-2">
              <label className="inline-flex cursor-pointer items-center gap-2 text-[13px] text-ink">
                <Checkbox checked={freeOnly} onCheckedChange={setFreeOnly} disabled={!canOperate} aria-label="Zero-price models only" />
                Zero-price models only
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-[13px] text-ink">
                <Checkbox checked={allowPrivateHttp} onCheckedChange={setAllowPrivateHttp} disabled={!canOperate} aria-label="Allow private-LAN HTTP" />
                Allow private-LAN HTTP
              </label>
            </div>
            {activePreset?.id === "openrouter" ? (
              <p className="text-[12px] leading-relaxed text-ink-subtle sm:col-span-2">
                OpenRouter works best with zero-price models during trials. Add a fallback provider after connecting to route around rate limits.
              </p>
            ) : null}
          </div>

          {testResult ? (
            <Alert variant={testResult.ok ? "ok" : "danger"}>
              {testResult.msg}
              {testResult.models && testResult.models.length > 0 ? (
                <div className="mt-1 flex flex-wrap gap-1.5">
                  {testResult.models.map((m) => (
                    <button
                      key={m}
                      type="button"
                      onClick={() => setModelId(m)}
                      className="cursor-pointer rounded border border-line bg-surface px-1.5 py-0.5 font-mono text-[11px] text-ink hover:bg-surface-hover"
                    >
                      {m}
                    </button>
                  ))}
                </div>
              ) : null}
            </Alert>
          ) : null}

          <div className="mt-2 flex flex-wrap items-center justify-end gap-2">
            <Button variant="ghost" size="sm" onClick={() => setModalOpen(false)}>
              Cancel
            </Button>
            <Button variant="outline" size="sm" onClick={() => void testConnection()} disabled={busy || !canOperate}>
              <Zap className="size-3.5" /> Test connection
            </Button>
            <Button size="sm" onClick={() => void saveProvider()} disabled={busy || !canOperate}>
              <Plus className="size-3.5" /> Save provider
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
