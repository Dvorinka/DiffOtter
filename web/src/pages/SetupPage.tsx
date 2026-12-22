import React, { useCallback, useEffect, useState } from "react";
import {
  Check,
  CloudCog,
  Loader2,
  Save,
  ShieldCheck,
  Sparkles,
  TriangleAlert,
  CloudOff,
} from "lucide-react";
import type { SetupCheck, SetupConfig, SetupVerifyResponse } from "@/api/client";
import { api } from "@/api/client";
import { PageHead, PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Input, Label, SelectField, Textarea } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

const EMPTY: SetupConfig = {
  providerUrl: "",
  providerModel: "",
  providerApiKey: "",
  providerAllowPrivateHttp: false,
  fallbackModels: [],
  fallbackProviderUrl: "",
  fallbackProviderApiKey: "",
  githubAppId: "",
  githubAppPrivateKey: "",
  githubWebhookSecret: "",
  githubApiBaseUrl: "",
  githubInstallationId: 0,
  dsn: "",
  publishEnabled: false,
  autoPublishMode: "off",
};

const STATUS_STYLE: Record<SetupCheck["status"], string> = {
  ok: "border-seg-done/40 bg-seg-done/10 text-seg-done",
  warn: "border-amber-brand/40 bg-amber-brand/10 text-amber-brand",
  fail: "border-danger/40 bg-danger/10 text-danger",
};

export function SetupPage({ onNotify }: { onNotify: (msg: string, kind?: "ok" | "error") => void }): React.ReactElement {
  const [cfg, setCfg] = useState<SetupConfig>(EMPTY);
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);
  const [verifying, setVerifying] = useState(false);
  const [result, setResult] = useState<SetupVerifyResponse | null>(null);
  const [error, setError] = useState<string>("");

  const load = useCallback(async () => {
    setLoaded(false);
    try {
      const res = await api.getSetup();
      setCfg({ ...EMPTY, ...res, fallbackModels: res.fallbackModels ?? [] });
      setLoaded(true);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load config");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const set = <K extends keyof SetupConfig>(key: K, value: SetupConfig[K]) =>
    setCfg((c) => ({ ...c, [key]: value }));

  const verify = useCallback(async () => {
    setVerifying(true);
    setResult(null);
    try {
      const res = await api.verifySetup();
      setResult(res);
      if (res.healthy) {
        onNotify("Setup verified: provider, GitHub App, and database are wired", "ok");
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
      await api.putSetup(cfg);
      onNotify("Config saved to .diffotter.config.json", "ok");
      void verify();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Save failed");
    } finally {
      setSaving(false);
    }
  }, [cfg, onNotify, verify]);

  return (
    <div className="flex flex-col gap-6" data-testid="setup-page">
      <PageHead
        title="Setup"
        children="Point DiffOtter at an AI provider, register a GitHub App, and connect Postgres. Save once and the CLI and web UI use the same config file — no env vars required."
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
        <p role="alert" className="flex items-center gap-2 rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-[13px] text-danger" data-testid="setup-error">
          <TriangleAlert className="size-4 shrink-0" />
          {error}
        </p>
      ) : null}

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="panel flex flex-col" data-testid="setup-provider-panel">
          <PanelHead title="AI provider" hint="Any OpenAI-compatible endpoint: OpenRouter, Ollama, vLLM, llama.cpp, or your own proxy.">
            <CloudCog className="size-4 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-provider-url">Provider URL</Label>
              <Input
                id="setup-provider-url"
                data-testid="setup-provider-url"
                value={cfg.providerUrl}
                onChange={(e) => set("providerUrl", e.target.value)}
                placeholder="https://openrouter.ai/api/v1"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-provider-model">Model</Label>
              <Input
                id="setup-provider-model"
                data-testid="setup-provider-model"
                value={cfg.providerModel}
                onChange={(e) => set("providerModel", e.target.value)}
                placeholder="devin/claude-sonnet-4-6"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-provider-key">API key (never printed)</Label>
              <Input
                id="setup-provider-key"
                data-testid="setup-provider-key"
                type="password"
                value={cfg.providerApiKey ?? ""}
                onChange={(e) => set("providerApiKey", e.target.value)}
                placeholder="sk-…"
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
                  set("fallbackModels", e.target.value.split(",").map((s) => s.trim()).filter(Boolean))
                }
                placeholder="openrouter/mira-fallback"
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
                  onChange={(e) => set("fallbackProviderUrl", e.target.value)}
                  placeholder="https://openrouter.ai/api/v1"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-fallback-key">Fallback key</Label>
                <Input
                  id="setup-fallback-key"
                  data-testid="setup-fallback-key"
                  type="password"
                  value={cfg.fallbackProviderApiKey ?? ""}
                  onChange={(e) => set("fallbackProviderApiKey", e.target.value)}
                  placeholder="sk-…"
                  autoComplete="off"
                />
              </div>
            </div>
            <label className="flex items-start gap-2 text-[13px] text-ink-muted">
              <input
                type="checkbox"
                data-testid="setup-allow-private-http"
                checked={cfg.providerAllowPrivateHttp}
                onChange={(e) => set("providerAllowPrivateHttp", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>
                Allow plain HTTP to private LAN IPs (operator-controlled endpoints only; link-local/metadata still rejected)
              </span>
            </label>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-github-panel">
          <PanelHead title="GitHub App" hint="Least privilege: read-only for shadow mode. Add checks/pull_requests write before publishing.">
            <ShieldCheck className="size-4 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-app-id">App ID</Label>
                <Input
                  id="setup-gh-app-id"
                  data-testid="setup-gh-app-id"
                  value={cfg.githubAppId}
                  onChange={(e) => set("githubAppId", e.target.value)}
                  placeholder="6344158"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-installation">Installation ID</Label>
                <Input
                  id="setup-gh-installation"
                  data-testid="setup-gh-installation"
                  value={String(cfg.githubInstallationId ?? "")}
                  onChange={(e) => set("githubInstallationId", Number(e.target.value) || 0)}
                  placeholder="196072765"
                  autoComplete="off"
                />
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-gh-key">Private key (PEM, or path to .pem)</Label>
              <Textarea
                id="setup-gh-key"
                data-testid="setup-gh-key"
                value={cfg.githubAppPrivateKey ?? ""}
                onChange={(e) => set("githubAppPrivateKey", e.target.value)}
                placeholder="-----BEGIN RSA PRIVATE KEY-----"
                className="min-h-[92px] font-mono text-[12px]"
                autoComplete="off"
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-webhook">Webhook secret</Label>
                <Input
                  id="setup-gh-webhook"
                  data-testid="setup-gh-webhook"
                  type="password"
                  value={cfg.githubWebhookSecret ?? ""}
                  onChange={(e) => set("githubWebhookSecret", e.target.value)}
                  placeholder="random string"
                  autoComplete="off"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="setup-gh-api-base">GitHub API base URL</Label>
                <Input
                  id="setup-gh-api-base"
                  data-testid="setup-gh-api-base"
                  value={cfg.githubApiBaseUrl}
                  onChange={(e) => set("githubApiBaseUrl", e.target.value)}
                  placeholder="https://api.github.com"
                  autoComplete="off"
                />
              </div>
            </div>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-db-panel">
          <PanelHead title="Database" hint="Postgres for shadow/webhook persistence. Local and demo modes do not need it.">
            <CloudOff className="size-4 text-ink-subtle" aria-hidden />
          </PanelHead>
          <div className="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-dsn">Postgres DSN</Label>
              <Input
                id="setup-dsn"
                data-testid="setup-dsn"
                value={cfg.dsn}
                onChange={(e) => set("dsn", e.target.value)}
                placeholder="host=127.0.0.1 port=5434 user=diffotter password=… dbname=diffotter"
                autoComplete="off"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setup-auto-publish">Auto-publish mode</Label>
              <SelectField
                data-testid="setup-auto-publish"
                value={cfg.autoPublishMode}
                onChange={(e) => set("autoPublishMode", e.target.value)}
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
                onChange={(e) => set("publishEnabled", e.target.checked)}
                className="mt-0.5 cursor-pointer"
              />
              <span>Enable publishing to GitHub (off by default; per-repo opt-in still required)</span>
            </label>
          </div>
        </section>

        <section className="panel flex flex-col" data-testid="setup-summary-panel">
          <PanelHead title="What you just configured" hint="Saved to the operator config file (0o600). Do not commit it.">
            <Sparkles className="size-4 text-ink-subtle" aria-hidden />
          </PanelHead>
          <dl className="grid grid-cols-1 gap-x-4 gap-y-2.5 p-4 text-[13px]">
            <SummaryRow label="Provider" value={cfg.providerModel ? `${cfg.providerModel} @ ${cfg.providerUrl}` : "not set"} />
            <SummaryRow label="Fallback models" value={cfg.fallbackModels?.length ? cfg.fallbackModels.join(", ") : "none"} />
            <SummaryRow label="GitHub App" value={cfg.githubAppId ? `id ${cfg.githubAppId}${cfg.githubInstallationId ? ` / install ${cfg.githubInstallationId}` : ""}` : "not set"} />
            <SummaryRow label="Database" value={cfg.dsn ? "configured" : "not set (local/demo only)"} />
            <SummaryRow label="Publishing" value={cfg.publishEnabled ? `enabled (${cfg.autoPublishMode})` : "disabled (shadow)"} />
          </dl>
          {result ? (
            <div className="flex flex-col gap-2 px-4 pb-4" data-testid="setup-result">
              <p className={cn("flex items-center gap-2 text-[13px] font-semibold", result.healthy ? "text-seg-done" : "text-danger")}>
                {result.healthy ? <Check className="size-4" /> : <TriangleAlert className="size-4" />}
                {result.healthy ? "Setup healthy" : "Setup has failed checks"}
              </p>
              <ul className="flex flex-col gap-1.5">
                {result.checks.map((c) => (
                  <li
                    key={c.name}
                    className={cn("flex items-start gap-2 rounded-md border px-2.5 py-1.5 text-[12.5px]", STATUS_STYLE[c.status])}
                  >
                    <span className="w-24 shrink-0 font-semibold">{c.name}</span>
                    <span className="flex-1">{c.detail}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </section>
      </div>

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
            Save &amp; verify
          </Button>
        </div>
      </div>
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
