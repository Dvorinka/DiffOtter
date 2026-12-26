import React, { useEffect, useState } from "react";
import { Check, Copy, ShieldCheck, WifiOff } from "lucide-react";
import { api, type SovereigntyReport } from "@/api/client";
import { PanelHead } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

const STORAGE_LABELS: Record<SovereigntyReport["storageMode"], string> = {
  postgres: "PostgreSQL",
  local_file: "Local JSON state file",
  memory: "In-memory only",
};

const AUTH_LABELS: Record<SovereigntyReport["authMode"], string> = {
  loopback: "Loopback (no auth)",
  token: "Bearer token",
  team: "Team principals",
  team_oidc: "Team principals and OIDC",
};

/**
 * SovereigntyPanel displays live air-gap, storage, auth, and opt-in egress
 * posture from GET /v1/system/sovereignty. It never renders secrets, tokens,
 * DSNs, or configured endpoint URLs.
 */
export function SovereigntyPanel({ compact = false }: { compact?: boolean }): React.ReactElement | null {
  const [report, setReport] = useState<SovereigntyReport | null>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let active = true;
    void api
      .getSovereignty()
      .then((res) => {
        if (active) setReport(res);
      })
      .catch(() => {
        // Optional posture strip; primary page states remain visible if unavailable.
      });
    return () => {
      active = false;
    };
  }, []);

  if (!report) return null;

  async function copyAuditCommand() {
    try {
      await navigator.clipboard.writeText("diffotter doctor --offline --format json");
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch {
      // Clipboard unavailable in restricted contexts.
    }
  }

  return (
    <section className="panel overflow-hidden" data-testid="sovereignty-panel">
      <PanelHead
        title="Sovereignty and egress"
        hint={
          report.airGapped
            ? "Zero outbound integrations enabled. This instance runs entirely offline."
            : `${report.activeEgressCount} opt-in outbound integration${report.activeEgressCount === 1 ? " is" : "s are"} configured.`
        }
      >
        <div className="flex flex-wrap items-center gap-2">
          <span
            data-testid="sovereignty-status"
            className={cn(
              "inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium",
              report.airGapped
                ? "border-ok-border bg-ok-soft text-ok"
                : "border-amber-border bg-amber-soft text-amber-ink",
            )}
          >
            {report.airGapped ? <WifiOff className="size-3.5" aria-hidden="true" /> : <ShieldCheck className="size-3.5" aria-hidden="true" />}
            {report.airGapped ? "Air-gapped" : `${report.activeEgressCount} active`}
          </span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-testid="sovereignty-copy-doctor"
            onClick={() => void copyAuditCommand()}
          >
            {copied ? <Check className="size-3.5 text-ok" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
            {copied ? "Copied" : "Copy offline audit"}
          </Button>
        </div>
      </PanelHead>

      <div className="flex flex-col gap-3 p-4">
        <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-[13px] sm:grid-cols-3 lg:grid-cols-5">
          <div>
            <dt className="text-ink-subtle">Storage</dt>
            <dd className="font-medium text-ink" data-testid="sovereignty-storage">
              {STORAGE_LABELS[report.storageMode]}
            </dd>
          </div>
          <div>
            <dt className="text-ink-subtle">Auth</dt>
            <dd className="font-medium text-ink">{AUTH_LABELS[report.authMode]}</dd>
          </div>
          <div>
            <dt className="text-ink-subtle">External UI origins</dt>
            <dd className="font-medium tabular-nums text-ink">{report.frontendExternalOrigins}</dd>
          </div>
          <div>
            <dt className="text-ink-subtle">Go direct modules</dt>
            <dd className="font-medium tabular-nums text-ink">{report.goDirectDependencies}</dd>
          </div>
          <div>
            <dt className="text-ink-subtle">Offline analyzers</dt>
            <dd className="font-medium tabular-nums text-ink">{report.builtinAnalyzers}</dd>
          </div>
        </dl>

        {!compact ? (
          <ul className="grid gap-1.5 border-t border-line pt-3 text-[12.5px] sm:grid-cols-2" data-testid="sovereignty-switches">
            {report.egressSwitches.map((sw) => (
              <li
                key={sw.id}
                className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface-inset/50 px-3 py-1.5"
              >
                <span className="min-w-0 truncate text-ink">{sw.label}</span>
                <span
                  className={cn(
                    "shrink-0 text-xs font-medium",
                    sw.active ? "text-amber-ink" : "text-ink-subtle",
                  )}
                >
                  {sw.active ? "Enabled" : "Off"}
                </span>
              </li>
            ))}
          </ul>
        ) : null}
      </div>
    </section>
  );
}
