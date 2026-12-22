import React, { useMemo, useState } from "react";
import type { DiffFile, Finding } from "@/api/client";
import { PatchGlyph } from "@/components/Current";
import { cn, shortSha } from "@/lib/utils";
import { plural } from "@/lib/verdict";

interface ChangeFlowDiagramProps {
  title: string;
  baseSha?: string;
  headSha?: string;
  riskLevel: string;
  riskScore: number;
  files: DiffFile[];
  findings: Finding[];
  selectedFile?: string;
  compact?: boolean;
  onSelectFile?: (path: string) => void;
  onSelectSubsystem?: (subsystem: string) => void;
}

function subsystemOf(path: string): string {
  const parts = path.split("/");
  if (parts.length <= 1) return "root";
  if (parts.length === 2) return parts[0] ?? "root";
  return `${parts[0]}/${parts[1]}`;
}

export function ChangeFlowDiagram({
  title,
  baseSha,
  headSha,
  riskLevel,
  riskScore,
  files,
  findings,
  selectedFile,
  compact = false,
  onSelectFile,
  onSelectSubsystem,
}: ChangeFlowDiagramProps): React.ReactElement {
  const [hoveredSub, setHoveredSub] = useState<string | null>(null);
  const [hoveredFile, setHoveredFile] = useState<string | null>(null);

  const graph = useMemo(() => {
    const fileStats = files.map((f) => {
      const fList = findings.filter((item) => item.evidence[0]?.path === f.path);
      const errors = fList.filter((item) => item.severity === "error").length;
      const warnings = fList.filter((item) => item.severity === "warning").length;
      return {
        file: f,
        subsystem: subsystemOf(f.path),
        findings: fList.length,
        errors,
        warnings,
        added: f.added,
        deleted: f.deleted,
      };
    });

    // Rank files by findings then total churn, cap at 8 nodes for readability.
    const rankedFiles = [...fileStats]
      .sort((a, b) => {
        if (b.errors !== a.errors) return b.errors - a.errors;
        if (b.findings !== a.findings) return b.findings - a.findings;
        return (b.added + b.deleted) - (a.added + a.deleted);
      })
      .slice(0, 8);

    const subMap = new Map<string, { name: string; files: number; findings: number; errors: number; warnings: number }>();
    for (const fs of fileStats) {
      const cur = subMap.get(fs.subsystem) ?? { name: fs.subsystem, files: 0, findings: 0, errors: 0, warnings: 0 };
      cur.files += 1;
      cur.findings += fs.findings;
      cur.errors += fs.errors;
      cur.warnings += fs.warnings;
      subMap.set(fs.subsystem, cur);
    }
    const subsystems = [...subMap.values()]
      .sort((a, b) => b.findings - a.findings || b.files - a.files)
      .slice(0, 6);

    const subIndex = new Map(subsystems.map((s, i) => [s.name, i]));
    // Grouped in subsystem order so the edges do not cross.
    const visibleFiles = rankedFiles
      .filter((f) => subIndex.has(f.subsystem))
      .sort((a, b) => (subIndex.get(a.subsystem) ?? 0) - (subIndex.get(b.subsystem) ?? 0));

    const totalAdded = files.reduce((s, f) => s + f.added, 0);
    const totalDeleted = files.reduce((s, f) => s + f.deleted, 0);

    return { subsystems, visibleFiles, subIndex, totalAdded, totalDeleted };
  }, [files, findings]);

  const width = 900;
  const maxNodes = Math.max(graph.subsystems.length, graph.visibleFiles.length, 2);
  const height = Math.max(250, maxNodes * 48 + 44);

  const originX = 110;
  const originW = 164;
  const originY = height / 2;

  const subX = 360;
  const subW = 178;

  const fileX = 630;
  const fileW = 240;

  const subY = (idx: number) => {
    const count = graph.subsystems.length;
    if (count <= 1) return height / 2;
    const pad = 42;
    return pad + (idx * (height - pad * 2)) / (count - 1);
  };

  const fileY = (idx: number) => {
    const count = graph.visibleFiles.length;
    if (count <= 1) return height / 2;
    const pad = 34;
    return pad + (idx * (height - pad * 2)) / (count - 1);
  };

  function edgeColor(errors: number, warnings: number, binary: boolean): string {
    if (binary) return "var(--line-strong)";
    if (errors > 0) return "var(--danger)";
    if (warnings > 0) return "var(--amber-brand)";
    return "var(--seg-done)";
  }

  return (
    <div
      className={cn(
        "panel shrink-0",
        compact ? "p-2.5 overflow-hidden" : "p-3 overflow-x-auto",
      )}
      data-testid="change-flow-diagram"
    >
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 px-1 pb-2">
        <h3 className="text-sm font-semibold text-ink">Where the change goes</h3>
        <p className="text-[13px] text-ink-subtle">
          {graph.visibleFiles.length < files.length
            ? `${graph.visibleFiles.length} of ${files.length} files, worst first. `
            : ""}
          Thicker means more lines changed.
        </p>
      </div>

      <div className={compact ? "w-full" : "mx-auto min-w-[760px] max-w-[1040px]"}>
        <svg
          viewBox={`0 0 ${width} ${height}`}
          className="w-full h-auto block"
          role="img"
          aria-label="Change flow from snapshot to subsystems and changed files"
        >
          {/* Edges: Origin -> Subsystems */}
          {graph.subsystems.map((sub, i) => {
            const x1 = originX + originW / 2;
            const y1 = originY;
            const x2 = subX - subW / 2 + 89;
            const y2 = subY(i);
            const cx1 = x1 + 56;
            const cx2 = x2 - 56;
            const active = !hoveredSub && !hoveredFile ? true : hoveredSub === sub.name;
            const stroke = edgeColor(sub.errors, sub.warnings, false);
            return (
              <path
                key={`o-${sub.name}`}
                d={`M ${x1} ${y1} C ${cx1} ${y1}, ${cx2} ${y2}, ${x2} ${y2}`}
                fill="none"
                stroke={stroke}
                strokeLinecap="round"
                strokeWidth={Math.min(12, 2 + sub.files * 1.5)}
                strokeOpacity={active ? 0.75 : 0.18}
                className="transition-opacity duration-150"
              />
            );
          })}

          {/* Edges: Subsystems -> Files */}
          {graph.visibleFiles.map((entry, fi) => {
            const si = graph.subIndex.get(entry.subsystem) ?? 0;
            const x1 = subX + subW / 2 + 89;
            const y1 = subY(si);
            const x2 = fileX - 10;
            const y2 = fileY(fi);
            const cx1 = x1 + 48;
            const cx2 = x2 - 48;
            const isHighlighted =
              (!hoveredSub && !hoveredFile) ||
              hoveredSub === entry.subsystem ||
              hoveredFile === entry.file.path ||
              selectedFile === entry.file.path;
            const stroke = edgeColor(entry.errors, entry.warnings, entry.file.binary);
            return (
              <path
                key={`f-${entry.file.path}`}
                d={`M ${x1} ${y1} C ${cx1} ${y1}, ${cx2} ${y2}, ${x2} ${y2}`}
                fill="none"
                stroke={stroke}
                strokeLinecap="round"
                strokeWidth={Math.min(9, 1.5 + Math.sqrt(entry.added + entry.deleted) * 0.7)}
                strokeDasharray={entry.file.binary ? "4 4" : undefined}
                strokeOpacity={isHighlighted ? 0.75 : 0.18}
                className="transition-opacity duration-150"
              />
            );
          })}

          {/* Origin Node */}
          <foreignObject x={originX - originW / 2} y={originY - 40} width={originW} height={80}>
            <div className="h-full rounded-[10px] border border-line-strong bg-surface p-2.5 flex flex-col justify-between">
              <div className="truncate text-[13px] font-semibold text-ink">
                <span className="truncate">{title}</span>
              </div>
              <div className="font-mono text-[11px] text-ink-subtle truncate">
                {baseSha && headSha ? `${shortSha(baseSha)}..${shortSha(headSha)}` : `${files.length} changed file(s)`}
              </div>
              <div className="flex items-center justify-between text-xs tabular-nums">
                <span>
                  <span className="text-add-ink">+{graph.totalAdded}</span>{" "}
                  <span className="text-del-ink">-{graph.totalDeleted}</span>
                </span>
                <span
                  className={cn(
                    "capitalize",
                    riskLevel === "high" ? "text-danger" : riskLevel === "medium" ? "text-amber-ink" : "text-ink-subtle",
                  )}
                >
                  risk {riskScore}/10
                </span>
              </div>
            </div>
          </foreignObject>

          {/* Subsystem Nodes */}
          {graph.subsystems.map((sub, i) => {
            const active = hoveredSub === sub.name;
            return (
              <foreignObject key={sub.name} x={subX - subW / 2 + 89} y={subY(i) - 20} width={subW} height={40}>
                <button
                  type="button"
                  onMouseEnter={() => setHoveredSub(sub.name)}
                  onMouseLeave={() => setHoveredSub(null)}
                  onClick={() => onSelectSubsystem?.(sub.name)}
                  className={cn(
                    "w-full h-full rounded-lg border px-2.5 flex items-center justify-between gap-2 text-left cursor-pointer transition-[border-color,background-color] duration-150",
                    active
                      ? "bg-surface-hover border-line-strong"
                      : "bg-surface border-line hover:border-line-strong",
                  )}
                >
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className="text-xs font-medium text-ink truncate">{sub.name}</span>
                  </div>
                  {sub.findings > 0 ? (
                    <span className={cn("patch", sub.errors > 0 ? "patch-error" : sub.warnings > 0 ? "patch-warning" : "patch-info")}>
                      <PatchGlyph />
                      {sub.findings > 1 ? sub.findings : null}
                    </span>
                  ) : (
                    <span className="shrink-0 text-xs text-ink-subtle">{plural(sub.files, "file")}</span>
                  )}
                </button>
              </foreignObject>
            );
          })}

          {/* Changed File Nodes */}
          {graph.visibleFiles.map((entry, fi) => {
            const isSelected = selectedFile === entry.file.path;
            const fileName = entry.file.path.split("/").pop() ?? entry.file.path;
            return (
              <foreignObject key={entry.file.path} x={fileX - 10} y={fileY(fi) - 18} width={fileW} height={36}>
                <button
                  type="button"
                  data-testid={`flow-file-${entry.file.path}`}
                  onMouseEnter={() => {
                    setHoveredFile(entry.file.path);
                    setHoveredSub(entry.subsystem);
                  }}
                  onMouseLeave={() => {
                    setHoveredFile(null);
                    setHoveredSub(null);
                  }}
                  onClick={() => onSelectFile?.(entry.file.path)}
                  className={cn(
                    "w-full h-full rounded-lg border px-2.5 flex items-center justify-between gap-2 text-left cursor-pointer transition-[border-color,background-color] duration-150",
                    isSelected
                      ? "bg-surface-hover border-ink"
                      : "bg-surface border-line hover:border-line-strong",
                  )}
                >
                  <div className="flex items-center gap-1.5 min-w-0">
                    {entry.findings > 0 ? (
                      <span className={cn("patch", entry.errors > 0 ? "patch-error" : entry.warnings > 0 ? "patch-warning" : "patch-info")}>
                        <PatchGlyph />
                      </span>
                    ) : null}
                    <span className="text-xs text-ink truncate" title={entry.file.path}>
                      {fileName}
                    </span>
                  </div>
                  <span className="shrink-0 text-xs tabular-nums">
                    <span className="text-add-ink">+{entry.added}</span>{" "}
                    <span className="text-del-ink">-{entry.deleted}</span>
                  </span>
                </button>
              </foreignObject>
            );
          })}
        </svg>
      </div>
    </div>
  );
}
