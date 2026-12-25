import React, { useCallback, useEffect, useState } from "react";
import {
  Check,
  CloudCog,
  CloudOff,
  Loader2,
  Save,
  ShieldCheck,
  Sparkles,
  Trash2,
  Upload,
} from "lucide-react";
import type {
  ClearSecrets,
  RetentionPruneResponse,
  SetupCheck,
  SetupConfig,
  SetupConfigUpdate,
  SetupVerifyResponse,
} from "@/api/client";
import { api } from "@/api/client";
import { PageHead, PanelHead } from "@/components/Page";
import { SovereigntyPanel } from "@/components/SovereigntyPanel";
import { Button } from "@/components/ui/button";
import { Alert, Input, Label, SelectField, Textarea } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

const EMPTY_CONFIG: SetupConfig = {
  providerUrl: "",
  providerModel: "",
  providerAllowPrivateHttp: false,
  fallbackModels: [],
  fallbackProviderUrl: "",
  supportProvider: "",
  supportUrl: "",
  supportModel: "",
  supportAllowPrivateHttp: false,
  supportZdr: true,
  supportProviderOnly: [],
  githubAppId: "",
  githubApiBaseUrl: "",
  githubInstallationId: 0,
  dsn: "",
  apiBaseUrl: "",
  publishEnabled: false,
  autoPublishMode: "off",
  providerApiKeySet: false,
  fallbackProviderApiKeySet: false,
  supportApiKeySet: false,
  githubAppPrivateKeySet: false,
  githubWebhookSecretSet: false,
  apiTokenSet: false,
  dsnSet: false,
  configFile: ".diffotter.config.json",
};

const EMPTY_SECRETS = {
  providerApiKey: "",
  fallbackProviderApiKey: "",
  supportApiKey: "",
  githubAppPrivateKey: "",
  githubWebhookSecret: "",
  apiToken: "",
  dsn: "",
};

const EMPTY_CLEARS: Required<ClearSecrets> = {
  providerApiKey: false,
  fallbackProviderApiKey: false,
  supportApiKey: false,
  githubAppPrivateKey: false,
  githubWebhookSecret: false,
  apiToken: false,
  dsn: false,
};

const PROVIDER_PRESETS = [
  {
    id: "ollama",
    label: "Ollama",
    url: "http://127.0.0.1:11434/v1/chat/completions",
    model: "qwen2.5-coder:32b",
  },
  {
    id: "vllm",
    label: "vLLM",
    url: "http://127.0.0.1:8000/v1/chat/completions",
    model: "Qwen/Qwen2.5-Coder-32B-Instruct",
  },
  {
    id: "openrouter",
    label: "OpenRouter",
    url: "https://openrouter.ai/api/v1/chat/completions",
    model: "openrouter/auto",
  },
] as const;

const JEV_PRESET = {
  provider: "jev",
  url: "https://openrouter.ai/api/v1/decisions",
  model: "typesafe/jev-1.14",
} as const;

const STATUS_STYLE: Record<SetupCheck["status"], string> = {
  ok: "border-seg-done/40 bg-seg-done/10 text-seg-done",
  warn: "border-amber-brand/40 bg-amber-brand/10 text-amber-brand",
  fail: "border-danger/40 bg-danger/10 text-danger",
};

export function SetupPage({
  mode,
  onNotify,
}: {
  mode?: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}): React.ReactElement {
  const [cfg, setCfg] = useState<SetupConfig>(EMPTY_CONFIG);
  const [secrets, setSecrets] = useState(EMPTY_SECRETS);
  const [clears, setClears] = useState<Required<ClearSecrets>>(EMPTY_CLEARS);
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);
  const [verifying, setVerifying] = useState(false);
  const [result, setResult] = useState<SetupVerifyResponse | null>(null);
  const [error, setError] = useState<string>("");

  const [olderThan, setOlderThan] = useState("30d");
  const [pruneConfirm, setPruneConfirm] = useState(false);
  const [pruning, setPruning] = useState(false);
  const [pruneResult, setPruneResult] = useState<RetentionPruneResponse | null>(null);
  const [pruneError, setPruneError] = useState("");

  const isPostgres = mode === "postgres";

  const load = useCallback(async () => {
    setLoaded(false);
    try {
      const res = await api.getSetup();
      setCfg({
        ...EMPTY_CONFIG,
        ...res,
        fallbackModels: res.fallbackModels ?? [],
        supportProviderOnly: res.supportProviderOnly ?? [],
        supportZdr: res.supportZdr ?? true,
      });
      // Keep secret inputs empty on load so operators never submit redacted placeholders by mistake.
      setSecrets(EMPTY_SECRETS);
      setClears(EMPTY_CLEARS);
      setLoaded(true);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load config");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const setField = <K extends keyof SetupConfig>(key: K, value: SetupConfig[K]) =>
    setCfg((c) => ({ ...c, [key]: value }));

  const setSecret = (key: keyof typeof EMPTY_SECRETS, value: string) => {
    setSecrets((s) => ({ ...s, [key]: value }));
    if (value.trim()) {
      setClears((c) => ({ ...c, [key]: false }));
    }
  };

  const toggleClear = (key: keyof Required<ClearSecrets>) => {
    setClears((c) => {
      const next = !c[key];
      if (next) {
        setSecrets((s) => ({ ...s, [key]: "" }));
      }
      return { ...c, [key]: next };
    });
  };

  const handlePEMUpload = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const text = typeof reader.result === "string" ? reader.result : "";
      if (!text.includes("-----BEGIN")) {
        setError("Selected file does not look like a PEM private key.");
        return;
      }
      setError("");
      setSecret("githubAppPrivateKey", text);
      onNotify(`Loaded ${file.name} into form (click Save to persist)`, "ok");
    };
    reader.onerror = () => {
      setError("Could not read the selected key file.");
    };
    reader.readAsText(file);
    e.target.value = "";
  };

  const verify = useCallback(async () => {
    setVerifying(true);
    setResult(null);
    try {
      const res = await api.verifySetup();
      setResult(res);
      if (res.healthy) {
        onNotify("Setup verified: provider, GitHub App, and database checks passed", "ok");
      } else {
        onNotify("Setup has failed checks", "error");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Verify failed");
    } finally {
      setVerifying(false);
    }
  }, [onNotify]);

  const save = useCallback(async () => {
    setSaving(true);
    setError("");
    try {
      const body: SetupConfigUpdate = {
        providerUrl: cfg.providerUrl,
        providerModel: cfg.providerModel,
        providerAllowPrivateHttp: cfg.providerAllowPrivateHttp,
        fallbackModels: cfg.fallbackModels,
        fallbackProviderUrl: cfg.fallbackProviderUrl,
        supportProvider: cfg.supportProvider,
        supportUrl: cfg.supportUrl,
        supportModel: cfg.supportModel,
        supportAllowPrivateHttp: cfg.supportAllowPrivateHttp,
        supportZdr: cfg.supportZdr,
        supportProviderOnly: cfg.supportProviderOnly ?? [],
        githubAppId: cfg.githubAppId,
        githubApiBaseUrl: cfg.githubApiBaseUrl,
        githubInstallationId: cfg.githubInstallationId,
        dsn: secrets.dsn,
        apiBaseUrl: cfg.apiBaseUrl,
        publishEnabled: cfg.publishEnabled,
        autoPublishMode: cfg.autoPublishMode,
        clearSecrets: clears,
      };
      if (secrets.providerApiKey.trim()) body.providerApiKey = secrets.providerApiKey;
      if (secrets.fallbackProviderApiKey.trim()) body.fallbackProviderApiKey = secrets.fallbackProviderApiKey;
      if (secrets.supportApiKey.trim()) body.supportApiKey = secrets.supportApiKey;
      if (secrets.githubAppPrivateKey.trim()) body.githubAppPrivateKey = secrets.githubAppPrivateKey;
      if (secrets.githubWebhookSecret.trim()) body.githubWebhookSecret = secrets.githubWebhookSecret;
      if (secrets.apiToken.trim()) body.apiToken = secrets.apiToken;

      await api.putSetup(body);
      onNotify(`Config saved to ${cfg.configFile || ".diffotter.config.json"}`, "ok");
      await load();
      void verify();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Save failed");
    } finally {
      setSaving(false);
    }
  }, [cfg, secrets, clears, load, onNotify, verify]);

  const runPrune = useCallback(
    async (apply: boolean) => {
      setPruning(true);
      setPruneError("");
      setPruneResult(null);
      try {
        const res = await api.pruneRetention(olderThan.trim(), apply);
        setPruneResult(res);
        if (apply) {
          setPruneConfirm(false);
          onNotify(`Pruned ${res.deliveriesCount} deliveries and cleared ${res.patchesCleared} old patches`, "ok");
        } else {
          onNotify(`Dry run matched ${res.deliveriesCount} deliveries and ${res.patchesCleared} old patches`, "ok");
        }
      } catch (err) {
        setPruneError(err instanceof Error ? err.message : "Retention prune failed");
      } finally {
        setPruning(false);
      }
    },
    [olderThan, onNotify],
  );

  return (
    <div className="flex flex-col gap-6" data-testid="setup-page">
      <PageHead
        title="Setup"
        children="Point DiffOtter at any OpenAI-compatible endpoint you control: Ollama, vLLM, llama.cpp, a self-hosted proxy, or OpenRouter. Register a GitHub App and connect Postgres. Save once and the CLI and web UI share the same config file without env vars."
        actions={
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" onClick={() => void load()} disabled={!loaded} data-testid="setup-reload">
              Reload
            </Button>
            <Button variant="outline" size="sm" onClick={() => void verify()} disabled={verifying} data-testid="setup-verify">
              {verifying ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <ShieldCheck className="size-3.5" />
              )}
              Verify
            </Button>
            <Button size="sm" onClick={() => void save()} disabled={saving || !loaded} data-testid="setup-save">
              {saving ? <Loader2 className="size-3.5 animate-spin" /> : <Save className="size-3.5" />}
              Save
            </Button>
          </div>
        }
      />

      {error ? (
        <Alert variant="danger" data-testid="setup-error">
          <p>{error}</p>
          <p className="text-[13px] text-ink-muted">Fix the highlighted field, then choose Save or Verify to try again.</p>
        </Alert>
      ) : null}

      <SovereigntyPanel compact />

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel flex flex-col" data-testid="setup-provider-panel">
          <PanelHead title="AI provider" hint="Any OpenAI-compatible endpoint you control: Ollama, vLLM, llama.cpp, a self-hosted proxy, or OpenRouter.">
            <CloudCog className="size-4 shrink-0 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="flex flex-wrap items-center gap-1.5" data-testid="setup-provider-presets">
              <span className="text-[11px] font-medium uppercase tracking-wide text-ink-subtle">Quick fill</span>
              {PROVIDER_PRESETS.map((preset) => (
                <Button
                  key={preset.id}
                  type="button"
                  variant="outline"
                  size="sm"
                  data-testid={`setup-provider-preset-${preset.id}`}
                  onClick={() => {
                    setField("providerUrl", preset.url);
                    setField("providerModel", preset.model);
                  }}
                >
                  {preset.label}
                </Button>
              ))}
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-provider-url">Provider URL</Label>
              <Input
                id="setup-provider-url"
                data-testid="setup-provider-url"
                value={cfg.providerUrl}
                onChange={(e) => setField("providerUrl", e.target.value)}
                placeholder="http://127.0.0.1:11434/v1/chat/completions"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-provider-model">Model</Label>
              <Input
                id="setup-provider-model"
                data-testid="setup-provider-model"
                value={cfg.providerModel}
                onChange={(e) => setField("providerModel", e.target.value)}
                placeholder="qwen2.5-coder:32b"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <SecretLabel
                htmlFor="setup-provider-key"
                label="API key (never printed)"
                isSet={cfg.providerApiKeySet}
                clearing={clears.providerApiKey}
                onToggleClear={() => toggleClear("providerApiKey")}
              />
              <Input
                id="setup-provider-key"
                data-testid="setup-provider-key"
                type="password"
                disabled={clears.providerApiKey}
                value={secrets.providerApiKey}
                onChange={(e) => setSecret("providerApiKey", e.target.value)}
                placeholder={cfg.providerApiKeySet ? "Leave blank to keep existing" : "Optional for local servers"}
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-fallback-models">Fallback models</Label>
              <Textarea
                id="setup-fallback-models"
                data-testid="setup-fallback-models"
                value={(cfg.fallbackModels ?? []).join(", ")}
                onChange={(e) =>
                  setField(
                    "fallbackModels",
                    e.target.value.split(",").map((s) => s.trim()).filter(Boolean),
                  )
                }
                placeholder="llama3.3:70b, qwen2.5-coder:14b"
              />
              <p className="text-[12px] text-ink-subtle">Comma-separated fallback models tried when the primary fails.</p>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-fallback-url">Fallback URL</Label>
                <Input
                  id="setup-fallback-url"
                  data-testid="setup-fallback-url"
                  value={cfg.fallbackProviderUrl}
                  onChange={(e) => setField("fallbackProviderUrl", e.target.value)}
                  placeholder="http://127.0.0.1:11434/v1/chat/completions"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <SecretLabel
                  htmlFor="setup-fallback-key"
                  label="Fallback key"
                  isSet={cfg.fallbackProviderApiKeySet}
                  clearing={clears.fallbackProviderApiKey}
                  onToggleClear={() => toggleClear("fallbackProviderApiKey")}
                />
                <Input
                  id="setup-fallback-key"
                  data-testid="setup-fallback-key"
                  type="password"
                  disabled={clears.fallbackProviderApiKey}
                  value={secrets.fallbackProviderApiKey}
                  onChange={(e) => setSecret("fallbackProviderApiKey", e.target.value)}
                  placeholder={cfg.fallbackProviderApiKeySet ? "Leave blank to keep existing" : "Separate key if host differs"}
                  autoComplete="off"
                />
              </div>
            </div>
            <label className="flex items-start gap-2 text-[13px] text-ink-muted">
              <input
                type="checkbox"
                data-testid="setup-allow-private-http"
                checked={cfg.providerAllowPrivateHttp}
                onChange={(e) => setField("providerAllowPrivateHttp", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>
                Allow plain HTTP to private LAN IPs (operator-controlled endpoints only; link-local/metadata still rejected)
              </span>
            </label>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-support-panel">
          <PanelHead
            title="Supporting decision model (optional)"
            hint="Advisory only - never suppresses findings, changes severity, or changes the verdict. Unset means zero support requests."
          >
            <ShieldCheck className="size-4 shrink-0 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] font-medium uppercase tracking-wide text-ink-subtle">Quick fill</span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                data-testid="setup-support-preset-jev"
                onClick={() => {
                  setField("supportProvider", JEV_PRESET.provider);
                  setField("supportUrl", JEV_PRESET.url);
                  setField("supportModel", JEV_PRESET.model);
                }}
              >
                OpenRouter Jev (typesafe/jev-1.14)
              </Button>
            </div>
            <p className="text-[12px] text-ink-subtle">
              Assessments are advisory only - they never suppress findings or change the verdict.
            </p>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-support-url">Support URL</Label>
              <Input
                id="setup-support-url"
                data-testid="setup-support-url"
                value={cfg.supportUrl}
                onChange={(e) => setField("supportUrl", e.target.value)}
                placeholder="https://openrouter.ai/api/v1/decisions"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-support-model">Support model</Label>
              <Input
                id="setup-support-model"
                data-testid="setup-support-model"
                value={cfg.supportModel}
                onChange={(e) => setField("supportModel", e.target.value)}
                placeholder="typesafe/jev-1.14"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <SecretLabel
                htmlFor="setup-support-key"
                label="Support API key (never printed)"
                isSet={cfg.supportApiKeySet}
                clearing={clears.supportApiKey}
                onToggleClear={() => toggleClear("supportApiKey")}
              />
              <Input
                id="setup-support-key"
                data-testid="setup-support-key"
                type="password"
                disabled={clears.supportApiKey}
                value={secrets.supportApiKey}
                onChange={(e) => setSecret("supportApiKey", e.target.value)}
                placeholder={cfg.supportApiKeySet ? "Leave blank to keep existing" : "Optional for self-hosted endpoints"}
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-support-provider-only">Provider allowlist</Label>
              <Input
                id="setup-support-provider-only"
                data-testid="setup-support-provider-only"
                value={(cfg.supportProviderOnly ?? []).join(", ")}
                onChange={(e) =>
                  setField(
                    "supportProviderOnly",
                    e.target.value.split(",").map((s) => s.trim()).filter(Boolean),
                  )
                }
                placeholder="typesafe, typesafe/zdr"
                autoComplete="off"
              />
              <p className="text-[12px] text-ink-subtle">
                Optional comma-separated allowlist. OpenRouter Jev requires TypeSafe or TypeSafe ZDR to be listed.
              </p>
            </div>
            <label className="flex items-start gap-2 text-[13px] text-ink-muted">
              <input
                type="checkbox"
                data-testid="setup-support-zdr"
                checked={cfg.supportZdr}
                onChange={(e) => setField("supportZdr", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>Strict ZDR routing (send only zero-data-retention provider routing for OpenRouter Jev)</span>
            </label>
            <label className="flex items-start gap-2 text-[13px] text-ink-muted">
              <input
                type="checkbox"
                data-testid="setup-support-allow-private-http"
                checked={cfg.supportAllowPrivateHttp}
                onChange={(e) => setField("supportAllowPrivateHttp", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>Allow plain HTTP for support endpoint on private LAN IPs (link-local/metadata still rejected)</span>
            </label>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-github-panel">
          <PanelHead title="GitHub App" hint="Least privilege: read-only for shadow mode. Add checks/pull_requests write before publishing.">
            <ShieldCheck className="size-4 shrink-0 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-app-id">App ID</Label>
                <Input
                  id="setup-gh-app-id"
                  data-testid="setup-gh-app-id"
                  value={cfg.githubAppId}
                  onChange={(e) => setField("githubAppId", e.target.value)}
                  placeholder="123456"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-installation">Installation ID</Label>
                <Input
                  id="setup-gh-installation"
                  data-testid="setup-gh-installation"
                  value={String(cfg.githubInstallationId || "")}
                  onChange={(e) => setField("githubInstallationId", Number(e.target.value) || 0)}
                  placeholder="987654321"
                  autoComplete="off"
                />
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <SecretLabel
                  htmlFor="setup-gh-key"
                  label="Private key (inline PEM)"
                  isSet={cfg.githubAppPrivateKeySet}
                  clearing={clears.githubAppPrivateKey}
                  onToggleClear={() => toggleClear("githubAppPrivateKey")}
                />
                <label className="inline-flex cursor-pointer items-center gap-1 rounded border border-line px-2 py-0.5 text-[11px] font-medium text-ink-muted hover:border-line-strong hover:text-ink">
                  <Upload className="size-3" />
                  Load .pem
                  <input
                    type="file"
                    accept=".pem,.key,text/plain"
                    onChange={handlePEMUpload}
                    className="sr-only"
                    data-testid="setup-gh-key-file"
                  />
                </label>
              </div>
              <Textarea
                id="setup-gh-key"
                data-testid="setup-gh-key"
                disabled={clears.githubAppPrivateKey}
                value={secrets.githubAppPrivateKey}
                onChange={(e) => setSecret("githubAppPrivateKey", e.target.value)}
                placeholder={cfg.githubAppPrivateKeySet ? "Leave blank to keep existing" : "-----BEGIN RSA PRIVATE KEY-----"}
                className="min-h-[92px] font-mono text-[12px]"
                autoComplete="off"
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <SecretLabel
                  htmlFor="setup-gh-webhook"
                  label="Webhook secret"
                  isSet={cfg.githubWebhookSecretSet}
                  clearing={clears.githubWebhookSecret}
                  onToggleClear={() => toggleClear("githubWebhookSecret")}
                />
                <Input
                  id="setup-gh-webhook"
                  data-testid="setup-gh-webhook"
                  type="password"
                  disabled={clears.githubWebhookSecret}
                  value={secrets.githubWebhookSecret}
                  onChange={(e) => setSecret("githubWebhookSecret", e.target.value)}
                  placeholder={cfg.githubWebhookSecretSet ? "Leave blank to keep existing" : "random string"}
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-api-base">GitHub API base URL</Label>
                <Input
                  id="setup-gh-api-base"
                  data-testid="setup-gh-api-base"
                  value={cfg.githubApiBaseUrl}
                  onChange={(e) => setField("githubApiBaseUrl", e.target.value)}
                  placeholder="https://api.github.com"
                  autoComplete="off"
                />
              </div>
            </div>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-db-panel">
          <PanelHead title="Database, API, and publishing" hint="Postgres for shadow/webhook persistence. Local and demo modes do not need it.">
            <CloudOff className="size-4 shrink-0 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-1.5">
              <SecretLabel
                htmlFor="setup-dsn"
                label="Postgres DSN"
                isSet={cfg.dsnSet}
                clearing={clears.dsn}
                onToggleClear={() => toggleClear("dsn")}
              />
              <Input
                id="setup-dsn"
                data-testid="setup-dsn"
                disabled={clears.dsn}
                value={secrets.dsn}
                onChange={(e) => setSecret("dsn", e.target.value)}
                placeholder={cfg.dsn || "host=127.0.0.1 port=5434 user=diffotter password=... dbname=diffotter"}
                autoComplete="off"
              />
              {cfg.dsn ? (
                <p className="font-mono text-[11px] text-ink-subtle">Stored: {cfg.dsn}</p>
              ) : null}
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-api-base-url">API base URL</Label>
                <Input
                  id="setup-api-base-url"
                  data-testid="setup-api-base-url"
                  value={cfg.apiBaseUrl}
                  onChange={(e) => setField("apiBaseUrl", e.target.value)}
                  placeholder="http://127.0.0.1:8080"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <SecretLabel
                  htmlFor="setup-api-token"
                  label="API bearer token"
                  isSet={cfg.apiTokenSet}
                  clearing={clears.apiToken}
                  onToggleClear={() => toggleClear("apiToken")}
                />
                <Input
                  id="setup-api-token"
                  data-testid="setup-api-token"
                  type="password"
                  disabled={clears.apiToken}
                  value={secrets.apiToken}
                  onChange={(e) => setSecret("apiToken", e.target.value)}
                  placeholder={cfg.apiTokenSet ? "Leave blank to keep existing" : "Optional for loopback dev"}
                  autoComplete="off"
                />
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-auto-publish">Auto-publish mode</Label>
              <SelectField
                id="setup-auto-publish"
                data-testid="setup-auto-publish"
                value={cfg.autoPublishMode}
                onChange={(e) => setField("autoPublishMode", e.target.value)}
              >
                <option value="off">off (shadow)</option>
                <option value="advisory_check">advisory_check</option>
                <option value="review_comment">review_comment</option>
                <option value="both">both</option>
              </SelectField>
            </div>
            <label className="flex items-start gap-2 text-[13px] text-ink-muted">
              <input
                type="checkbox"
                data-testid="setup-publish-enabled"
                checked={cfg.publishEnabled}
                onChange={(e) => setField("publishEnabled", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>Enable publishing to GitHub (off by default; per-repo opt-in still required)</span>
            </label>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-summary-panel">
          <PanelHead title="What you just configured" hint={`Saved to ${cfg.configFile || ".diffotter.config.json"} (0600). Do not commit it.`}>
            <Sparkles className="size-4 shrink-0 text-ink-subtle" aria-hidden />
          </PanelHead>
          <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-2.5 p-4 text-[13px]">
            <SummaryRow label="Provider" value={cfg.providerModel ? `${cfg.providerModel} @ ${cfg.providerUrl}` : "not set"} />
            <SummaryRow label="Fallback models" value={cfg.fallbackModels?.length ? cfg.fallbackModels.join(", ") : "none"} />
            <SummaryRow
              label="Support model"
              value={
                cfg.supportModel
                  ? `${cfg.supportModel}${cfg.supportUrl ? ` @ ${cfg.supportUrl}` : ""}`
                  : cfg.supportProvider || "not set"
              }
            />
            <SummaryRow label="GitHub App" value={cfg.githubAppId ? `id ${cfg.githubAppId}${cfg.githubInstallationId ? ` / install ${cfg.githubInstallationId}` : ""}` : "not set"} />
            <SummaryRow label="Database" value={cfg.dsnSet ? "configured" : "not set (local/demo only)"} />
            <SummaryRow label="API auth" value={cfg.apiTokenSet ? "bearer token stored" : "not set (dev mode)"} />
            <SummaryRow label="Publishing" value={cfg.publishEnabled ? `enabled (${cfg.autoPublishMode})` : "disabled (shadow)"} />
          </dl>
          {result ? (
            <div className="flex flex-col gap-2 px-4 pb-4" data-testid="setup-result">
              <p className={cn("flex items-center gap-2 text-[13px] font-semibold", result.healthy ? "text-seg-done" : "text-danger")}>
                {result.healthy ? <Check className="size-4" /> : <ShieldCheck className="size-4" />}
                {result.healthy ? "Setup healthy" : "Setup has failed checks"}
              </p>
              <ul className="flex flex-col gap-1.5">
                {result.checks.map((c) => (
                  <li
                    key={c.name}
                    className={cn("flex items-start gap-2 rounded-md border px-2.5 py-1.5 text-[12.5px]", STATUS_STYLE[c.status])}
                  >
                    <span className="w-32 shrink-0 font-semibold">{c.name}</span>
                    <span className="flex-1">{c.detail}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </section>
      </div>

      <section className="panel flex flex-col" data-testid="setup-retention-panel">
        <PanelHead
          title="Data hygiene and retention"
          hint="Prunes old terminal webhook deliveries and clears raw patch bytes on superseded or canceled snapshots."
        >
          <Trash2 className="size-4 shrink-0 text-ink-subtle" aria-hidden />
        </PanelHead>
        <div className="flex flex-col gap-3 p-4">
          {!isPostgres ? (
            <Alert variant="amber">
              Retention pruning requires Postgres storage. In {mode || "demo"} mode you can inspect the form, but pruning is disabled on the server.
            </Alert>
          ) : null}
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="retention-older-than">Older than</Label>
              <Input
                id="retention-older-than"
                data-testid="retention-older-than"
                value={olderThan}
                onChange={(e) => setOlderThan(e.target.value)}
                placeholder="30d"
                className="w-36 font-mono text-xs"
              />
            </div>
            <Button
              variant="outline"
              size="sm"
              disabled={!isPostgres || pruning || !olderThan.trim()}
              onClick={() => void runPrune(false)}
              data-testid="retention-dry-run-btn"
            >
              {pruning ? <Loader2 className="size-3.5 animate-spin" /> : null}
              Dry run
            </Button>
            <Button
              size="sm"
              disabled={!isPostgres || pruning || !pruneConfirm || !olderThan.trim()}
              onClick={() => void runPrune(true)}
              data-testid="retention-apply-btn"
            >
              Apply prune
            </Button>
          </div>
          <label className="flex items-start gap-2 text-[13px] text-ink-muted">
            <input
              type="checkbox"
              data-testid="retention-confirm-checkbox"
              checked={pruneConfirm}
              disabled={!isPostgres}
              onChange={(e) => setPruneConfirm(e.target.checked)}
              className="mt-0.5 cursor-pointer"
            />
            <span>I understand applying prune permanently deletes old terminal deliveries and raw superseded/canceled patch bytes.</span>
          </label>
          {pruneError ? <Alert variant="danger">{pruneError}</Alert> : null}
          {pruneResult ? (
            <p className="text-[13px] text-ink-muted" data-testid="retention-result">
              {pruneResult.dryRun ? "Dry run" : "Applied"} (cutoff <span className="font-mono text-xs">{pruneResult.cutoff}</span>):{" "}
              {pruneResult.deliveriesCount} deliveries, {pruneResult.patchesCleared} patches cleared.
            </p>
          ) : null}
        </div>
      </section>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-[13px] text-ink-subtle">
          CLI equivalent: <span className="font-mono text-xs">diffotter setup --interactive --write-config</span>
        </p>
        <div className="flex gap-2">
          <Button variant="outline" size="sm" onClick={() => void verify()} disabled={verifying} data-testid="setup-verify-bottom">
            {verifying ? <Loader2 className="size-3.5 animate-spin" /> : <ShieldCheck className="size-3.5" />}
            Verify now
          </Button>
          <Button size="sm" onClick={() => void save()} disabled={saving || !loaded} data-testid="setup-save-bottom">
            {saving ? <Loader2 className="size-3.5 animate-spin" /> : <Save className="size-3.5" />}
            Save and verify
          </Button>
        </div>
      </div>
    </div>
  );
}

function SecretLabel({
  htmlFor,
  label,
  isSet,
  clearing,
  onToggleClear,
}: {
  htmlFor: string;
  label: string;
  isSet: boolean;
  clearing: boolean;
  onToggleClear: () => void;
}): React.ReactElement {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Label htmlFor={htmlFor}>{label}</Label>
      {isSet && !clearing ? (
        <span className="rounded border border-seg-done/40 bg-seg-done/10 px-1.5 py-0.5 text-[11px] font-medium text-seg-done">
          Stored safely
        </span>
      ) : null}
      {clearing ? (
        <span className="rounded border border-danger/40 bg-danger/10 px-1.5 py-0.5 text-[11px] font-medium text-danger">
          Will clear on save
        </span>
      ) : null}
      {isSet ? (
        <button
          type="button"
          onClick={onToggleClear}
          className="cursor-pointer text-[11px] font-medium text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
        >
          {clearing ? "Undo clear" : "Clear"}
        </button>
      ) : null}
    </div>
  );
}

function SummaryRow({ label, value }: { label: string; value: string }): React.ReactElement {
  return (
    <>
      <dt className="text-ink-muted">{label}</dt>
      <dd className="min-w-0 truncate font-medium text-ink" title={value}>
        {value}
      </dd>
    </>
  );
}
