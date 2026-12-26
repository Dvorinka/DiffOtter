import React, { useState } from "react";
import {
  parseMarkdown,
  type AlertKind,
  type BlockNode,
  type InlineNode,
} from "@/lib/publishMarkdown";
import { cn } from "@/lib/utils";

const WRAP = "[overflow-wrap:anywhere] break-words";

function renderInline(nodes: InlineNode[], prefix: string): React.ReactNode[] {
  return nodes.map((node, index) => {
    const key = `${prefix}-i${index}`;
    switch (node.type) {
      case "text":
        return <React.Fragment key={key}>{node.value}</React.Fragment>;
      case "code":
        return (
          <code
            key={key}
            className="rounded-[5px] bg-surface-inset px-1.5 py-0.5 font-mono text-[12px] leading-relaxed text-ink [overflow-wrap:anywhere]"
          >
            {node.value}
          </code>
        );
      case "strong":
        return <strong key={key} className="font-semibold text-ink">{renderInline(node.children, key)}</strong>;
      case "em":
        return <em key={key}>{renderInline(node.children, key)}</em>;
      case "del":
        return <del key={key} className="text-ink-subtle">{renderInline(node.children, key)}</del>;
      case "link":
        return (
          <a
            key={key}
            href={node.href}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-ink underline decoration-line-strong underline-offset-2 hover:decoration-ink [overflow-wrap:anywhere]"
          >
            {renderInline(node.children, key)}
          </a>
        );
      case "image":
        return (
          <img
            key={key}
            src={node.src}
            alt={node.alt}
            title={node.title}
            width={node.width}
            data-preview-chart-image={node.chart ? "true" : undefined}
            className={
              node.width
                ? "my-1 inline-block h-auto max-w-full align-middle"
                : "my-1 inline-block h-8 w-auto max-w-full align-middle"
            }
            style={node.width ? { width: node.width, maxWidth: "100%" } : undefined}
          />
        );
      case "break":
        return <br key={key} />;
      default:
        return null;
    }
  });
}

function CodeBlock({ lang, value, prefix }: { lang: string; value: string; prefix: string }): React.ReactElement {
  const isDiff = lang === "diff" || lang === "patch";
  if (!isDiff) {
    return (
      <div
        className="my-3 rounded-[8px] border border-line bg-code-bg p-3 font-mono text-[12.5px] leading-[1.6] text-ink"
        data-testid="preview-code-block"
      >
        <pre className={cn("m-0 whitespace-pre-wrap font-mono", WRAP)}>
          <code data-lang={lang || undefined}>{value}</code>
        </pre>
      </div>
    );
  }
  const lines = value.split("\n");
  return (
    <div
      className="my-3 max-w-full overflow-x-auto rounded-[8px] border border-line bg-code-bg font-mono text-[12.5px] leading-[1.55] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ink)]"
      data-testid="preview-diff-block"
      role="group"
      aria-label="Diff block"
      tabIndex={0}
    >
      {lines.map((line, index) => {
        const headerLine =
          line.startsWith("diff --git ") ||
          line.startsWith("index ") ||
          line.startsWith("--- ") ||
          line.startsWith("+++ ");
        const hunk = line.startsWith("@@");
        const added = !headerLine && line.startsWith("+");
        const deleted = !headerLine && line.startsWith("-");
        const tone = headerLine
          ? "bg-surface-inset text-ink-subtle"
          : hunk
            ? "bg-info-soft text-ink-muted"
            : added
              ? "bg-add-bg text-add-ink"
              : deleted
                ? "bg-del-bg text-del-ink"
                : "text-ink-muted";
        return (
          <div
            key={`${prefix}-line-${index}`}
            data-diff-line={added ? "add" : deleted ? "del" : hunk ? "hunk" : headerLine ? "file" : "context"}
            className={cn("min-w-max px-3 py-0.5 whitespace-pre", tone)}
          >
            {line || " "}
          </div>
        );
      })}
    </div>
  );
}

const ALERT_TITLES: Record<AlertKind, string> = {
  note: "Note",
  tip: "Tip",
  important: "Important",
  warning: "Warning",
  caution: "Caution",
};

const ALERT_STYLES: Record<AlertKind, string> = {
  note: "border-line-strong bg-surface-inset",
  tip: "border-ok-border bg-ok-soft",
  important: "border-line-strong bg-surface-inset",
  warning: "border-amber-border bg-amber-soft",
  caution: "border-danger-border bg-danger-soft",
};

function DetailsBlock({
  open,
  summary,
  children,
  prefix,
}: {
  open: boolean;
  summary: InlineNode[];
  children: React.ReactNode;
  prefix: string;
}): React.ReactElement {
  const [isOpen, setIsOpen] = useState(open);
  return (
    <details
      open={isOpen}
      onToggle={(event) => setIsOpen(event.currentTarget.open)}
      data-testid="preview-details"
      className="my-3 rounded-[8px] border border-line bg-surface"
    >
      <summary className="cursor-pointer select-none list-inside px-3 py-2 text-[13px] font-semibold text-ink hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ink)]">
        {renderInline(summary, `${prefix}-summary`)}
      </summary>
      <div className="border-t border-line px-3 py-2.5">{children}</div>
    </details>
  );
}

function alignClass(align: "left" | "center" | "right" | null): string {
  return align === "center" ? "text-center" : align === "right" ? "text-right" : "text-left";
}

function inlineText(nodes: InlineNode[]): string {
  let out = "";
  for (const node of nodes) {
    if (node.type === "text" || node.type === "code") out += node.value;
    else if (node.type === "image") out += node.alt;
    else if (node.type === "break") out += " ";
    else out += inlineText(node.children);
  }
  return out;
}

function hasScorecardImage(nodes: InlineNode[]): boolean {
  for (const node of nodes) {
    if (node.type === "image" && node.chart && node.width === 64) return true;
    if (
      (node.type === "strong" || node.type === "em" || node.type === "del" || node.type === "link") &&
      hasScorecardImage(node.children)
    ) {
      return true;
    }
  }
  return false;
}

function renderBlock(block: BlockNode, key: string): React.ReactNode {
  switch (block.type) {
    case "heading": {
      const tag = block.level <= 2 ? "h2" : block.level === 3 ? "h3" : block.level === 4 ? "h4" : block.level === 5 ? "h5" : "h6";
      const Heading = tag as "h2" | "h3" | "h4" | "h5" | "h6";
      const style =
        tag === "h2"
          ? "mt-5 mb-2 border-b border-line pb-1.5 text-[18px] font-semibold leading-snug tracking-[-0.015em] text-ink first:mt-0"
          : tag === "h3"
            ? "mt-4 mb-1.5 text-[15px] font-semibold leading-snug text-ink"
            : "mt-3.5 mb-1 text-[14px] font-semibold leading-snug text-ink";
      return (
        <Heading key={key} className={cn(style, WRAP)}>
          {renderInline(block.children, key)}
        </Heading>
      );
    }
    case "paragraph":
      return (
        <p key={key} className={cn("my-2.5 text-[14px] leading-[1.58] text-ink first:mt-0 last:mb-0", WRAP)}>
          {renderInline(block.children, key)}
        </p>
      );
    case "code":
      return <CodeBlock key={key} lang={block.lang} value={block.value} prefix={key} />;
    case "list": {
      const hasTasks = block.items.some((item) => item.checked !== null);
      const List = block.ordered ? "ol" : "ul";
      const listStyle = hasTasks
        ? "list-none pl-0"
        : block.ordered
          ? "list-decimal pl-5"
          : "list-disc pl-5";
      return (
        <List
          key={key}
          start={block.ordered && block.start !== 1 ? block.start : undefined}
          className={cn("my-2.5 min-w-0 space-y-1.5 text-[14px] leading-[1.55] text-ink marker:text-ink-subtle", listStyle)}
        >
          {block.items.map((item, itemIndex) => {
            const itemKey = `${key}-li${itemIndex}`;
            const content = renderBlocks(item.children, itemKey);
            if (item.checked !== null) {
              return (
                <li key={itemKey} className="flex min-w-0 items-start gap-2">
                  <input
                    type="checkbox"
                    checked={item.checked}
                    disabled
                    readOnly
                    aria-label={item.checked ? "Completed task" : "Incomplete task"}
                    className="mt-1 size-3.5 shrink-0 accent-[var(--ink)]"
                  />
                  <div className="min-w-0 flex-1">{content}</div>
                </li>
              );
            }
            return (
              <li key={itemKey} className="min-w-0 [&>p]:my-0 [&>p]:text-[14px]">
                {content}
              </li>
            );
          })}
        </List>
      );
    }
    case "table": {
      const scorecard = block.rows.some((row) => row.some((cell) => hasScorecardImage(cell)));
      const wide = !scorecard && block.rows.some((row) => row.some((cell) => inlineText(cell).length > 80));
      return (
        <div
          key={key}
          tabIndex={0}
          role="region"
          aria-label="Rendered table"
          data-testid="preview-table"
          data-scorecard-table={scorecard ? "true" : undefined}
          className="my-3 max-w-full overflow-x-auto rounded-[8px] border border-line focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ink)]"
        >
          <table
            className={cn(
              "w-full border-collapse text-left text-[13px] leading-[1.5]",
              wide && "min-w-[32rem]",
              scorecard && "preview-scorecard-table",
            )}
          >
            <thead className="bg-surface-inset">
              <tr>
                {block.header.map((cell, cellIndex) => (
                  <th
                    key={`${key}-th${cellIndex}`}
                    scope="col"
                    className={cn(
                      "min-w-[4rem] border-b border-line font-semibold text-ink break-words",
                      scorecard ? "px-1 py-2 text-[11px] leading-[1.35] sm:px-2.5 sm:text-[13px]" : "px-2.5 py-2",
                      alignClass(block.align[cellIndex] ?? null),
                    )}
                  >
                    {renderInline(cell, `${key}-th${cellIndex}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {block.rows.map((row, rowIndex) => (
                <tr key={`${key}-tr${rowIndex}`} className="align-top">
                  {row.map((cell, cellIndex) => (
                    <td
                      key={`${key}-td${rowIndex}-${cellIndex}`}
                      className={cn(
                        "min-w-[4rem] border-t border-line text-ink-muted [overflow-wrap:anywhere]",
                        scorecard ? "px-1 py-1.5 text-[11.5px] leading-[1.4] sm:px-2.5 sm:py-2 sm:text-[13px]" : "px-2.5 py-2",
                        alignClass(block.align[cellIndex] ?? null),
                      )}
                    >
                      {renderInline(cell, `${key}-td${rowIndex}-${cellIndex}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    }
    case "blockquote":
      return (
        <blockquote
          key={key}
          data-testid="preview-blockquote"
          className="my-3 border-l-[3px] border-line-strong pl-3.5 text-ink-muted"
        >
          {renderBlocks(block.children, key)}
        </blockquote>
      );
    case "alert":
      return (
        <div
          key={key}
          role="note"
          data-testid="preview-notice"
          data-notice-kind={block.kind}
          className={cn("my-3 rounded-[8px] border px-3 py-3 sm:px-3.5 sm:py-2.5", ALERT_STYLES[block.kind])}
        >
          <p className="m-0 text-[12.5px] font-semibold text-ink">{ALERT_TITLES[block.kind]}</p>
          <div className="mt-1.5 text-[13.5px] leading-[1.62] text-ink-muted sm:leading-[1.58]">{renderBlocks(block.children, key)}</div>
        </div>
      );
    case "details":
      return (
        <DetailsBlock key={key} open={block.open} summary={block.summary} prefix={key}>
          {renderBlocks(block.children, key)}
        </DetailsBlock>
      );
    case "reviewHero":
      return (
        <div key={key} data-testid="preview-review-hero" data-hero-state={block.state} className="my-3">
          <img
            data-theme-variant="light"
            src={block.lightSrc}
            alt=""
            width={block.width}
            className="block h-auto w-full rounded-[8px] dark:hidden"
            style={{ maxWidth: block.width }}
          />
          <img
            data-theme-variant="dark"
            src={block.darkSrc}
            alt=""
            width={block.width}
            className="hidden h-auto w-full rounded-[8px] dark:block"
            style={{ maxWidth: block.width }}
          />
        </div>
      );
    case "hr":
      return <hr key={key} className="my-4 border-0 border-t border-line" />;
    default:
      return null;
  }
}

function renderReviewChart(block: Extract<BlockNode, { type: "reviewChart" }>, key: string): React.ReactElement {
  return (
    <div
      key={key}
      data-testid="preview-review-chart"
      className="min-w-0 flex-1 basis-[280px] max-w-[320px]"
    >
      <img
        data-theme-variant="light"
        src={block.lightSrc}
        alt={block.alt}
        width={block.width}
        className="block h-auto w-full dark:hidden"
      />
      <img
        data-theme-variant="dark"
        src={block.darkSrc}
        alt={block.alt}
        width={block.width}
        className="hidden h-auto w-full dark:block"
      />
    </div>
  );
}

function renderBlocks(blocks: BlockNode[], prefix: string): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  for (let index = 0; index < blocks.length; index++) {
    const block = blocks[index];
    if (!block) continue;
    const key = `${prefix}-b${index}`;
    if (block.type === "reviewChart") {
      const charts: Array<Extract<BlockNode, { type: "reviewChart" }>> = [block];
      let next = index + 1;
      while (next < blocks.length) {
        const candidate = blocks[next];
        if (!candidate || candidate.type !== "reviewChart") break;
        charts.push(candidate);
        next++;
      }
      out.push(
        <div
          key={`${key}-charts`}
          data-testid="preview-review-charts"
          className="my-3 flex max-w-full flex-wrap items-start gap-3"
        >
          {charts.map((chart, chartIndex) => renderReviewChart(chart, `${key}-chart${chartIndex}`))}
        </div>,
      );
      index = next - 1;
      continue;
    }
    out.push(renderBlock(block, key));
  }
  return out;
}

export interface PublishMarkdownProps {
  source: string;
  testId?: string;
}

/** Safe GitHub-style reading view for a stored preview body. `source` is never
 * mutated; the exact Markdown remains available in the sheet's source view. */
export function PublishMarkdown({ source, testId }: PublishMarkdownProps): React.ReactElement {
  const blocks = React.useMemo(() => parseMarkdown(source), [source]);
  return (
    <div
      data-testid={testId}
      className="min-w-0 text-[14px] leading-[1.58] text-ink [&>*:first-child]:mt-0 [&>*:last-child]:mb-0"
    >
      {renderBlocks(blocks, "md")}
    </div>
  );
}
