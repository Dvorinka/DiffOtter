import React, { useRef } from "react";
import type { ChangeStack } from "@/api/client";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { plural } from "@/lib/verdict";

/**
 * ChangeStackPane renders the deterministic change-stack navigator and the
 * grounded Explain Change panel from the stored summary data. It is
 * keyboard accessible (tablist with arrow keys), wraps at 390px, and uses
 * the semantic surface/ink tokens so light and dark themes both work.
 * Every fact comes from the stored snapshot; not-analysed sections say so
 * explicitly instead of guessing.
 */
export function ChangeStackPane({
  stack,
  selectedLayer,
  onSelectLayer,
  explainOpen,
  onToggleExplain,
}: {
  stack: ChangeStack | null | undefined;
  selectedLayer: string;
  onSelectLayer: (id: string) => void;
  explainOpen: boolean;
  onToggleExplain: () => void;
}): React.ReactElement {
  const tabRefs = useRef<Array<HTMLButtonElement | null>>([]);

  if (!stack) {
    return (
      <div className="panel flex flex-col gap-3 p-4" data-testid="change-stack-panel">
        <h3 className="text-sm font-semibold text-ink">Change stack</h3>
        <p className="text-[13px] text-ink-muted" data-testid="change-stack-empty">
          No change stack is available for this snapshot yet.
        </p>
      </div>
    );
  }

  const layers = stack.layers ?? [];
  const active = layers.find((l) => l.id === selectedLayer) ?? layers[0];
  const impact = stack.impact;

  const onTabKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft" && e.key !== "Home" && e.key !== "End") {
      return;
    }
    e.preventDefault();
    let next = index;
    if (e.key === "ArrowRight") next = (index + 1) % layers.length;
    if (e.key === "ArrowLeft") next = (index - 1 + layers.length) % layers.length;
    if (e.key === "Home") next = 0;
    if (e.key === "End") next = layers.length - 1;
    const target = layers[next];
    if (target) {
      onSelectLayer(target.id);
      tabRefs.current[next]?.focus();
    }
  };

  return (
    <div className="flex flex-col gap-4" data-testid="change-stack-panel">
      <div className="panel flex flex-col gap-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-ink">Change stack</h3>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="explain-change-btn"
            aria-expanded={explainOpen}
            aria-controls="explain-change-panel"
            onClick={onToggleExplain}
          >
            {explainOpen ? "Hide explanation" : "Explain Change"}
          </Button>
        </div>
        {!stack.complete ? (
          <p className="text-[13px] text-ink-muted" data-testid="change-stack-incomplete">
            Incomplete snapshot: this stack describes only the captured facts
            {stack.incompleteReasons && stack.incompleteReasons.length > 0
              ? ` (${stack.incompleteReasons.join("; ")})`
              : ""}
            .
          </p>
        ) : null}

        {layers.length === 0 ? (
          <p className="text-[13px] text-ink-muted" data-testid="change-stack-no-layers">
            No file changes are visible in the captured snapshot.
          </p>
        ) : (
          <>
            <div
              role="tablist"
              aria-label="Change layers"
              className="flex flex-wrap gap-1.5"
              data-testid="change-stack-layers"
            >
              {layers.map((layer, i) => (
                <button
                  key={layer.id}
                  ref={(el) => {
                    tabRefs.current[i] = el;
                  }}
                  type="button"
                  role="tab"
                  id={`change-stack-tab-${layer.id}`}
                  aria-selected={active?.id === layer.id}
                  aria-controls={`change-stack-layer-panel-${layer.id}`}
                  tabIndex={active?.id === layer.id ? 0 : -1}
                  data-testid={`change-stack-layer-${layer.id}`}
                  onClick={() => onSelectLayer(layer.id)}
                  onKeyDown={(e) => onTabKeyDown(e, i)}
                  className={cn(
                    "inline-flex min-h-9 cursor-pointer items-center gap-1.5 whitespace-nowrap rounded-md border px-2.5 py-1 text-[12.5px] font-medium transition-colors duration-150",
                    active?.id === layer.id
                      ? "border-line-strong bg-surface text-ink"
                      : "border-line bg-surface-inset text-ink-subtle hover:text-ink",
                  )}
                >
                  {layer.title}
                  <span className="tabular-nums text-ink-subtle" data-testid={`change-stack-layer-${layer.id}-count`}>
                    {layer.fileCount}
                  </span>
                </button>
              ))}
            </div>

            {active ? (
              <div
                role="tabpanel"
                id={`change-stack-layer-panel-${active.id}`}
                aria-labelledby={`change-stack-tab-${active.id}`}
                className="flex flex-col gap-2 rounded-lg border border-line p-3"
                data-testid={`change-stack-layer-panel-${active.id}`}
              >
                <p className="text-[13px] text-ink-muted" data-testid={`change-stack-layer-summary-${active.id}`}>
                  {active.summary}
                </p>
                <p className="text-[12.5px] text-ink-subtle">
                  {plural(active.fileCount, "file")} (+{active.added}/-{active.deleted}),{" "}
                  {plural(active.findingCount, "finding")}
                  {active.truncated ? " (list capped)" : ""}
                </p>
                <ul className="flex flex-col gap-1" data-testid={`change-stack-layer-files-${active.id}`}>
                  {(active.files ?? []).map((f) => (
                    <li
                      key={f.path}
                      className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-[12.5px]"
                      data-testid={`change-stack-file-${f.path}`}
                    >
                      <span className="min-w-0 break-all font-mono text-ink">{f.path}</span>
                      <span className="text-ink-subtle">
                        {f.status}, +{f.added}/-{f.deleted}
                        {f.findingCount > 0 ? `, ${plural(f.findingCount, "finding")}` : ""}
                      </span>
                      {f.test ? <Marker>test</Marker> : null}
                      {f.sensitive ? <Marker>sensitive</Marker> : null}
                      {f.migration ? <Marker>migration</Marker> : null}
                      {f.binary ? <Marker>binary</Marker> : null}
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </>
        )}

        {impact ? (
          <dl className="flex flex-col gap-1.5 border-t border-line pt-2.5 text-[13px]" data-testid="change-stack-impact">
            <ImpactRow
              label="Go symbols"
              value={`${impact.goSymbols.status}: ${plural((impact.goSymbols.symbols ?? []).length, "changed declaration")} in ${plural(impact.goSymbols.filesScanned, "file")}`}
              reason={impact.goSymbols.reason}
              testId="change-stack-impact-go"
            />
            <ImpactRow
              label="API operations"
              value={`${impact.apiOperations.status}: ${plural((impact.apiOperations.operations ?? []).length, "changed operation")} in ${plural((impact.apiOperations.specFiles ?? []).length, "spec file")}`}
              reason={impact.apiOperations.reason}
              testId="change-stack-impact-api"
            />
            <ImpactRow
              label="Migrations"
              value={`${impact.migrations.count} path(s)`}
              reason={impact.migrations.reason}
              testId="change-stack-impact-migrations"
            />
            <ImpactRow
              label="Config and security"
              value={`${(impact.configSecurity.configPaths ?? []).length} config, ${(impact.configSecurity.securityPaths ?? []).length} security-sensitive, ${(impact.configSecurity.workflowPaths ?? []).length} workflow path(s)`}
              testId="change-stack-impact-config"
            />
            <ImpactRow label="Blast radius" value={impact.blastRadius.summary} testId="change-stack-impact-blast" />
            <ImpactRow
              label="Direct dependents"
              value={`${impact.directDependents.status}: ${plural((impact.directDependents.goDependents ?? []).length, "Go dependent file")}, ${plural((impact.directDependents.apiConsumers ?? []).length, "API consumer reference")}`}
              reason={impact.directDependents.reason}
              testId="change-stack-impact-dependents"
            />
          </dl>
        ) : null}

        {(stack.unsupported ?? []).length > 0 ? (
          <div className="flex flex-col gap-1 text-[12.5px]" data-testid="change-stack-unsupported">
            <span className="font-medium text-ink">Unsupported symbol analysis</span>
            {(stack.unsupported ?? []).map((u) => (
              <span key={u.language} className="text-ink-muted">
                {u.language}: {plural(u.files, "file")} - {u.reason}
              </span>
            ))}
          </div>
        ) : null}

        {stack.truncated ? (
          <p className="text-[12.5px] text-ink-muted" data-testid="change-stack-truncated">
            Some sections hit explicit caps: {(stack.truncationReasons ?? []).join("; ")}
          </p>
        ) : null}

        {explainOpen ? (
          <section
            id="explain-change-panel"
            aria-label="Explain Change"
            className="flex flex-col gap-2 rounded-lg border border-line bg-surface-inset p-3"
            data-testid="explain-change-panel"
          >
            <h4 className="text-[13px] font-semibold text-ink">Explain Change</h4>
            <p className="text-[12.5px] text-ink-muted">
              Deterministic summary derived strictly from the stored snapshot facts. Sections that
              could not be analysed say so explicitly.
            </p>
            <ul className="flex flex-col gap-1.5" data-testid="explain-change-lines">
              {(stack.explain ?? []).map((line, i) => (
                <li key={i} className="text-[13px] text-ink" data-testid={`explain-change-line-${i}`}>
                  {line.text}
                  {(line.citations ?? []).length > 0 ? (
                    <span className="ml-1 text-[12px] text-ink-subtle">
                      (
                      {(line.citations ?? [])
                        .map((c) => (c.line ? `${c.path}:${c.line}` : c.path))
                        .join(", ")}
                      )
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          </section>
        ) : null}
      </div>
    </div>
  );
}

function Marker({ children }: { children: React.ReactNode }): React.ReactElement {
  return (
    <span className="rounded border border-line bg-surface-inset px-1.5 py-0.5 text-[11px] text-ink-subtle">
      {children}
    </span>
  );
}

function ImpactRow({
  label,
  value,
  reason,
  testId,
}: {
  label: string;
  value: string;
  reason?: string;
  testId: string;
}): React.ReactElement {
  return (
    <div className="flex flex-wrap gap-x-2" data-testid={testId}>
      <dt className="shrink-0 font-medium text-ink">{label}</dt>
      <dd className="min-w-0 break-words text-ink-muted">
        {value}
        {reason ? <span className="text-ink-subtle"> - {reason}</span> : null}
      </dd>
    </div>
  );
}
