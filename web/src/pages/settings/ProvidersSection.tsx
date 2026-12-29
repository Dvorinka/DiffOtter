import React, { useCallback, useEffect, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  GripVertical,
  Laptop,
  Plus,
  Trash2,
  Zap,
} from "lucide-react";
import {
  api,
  type ProviderModelRecord,
  type ProviderRecord,
  type ProviderRoutingRule,
  type Repository,
} from "@/api/client";
import { EmptyState, PanelHead, UnderlineTabs } from "@/components/Page";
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
import { PROVIDER_PRESETS, type ProviderPreset } from "@/lib/providerPresets";
import { cn } from "@/lib/utils";
import { BudgetSection } from "@/pages/settings/BudgetSection";

interface ProvidersSectionProps {
  workspace: string;
  repositories: Repository[];
  initialSubTab?: "providers" | "routing" | "budget";
  onSubTabChange?: (tab: "providers" | "routing" | "budget") => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

const PROTOCOL_OPTIONS = [
  { value: "openai_chat", label: "OpenAI chat completions" },
  { value: "openai_responses", label: "OpenAI responses" },
  { value: "anthropic", label: "Anthropic messages" },
  { value: "gemini", label: "Google Gemini" },
  { value: "ollama", label: "Ollama (local)" },
  { value: "local_command", label: "Local command" },
];

function badgeToneClass(tone: ProviderPreset["accentTone"]): string {
  if (tone === "ok") return "border-ok-border bg-ok-soft text-ok";
  if (tone === "amber") return "border-amber-border bg-amber-soft text-amber-ink";
  if (tone === "info") return "border-line-strong bg-surface-inset text-ink-muted";
  return "border-line-strong bg-surface text-ink";
}

export function ProvidersSection({
  workspace,
  repositories,
  initialSubTab = "providers",
  onSubTabChange,
  onNotify,
  canOperate,
}: ProvidersSectionProps): React.ReactElement {
  const [subTab, setSubTab] = useState<"providers" | "routing" | "budget">(initialSubTab);
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [routing, setRouting] = useState<ProviderRoutingRule[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [modelsByProv, setModelsByProv] = useState<Record<string, ProviderModelRecord[]>>({});
  const [expandedProv, setExpandedProv] = useState("");

  // Connect modal state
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
  const [stepPick, setStepPick] = useState("first_read");

  useEffect(() => {
    setSubTab(initialSubTab);
  }, [initialSubTab]);

  const handleSubTab = (next: "providers" | "routing" | "budget") => {
    setSubTab(next);
    onSubTabChange?.(next);
  };

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [p, r] = await Promise.all([api.listProviders(workspace), api.listProviderRouting(workspace)]);
      setProviders(p.providers);
      setRouting(r.rules);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load providers");
    } finally {
      setLoading(false);
    }
  }, [workspace]);

  useEffect(() => {
    void load();
  }, [load]);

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
      onNotify("Updated fallback order.", "ok");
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
      onNotify("Updated fallback order.", "ok");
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

  async function promoteFirstForStep(providerId: string) {
    const rest = providers.map((p) => p.id).filter((id) => id !== providerId);
    try {
      await api.saveProviderRouting({ step: stepPick, providerIds: [providerId, ...rest] }, workspace);
      onNotify(`Set ${stepPick} to start with selected provider.`, "ok");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to save step routing", "error");
    }
  }

  const activeStepRule = routing.find((r) => r.step === stepPick && !r.repositoryId);
  const mainPresets = PROVIDER_PRESETS.filter((p) => p.group === "provider");
  const customPresets = PROVIDER_PRESETS.filter((p) => p.group === "custom");

  return (
    <div className="flex flex-col gap-5" data-testid="settings-providers">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-[18px] font-semibold tracking-[-0.015em] text-ink">AI providers</h2>
          <p className="mt-0.5 text-[13px] text-ink-muted">
            Connect any provider across six protocols, choose failover order per step, and cap monthly spend. Your keys stay sealed on your host.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void scanLocal()} disabled={busy || !canOperate}>
            <Laptop className="size-3.5" /> Detect local
          </Button>
          <Button variant="outline" size="sm" onClick={() => handleSubTab("routing")}>
            Configure routing
          </Button>
        </div>
      </div>

      <UnderlineTabs
        label="AI providers view"
        value={subTab}
        onChange={handleSubTab}
        options={[
          { value: "providers", label: "Providers", count: providers.length, testId: "providers-tab-list" },
          { value: "routing", label: "Routing & failover", testId: "providers-tab-routing" },
          { value: "budget", label: "Budget", testId: "providers-tab-budget" },
        ]}
      />

      {error ? <Alert variant="danger">{error}</Alert> : null}

      {subTab === "providers" ? (
        <div className="flex flex-col gap-5">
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

          {/* Active connected providers */}
          {loading && providers.length === 0 ? (
            <Skeleton className="h-28 w-full" />
          ) : providers.length > 0 ? (
            <section className="panel overflow-hidden">
              <PanelHead
                title={`Connected providers (${providers.length})`}
                hint="Tried top to bottom during reviews. Changes take effect immediately without restart."
              >
                <Button variant="outline" size="sm" onClick={() => openPresetModal(null)} disabled={!canOperate}>
                  <Plus className="size-3.5" /> Paste key or URL
                </Button>
              </PanelHead>
              <ul className="flex flex-col gap-2 p-4">
                {providers.map((p, idx) => (
                  <li
                    key={p.id}
                    draggable={canOperate}
                    onDragStart={() => setDragId(p.id)}
                    onDragOver={(e) => e.preventDefault()}
                    onDrop={() => void handleDrop(p.id)}
                    className={cn(
                      "rounded-[10px] border border-line bg-surface p-3 transition-colors",
                      dragId === p.id && "border-ink opacity-70",
                    )}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="flex min-w-0 items-center gap-2.5">
                        <GripVertical className="size-4 shrink-0 text-ink-subtle" aria-hidden />
                        <span className="font-mono text-[12px] font-semibold text-ink-subtle">#{idx + 1}</span>
                        <div className="min-w-0">
                          <p className="truncate text-[14px] font-semibold text-ink">{p.name}</p>
                          <p className="truncate font-mono text-[11.5px] text-ink-subtle">
                            {p.protocol} | {p.baseUrl || "local command"}
                            {p.keySet ? ` | key ${p.keyHint || "set"}` : ""}
                            {p.freeOnly ? " | zero-price only" : ""}
                          </p>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Button variant="ghost" size="sm" onClick={() => void toggleModels(p.id)}>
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
                            <Button variant="outline" size="sm" onClick={() => void toggleEnabled(p)}>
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
                      <div className="mt-3 border-t border-line pt-2 text-[12px]">
                        {(modelsByProv[p.id] ?? []).length === 0 ? (
                          <p className="text-ink-subtle">No models recorded for this provider yet.</p>
                        ) : (
                          <ul className="divide-y divide-line">
                            {(modelsByProv[p.id] ?? []).map((m) => (
                              <li key={m.modelId} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
                                <span className="font-mono text-ink">{m.modelId}</span>
                                <span className="font-mono text-ink-subtle">
                                  {m.inputPricePer1m !== undefined && m.outputPricePer1m !== undefined
                                    ? `$${m.inputPricePer1m}/$${m.outputPricePer1m} per 1M`
                                    : "price unknown"}
                                  {m.priceSource ? ` (${m.priceSource})` : ""}
                                </span>
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>
                    ) : null}
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {/* Predefined Ready-to-Use Provider Catalog */}
          <section className="panel p-4 sm:p-5" data-testid="provider-preset-catalog">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <h3 className="text-[15px] font-semibold text-ink">
                  {providers.length === 0 ? "Connect your first provider" : "Add another provider"}
                </h3>
                <p className="mt-0.5 text-[12.5px] text-ink-muted">
                  Pick a ready-to-use provider below or paste any API key or endpoint URL. Deterministic checks always work offline.
                </p>
              </div>
              <Button size="sm" onClick={() => openPresetModal(null)} disabled={!canOperate}>
                <Plus className="size-3.5" /> Quick paste key
              </Button>
            </div>

            <div className="mt-5">
              <p className="mb-2.5 text-[11px] font-semibold uppercase tracking-[0.06em] text-ink-subtle">
                Providers
              </p>
              <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                {mainPresets.map((preset) => (
                  <button
                    key={preset.id}
                    type="button"
                    data-testid={`preset-${preset.id}`}
                    disabled={!canOperate}
                    onClick={() => openPresetModal(preset)}
                    className="provider-tile flex cursor-pointer items-center gap-3 p-3 text-left disabled:opacity-60"
                  >
                    <span
                      className={cn(
                        "inline-flex size-8 shrink-0 items-center justify-center rounded-lg border font-mono text-[11px] font-semibold",
                        badgeToneClass(preset.accentTone),
                      )}
                    >
                      {preset.badge}
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate text-[13.5px] font-semibold text-ink">{preset.name}</span>
                      <span className="block truncate text-[11.5px] text-ink-subtle">{preset.subtitle}</span>
                    </span>
                  </button>
                ))}
              </div>
            </div>

            <div className="mt-5">
              <p className="mb-2.5 text-[11px] font-semibold uppercase tracking-[0.06em] text-ink-subtle">
                Custom &amp; Enterprise
              </p>
              <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                {customPresets.map((preset) => (
                  <button
                    key={preset.id}
                    type="button"
                    data-testid={`preset-${preset.id}`}
                    disabled={!canOperate}
                    onClick={() => openPresetModal(preset)}
                    className="provider-tile flex cursor-pointer items-center gap-3 p-3 text-left disabled:opacity-60"
                  >
                    <span
                      className={cn(
                        "inline-flex size-8 shrink-0 items-center justify-center rounded-lg border font-mono text-[11px] font-semibold",
                        badgeToneClass(preset.accentTone),
                      )}
                    >
                      {preset.badge}
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate text-[13.5px] font-semibold text-ink">{preset.name}</span>
                      <span className="block truncate text-[11.5px] text-ink-subtle">{preset.subtitle}</span>
                    </span>
                  </button>
                ))}
              </div>
            </div>
          </section>
        </div>
      ) : null}

      {subTab === "routing" ? (
        <section className="panel overflow-hidden">
          <PanelHead
            title="Ordered failover chain"
            hint="DiffOtter tries providers from top to bottom on timeouts, 429s, 5xx, auth errors, invalid JSON, or context limits. Zero restarts needed."
          >
            <SelectField aria-label="Step override" value={stepPick} onChange={(e) => setStepPick(e.target.value)}>
              <option value="first_read">Step: first read</option>
              <option value="second_look">Step: second look</option>
              <option value="summary">Step: summary</option>
              <option value="comment_reply">Step: comment reply</option>
            </SelectField>
          </PanelHead>

          <div className="p-4 sm:p-5">
            {activeStepRule && activeStepRule.providerIds.length > 0 ? (
              <p className="mb-3 text-[12px] text-ink-subtle">
                Custom start for <span className="font-mono">{stepPick}</span>: {activeStepRule.providerIds.join(" -> ")}
              </p>
            ) : null}

            {providers.length === 0 ? (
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
            ) : (
              <ul className="flex flex-col gap-2">
                {providers.map((p, idx) => (
                  <li
                    key={p.id}
                    className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-line bg-surface p-3"
                  >
                    <div className="min-w-0">
                      <p className="text-[13.5px] font-semibold text-ink">
                        <span className="mr-2 font-mono text-ink-subtle">#{idx + 1}</span>
                        {p.name}
                      </p>
                      <p className="font-mono text-[11.5px] text-ink-subtle">
                        {p.protocol} | {p.enabled ? "active" : "disabled"}
                      </p>
                    </div>
                    {canOperate ? (
                      <Button variant="outline" size="sm" onClick={() => void promoteFirstForStep(p.id)}>
                        Start {stepPick}
                      </Button>
                    ) : null}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </section>
      ) : null}

      {subTab === "budget" ? (
        <BudgetSection
          workspace={workspace}
          repositories={repositories}
          onNotify={onNotify}
          canOperate={canOperate}
        />
      ) : null}

      {/* Connect Provider Dialog */}
      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        <DialogContent className="max-w-lg" data-testid="provider-connect-dialog">
          <DialogHeader>
            <DialogTitle>{activePreset ? `Connect ${activePreset.name}` : "Connect an AI provider"}</DialogTitle>
            <DialogDescription>
              {activePreset
                ? activePreset.docHint
                : "Paste an API key or base URL. Detection stays offline; keys are only sent to the URL below after you press Test or Save."}
            </DialogDescription>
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
