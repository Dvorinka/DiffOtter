import React, { useCallback, useEffect, useMemo, useState } from "react";
import { RefreshCw, RotateCcw, Save } from "lucide-react";
import {
  api,
  type EffectiveSettingField,
  type EnvSyncStatus,
} from "@/api/client";
import { Segmented } from "@/components/Page";
import { SovereigntyPanel } from "@/components/SovereigntyPanel";
import { Button } from "@/components/ui/button";
import { Alert, Input, SelectField, Skeleton } from "@/components/ui/primitives";
import { cn } from "@/lib/utils";

interface ServerSectionProps {
  query: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate: boolean;
}

type ServerFilter = "all" | "override" | "restart";

const SOURCE_LABELS: Record<EffectiveSettingField["source"], string> = {
  override: "App override",
  environment: "Environment",
  default: "Default",
  bootstrap_only: "Bootstrap only",
};

function groupTitleFor(f: EffectiveSettingField): string {
  if (f.bootstrapOnly) return "Bootstrap (read-only)";
  switch (f.group.toLowerCase()) {
    case "review":
      return "Review & engine";
    case "providers":
    case "provider":
      return "Providers & routing";
    case "budget":
      return "Budgets & usage";
    case "publish":
    case "publishing":
      return "Publishing & PRs";
    case "security":
    case "auth":
      return "Security & auth";
    case "integrations":
      return "Integrations & bridges";
    default:
      return "General & server";
  }
}

const GROUP_ORDER = [
  "General & server",
  "Review & engine",
  "Providers & routing",
  "Budgets & usage",
  "Publishing & PRs",
  "Security & auth",
  "Integrations & bridges",
  "Bootstrap (read-only)",
];

export function ServerSection({
  query,
  onNotify,
  canOperate,
}: ServerSectionProps): React.ReactElement {
  const [fields, setFields] = useState<EffectiveSettingField[]>([]);
  const [envSync, setEnvSync] = useState<EnvSyncStatus | null>(null);
  const [envFile, setEnvFile] = useState("");
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [filter, setFilter] = useState<ServerFilter>("all");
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

  const overrideCount = useMemo(() => fields.filter((f) => f.hasOverride).length, [fields]);
  const restartCount = useMemo(() => fields.filter((f) => f.restartRequired).length, [fields]);

  const grouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = fields.filter((f) => {
      if (filter === "override" && !f.hasOverride) return false;
      if (filter === "restart" && !f.restartRequired) return false;
      if (!q) return true;
      return `${f.key} ${f.label} ${f.description} ${f.envVar} ${f.group}`.toLowerCase().includes(q);
    });
    const map = new Map<string, EffectiveSettingField[]>();
    for (const f of filtered) {
      const g = groupTitleFor(f);
      const list = map.get(g) ?? [];
      list.push(f);
      map.set(g, list);
    }
    return GROUP_ORDER.filter((g) => map.has(g)).map((g) => ({
      title: g,
      items: map.get(g) ?? [],
    }));
  }, [fields, filter, query]);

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
          <div className="min-w-0 text-[13px]">
            <span className="font-semibold text-ink">Managed ENV file: </span>
            <span className={cn("font-mono text-xs", envSync.state === "synced" ? "text-ok" : envSync.state === "drifted" ? "text-warn" : "text-ink-subtle")}>
              {envSync.state}
            </span>
            {envFile ? <span className="ml-2 break-all font-mono text-xs text-ink-subtle">{envFile}</span> : null}
            {envSync.reason ? <p className="text-[12px] text-ink-subtle">{envSync.reason}</p> : null}
          </div>
          {canOperate ? (
            <Button variant="outline" size="sm" onClick={() => void syncEnv()} disabled={syncing}>
              <RefreshCw className={cn("size-3.5", syncing && "animate-spin")} /> Sync ENV file
            </Button>
          ) : null}
        </section>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-[13px] text-ink-subtle">
          App overrides take precedence over environment values and sync atomically.
        </p>
        <Segmented
          label="Filter runtime settings"
          value={filter}
          onChange={(v) => setFilter(v as ServerFilter)}
          options={[
            { value: "all", label: `All (${fields.length})` },
            { value: "override", label: `Overridden (${overrideCount})` },
            { value: "restart", label: `Needs restart (${restartCount})` },
          ]}
        />
      </div>

      {loading && fields.length === 0 ? (
        <Skeleton className="h-64 w-full" />
      ) : grouped.length === 0 ? (
        <section className="panel p-6 text-center text-[13px] text-ink-subtle">
          No settings match the active filter.
        </section>
      ) : (
        grouped.map((grp) => (
          <details key={grp.title} open={grp.title !== "Bootstrap (read-only)"} className="panel overflow-hidden">
            <summary className="flex cursor-pointer items-center justify-between gap-2 px-4 py-3 text-[14px] font-semibold text-ink hover:bg-surface-hover/60">
              <span>{grp.title}</span>
              <span className="rounded-full bg-surface-inset px-2 py-0.5 font-mono text-[11px] font-normal tabular-nums text-ink-subtle">
                {grp.items.length}
              </span>
            </summary>
            <div className="border-t border-line px-4">
              <ul className="divide-y divide-line">
                {grp.items.map((f) => (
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
                        <span className="break-all font-mono text-xs text-ink-subtle">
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
            </div>
          </details>
        ))
      )}

      <SovereigntyPanel />
    </div>
  );
}
