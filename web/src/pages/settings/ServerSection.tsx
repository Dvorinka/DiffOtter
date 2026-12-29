import React, { useCallback, useEffect, useMemo, useState } from "react";
import { RefreshCw, RotateCcw, Save } from "lucide-react";
import {
  api,
  type EffectiveSettingField,
  type EnvSyncStatus,
} from "@/api/client";
import { PanelHead } from "@/components/Page";
import { SovereigntyPanel } from "@/components/SovereigntyPanel";
import { Button } from "@/components/ui/button";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

interface ServerSectionProps {
  query: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

const SOURCE_LABELS: Record<EffectiveSettingField["source"], string> = {
  override: "App override",
  environment: "Environment",
  default: "Default",
  bootstrap_only: "Bootstrap only",
};

export function ServerSection({
  query,
  onNotify,
  canOperate,
}: ServerSectionProps): React.ReactElement {
  const [fields, setFields] = useState<EffectiveSettingField[]>([]);
  const [envSync, setEnvSync] = useState<EnvSyncStatus | null>(null);
  const [envFile, setEnvFile] = useState("");
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState("");
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api.getRuntimeSettings();
      setFields(res.fields);
      setEnvSync(res.envSync);
      setEnvFile(res.envFile);
      const nextDrafts: Record<string, string> = {};
      for (const f of res.fields) {
        if (!f.secret) nextDrafts[f.key] = f.value ?? "";
      }
      setDrafts(nextDrafts);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load runtime settings");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return fields;
    return fields.filter((f) =>
      `${f.key} ${f.label} ${f.description} ${f.envVar} ${f.group}`.toLowerCase().includes(q),
    );
  }, [fields, query]);

  async function saveField(f: EffectiveSettingField) {
    setBusyKey(f.key);
    try {
      const res = await api.patchRuntimeSettings({ [f.key]: drafts[f.key] ?? "" });
      if (res.fields) setFields(res.fields);
      if (res.envSync) setEnvSync(res.envSync);
      onNotify(
        res.restartRequired && res.restartRequired.length > 0
          ? `Saved ${f.label}. Restart required for full effect.`
          : `Saved ${f.label}.`,
        "ok",
      );
    } catch (err) {
      onNotify(err instanceof Error ? err.message : `Failed to save ${f.key}`, "error");
    } finally {
      setBusyKey("");
    }
  }

  async function unsetField(f: EffectiveSettingField) {
    setBusyKey(f.key);
    try {
      const res = await api.deleteRuntimeSetting(f.key);
      setFields(res.fields);
      setEnvSync(res.envSync);
      onNotify(`Reset ${f.label} to environment or default.`, "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : `Failed to reset ${f.key}`, "error");
    } finally {
      setBusyKey("");
    }
  }

  async function syncEnv() {
    setSyncing(true);
    try {
      const res = await api.syncRuntimeSettings();
      setEnvSync(res.envSync);
      onNotify(`ENV sync: ${res.envSync.state}`, res.envSync.state === "synced" ? "ok" : "error");
      await load();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "ENV sync failed", "error");
    } finally {
      setSyncing(false);
    }
  }

  return (
    <div className="flex flex-col gap-5" data-testid="settings-server">
      {error ? <Alert variant="danger">{error}</Alert> : null}

      {envSync ? (
        <section className="panel flex flex-wrap items-center justify-between gap-3 px-4 py-3">
          <div className="text-[13px]">
            <span className="font-semibold text-ink">Managed ENV file: </span>
            <span className={cn("font-mono text-xs", envSync.state === "synced" ? "text-ok" : envSync.state === "drifted" ? "text-warn" : "text-ink-subtle")}>
              {envSync.state}
            </span>
            {envFile ? <span className="ml-2 font-mono text-xs text-ink-subtle">{envFile}</span> : null}
            {envSync.reason ? <p className="text-[12px] text-ink-subtle">{envSync.reason}</p> : null}
          </div>
          {canOperate ? (
            <Button variant="outline" size="sm" onClick={() => void syncEnv()} disabled={syncing}>
              <RefreshCw className={cn("size-3.5", syncing && "animate-spin")} /> Sync ENV file
            </Button>
          ) : null}
        </section>
      ) : null}

      <section className="panel p-4">
        <PanelHead
          title="Runtime settings registry"
          hint="Single typed schema across Web, CLI, and MCP. App overrides take precedence over environment values and sync atomically."
        />
        {loading && fields.length === 0 ? (
          <Skeleton className="mt-3 h-64 w-full" />
        ) : (
          <ul className="mt-3 divide-y divide-line">
            {filtered.map((f) => (
              <li key={f.key} className="grid gap-3 py-3 lg:grid-cols-[minmax(220px,1fr)_minmax(240px,1.2fr)_auto] lg:items-center">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[13.5px] font-medium text-ink">{f.label}</span>
                    <span
                      className={cn(
                        "rounded border px-1.5 py-0.5 text-[11px]",
                        f.source === "override"
                          ? "border-ok-border bg-ok-soft text-ok"
                          : f.source === "bootstrap_only"
                            ? "border-line bg-surface-inset text-ink-subtle"
                            : "border-line text-ink-subtle",
                      )}
                    >
                      {SOURCE_LABELS[f.source]}
                    </span>
                    {f.drifted ? (
                      <span className="rounded border border-warn-border bg-warn-soft px-1.5 py-0.5 text-[11px] text-warn">
                        ENV drifted
                      </span>
                    ) : null}
                    {f.restartRequired ? (
                      <span className="text-[11px] text-ink-subtle">restart required</span>
                    ) : null}
                  </div>
                  <p className="mt-0.5 text-[12px] text-ink-subtle">{f.description}</p>
                  <p className="font-mono text-[11px] text-ink-subtle">{f.envVar}</p>
                </div>

                <div>
                  {f.bootstrapOnly ? (
                    <span className="font-mono text-xs text-ink-subtle">
                      {f.secret ? (f.keySet ? "set (bootstrap)" : "not set") : f.value || "-"}
                    </span>
                  ) : f.type === "enum" && f.options ? (
                    <SelectField
                      aria-label={f.label}
                      value={drafts[f.key] ?? ""}
                      onChange={(e) => setDrafts((d) => ({ ...d, [f.key]: e.target.value }))}
                      disabled={!canOperate}
                    >
                      {f.options.map((opt) => (
                        <option key={opt} value={opt}>
                          {opt}
                        </option>
                      ))}
                    </SelectField>
                  ) : f.type === "bool" ? (
                    <SelectField
                      aria-label={f.label}
                      value={drafts[f.key] || "false"}
                      onChange={(e) => setDrafts((d) => ({ ...d, [f.key]: e.target.value }))}
                      disabled={!canOperate}
                    >
                      <option value="true">true</option>
                      <option value="false">false</option>
                    </SelectField>
                  ) : (
                    <Input
                      type={f.secret ? "password" : "text"}
                      aria-label={f.label}
                      value={drafts[f.key] ?? ""}
                      onChange={(e) => setDrafts((d) => ({ ...d, [f.key]: e.target.value }))}
                      placeholder={f.secret ? (f.keySet ? "set (enter to rotate)" : "not set") : f.default || ""}
                      className="font-mono text-xs"
                      disabled={!canOperate}
                    />
                  )}
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                  {!f.bootstrapOnly && canOperate ? (
                    <>
                      <Button variant="outline" size="sm" disabled={busyKey === f.key} onClick={() => void saveField(f)}>
                        <Save className="size-3.5" /> Save
                      </Button>
                      {f.hasOverride ? (
                        <Button
                          variant="ghost"
                          size="icon"
                          className="size-8"
                          aria-label={`Reset ${f.label}`}
                          disabled={busyKey === f.key}
                          onClick={() => void unsetField(f)}
                        >
                          <RotateCcw className="size-3.5" />
                        </Button>
                      ) : null}
                    </>
                  ) : null}
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <SovereigntyPanel />
    </div>
  );
}
