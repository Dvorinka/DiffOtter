import React, { useCallback, useEffect, useState } from "react";
import { ArrowDown, ArrowUp, GripVertical, Laptop, Plus, Trash2, Zap } from "lucide-react";
import {
  api,
  type ProviderModelRecord,
  type ProviderRecord,
  type ProviderRoutingRule,
} from "@/api/client";
import { EmptyState, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Alert, Input, Label, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

interface ProvidersSectionProps {
  workspace: string;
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

export function ProvidersSection({
  workspace,
  onNotify,
  canOperate,
}: ProvidersSectionProps): React.ReactElement {
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [routing, setRouting] = useState<ProviderRoutingRule[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [modelsByProv, setModelsByProv] = useState<Record<string, ProviderModelRecord[]>>({});
  const [expandedProv, setExpandedProv] = useState("");

  // One-paste connect form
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
      setPasteInput("");
      setName("");
      setBaseUrl("");
      setApiKey("");
      setModelId("");
      setTestResult(null);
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

  return (
    <div className="flex flex-col gap-5" data-testid="settings-providers">
      {error ? <Alert variant="danger">{error}</Alert> : null}

      {/* One-paste connect */}
      <section className="panel p-4">
        <PanelHead
          title="Connect an AI provider"
          hint="Paste an API key or base URL. Detection stays offline; your key is only sent to the URL shown below after you press Test or Save."
        >
          <Button variant="outline" size="sm" onClick={() => void scanLocal()} disabled={busy || !canOperate}>
            <Laptop className="size-3.5" /> Detect local
          </Button>
        </PanelHead>

        {localDetected.length > 0 ? (
          <div className="mt-3 flex flex-wrap gap-2">
            {localDetected.map((loc) => (
              <Button
                key={loc.baseUrl}
                variant="secondary"
                size="sm"
                onClick={() => {
                  setName(loc.name);
                  setProtocol(loc.protocol);
                  setBaseUrl(loc.baseUrl);
                  if (loc.models[0]) setModelId(loc.models[0]);
                }}
              >
                Use {loc.name} ({loc.models.length} models)
              </Button>
            ))}
          </div>
        ) : null}

        <div className="mt-3 grid gap-3 sm:grid-cols-2">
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
          <div>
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
              placeholder="Optional for local Ollama"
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
          <div className="flex flex-wrap items-center gap-4 pt-5">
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
          <div className="mt-3">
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
          </div>
        ) : null}

        <div className="mt-4 flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void testConnection()} disabled={busy || !canOperate}>
            <Zap className="size-3.5" /> Test connection
          </Button>
          <Button size="sm" onClick={() => void saveProvider()} disabled={busy || !canOperate}>
            <Plus className="size-3.5" /> Save provider
          </Button>
        </div>
      </section>

      {/* Ordered failover chain */}
      <section className="panel p-4">
        <PanelHead
          title="Ordered failover chain"
          hint="DiffOtter tries providers from top to bottom on timeouts, 429s, 5xx, auth errors, invalid JSON, or context limits. Changes apply without restart."
        >
          <SelectField aria-label="Step override" value={stepPick} onChange={(e) => setStepPick(e.target.value)}>
            <option value="first_read">Step: first read</option>
            <option value="second_look">Step: second look</option>
            <option value="summary">Step: summary</option>
            <option value="comment_reply">Step: comment reply</option>
          </SelectField>
        </PanelHead>

        {activeStepRule && activeStepRule.providerIds.length > 0 ? (
          <p className="mt-2 text-[12px] text-ink-subtle">
            Custom start for <span className="font-mono">{stepPick}</span>: {activeStepRule.providerIds.join(" -> ")}
          </p>
        ) : null}

        {loading && providers.length === 0 ? (
          <Skeleton className="mt-3 h-32 w-full" />
        ) : providers.length === 0 ? (
          <EmptyState title="No providers configured">
            Deterministic local analysis always runs offline. Add any provider above to enable AI review passes.
          </EmptyState>
        ) : (
          <ul className="mt-3 flex flex-col gap-2">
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
                        <Button variant="ghost" size="sm" onClick={() => void promoteFirstForStep(p.id)}>
                          Start {stepPick}
                        </Button>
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
        )}
      </section>
    </div>
  );
}
