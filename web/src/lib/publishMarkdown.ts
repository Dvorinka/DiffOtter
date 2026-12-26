/**
 * A small, strict, dependency-free Markdown reader for the Review Desk publish
 * preview. It renders the safe subset GitHub comments use: headings,
 * paragraphs, lists, task lists, tables, blockquotes and alerts, fenced code
 * and diff blocks, links, emphasis, inline code and a single allowlisted
 * details/summary pattern. Raw HTML is never parsed as markup, images are
 * limited to bundled Brand artwork and fixed renderer chart pieces, and the
 * exact source stays untouched in the caller for copy and publishing.
 */

import { parseReviewChartSource, resolveReviewChartUrl } from "./reviewCharts.ts";

export type InlineNode =
  | { type: "text"; value: string }
  | { type: "code"; value: string }
  | { type: "strong"; children: InlineNode[] }
  | { type: "em"; children: InlineNode[] }
  | { type: "del"; children: InlineNode[] }
  | { type: "link"; href: string; children: InlineNode[] }
  | {
      type: "image";
      src: string;
      alt: string;
      fallback: string;
      width?: number;
      title?: string;
      chart?: boolean;
    }
  | { type: "break" };

export interface ListItem {
  children: BlockNode[];
  checked: boolean | null;
}

export type AlertKind = "note" | "tip" | "important" | "warning" | "caution";

export type BlockNode =
  | { type: "heading"; level: 1 | 2 | 3 | 4 | 5 | 6; children: InlineNode[] }
  | { type: "paragraph"; children: InlineNode[] }
  | { type: "code"; lang: string; value: string }
  | { type: "list"; ordered: boolean; start: number; items: ListItem[] }
  | {
      type: "table";
      align: Array<"left" | "center" | "right" | null>;
      header: InlineNode[][];
      rows: InlineNode[][][];
    }
  | { type: "blockquote"; children: BlockNode[] }
  | { type: "alert"; kind: AlertKind; children: BlockNode[] }
  | { type: "details"; open: boolean; summary: InlineNode[]; children: BlockNode[] }
  | { type: "hr" }
  | {
      type: "reviewHero";
      lightSrc: string;
      darkSrc: string;
      width: number;
      state: "clean" | "attention" | "incomplete";
    }
  | {
      type: "reviewChart";
      lightSrc: string;
      darkSrc: string;
      alt: string;
      width: number;
    };

/** Legacy two-line theme-aware review hero emitted by the first design
 * renderer. Any valid operator static base maps to the same bundled clean
 * artwork; only the fixed filenames and theme fragments are accepted. */
export const REVIEW_HERO = {
  lightLine:
    '<img src="https://static.diffotter.example/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
  darkLine:
    '<img src="https://static.diffotter.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
  lightSrc: "/brand/review-hero-light.png",
  darkSrc: "/brand/review-hero-dark.png",
  width: 360,
} as const;

const LEGACY_HERO_LIGHT = /^<img src="([^"]+)#gh-light-mode-only" alt="" width="360">$/;
const LEGACY_HERO_DARK = /^<img src="([^"]+)#gh-dark-mode-only" alt="" width="360">$/;

const REVIEW_HERO_STATES: Record<
  string,
  { state: "clean" | "attention" | "incomplete"; lightSrc: string; darkSrc: string }
> = {
  "review-hero-light.png": {
    state: "clean",
    lightSrc: "/brand/review-hero-light.png",
    darkSrc: "/brand/review-hero-dark.png",
  },
  "review-hero-attention-light.png": {
    state: "attention",
    lightSrc: "/brand/review-hero-attention-light.png",
    darkSrc: "/brand/review-hero-attention-dark.png",
  },
  "review-hero-incomplete-light.png": {
    state: "incomplete",
    lightSrc: "/brand/review-hero-incomplete-light.png",
    darkSrc: "/brand/review-hero-incomplete-dark.png",
  },
};

interface ReviewHeroBlock {
  type: "reviewHero";
  lightSrc: string;
  darkSrc: string;
  width: number;
  state: "clean" | "attention" | "incomplete";
}

interface ReviewChartBlock {
  type: "reviewChart";
  lightSrc: string;
  darkSrc: string;
  alt: string;
  width: number;
}

function isLoopbackAssetHost(hostname: string): boolean {
  const host = hostname.toLowerCase();
  return host === "localhost" || host === "127.0.0.1" || host === "::1" || host === "[::1]";
}

function rawUrlPath(value: string): string | null {
  const match = /^https?:\/\/[^/?#]+(\/[^?#]*)?/i.exec(value);
  if (!match) return null;
  return match[1] ?? "/";
}

function hasDotSegment(pathname: string): boolean {
  return pathname.split("/").some((segment) => segment === "." || segment === "..");
}

/** Validate one operator-hosted fixed asset URL and return its static base. */
function safeHeroAssetBase(raw: string, file: string): string | null {
  const value = raw.trim();
  if (!value || value.length > 600 || hasControlChars(value)) return null;
  if (/[<>"'\\%]/.test(value) || /[?#]/.test(value)) return null;
  if (!/^https?:\/\//i.test(value)) return null;
  const beforeParse = rawUrlPath(value);
  if (!beforeParse || hasDotSegment(beforeParse)) return null;
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  if (!parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash) return null;
  if (hasDotSegment(parsed.pathname)) return null;
  if (parsed.protocol === "http:" && !isLoopbackAssetHost(parsed.hostname)) return null;
  if (!parsed.pathname.endsWith(`/${file}`)) return null;
  const prefixPath = parsed.pathname.slice(0, -file.length);
  if (!prefixPath || prefixPath.includes("//")) return null;
  return `${parsed.origin}${prefixPath}`;
}

function parseReviewPictureAt(
  lines: string[],
  i: number,
): { block: ReviewHeroBlock | ReviewChartBlock; consumed: number } | null {
  const first = (lines[i] ?? "").trim();
  if (first === "<picture>") {
    const source = /^<source media="\(prefers-color-scheme: dark\)" srcset="([^"]+)">$/.exec((lines[i + 1] ?? "").trim());
    const image = /^<img src="([^"]+)" alt="([^"]*)" width="([0-9]{1,3})">$/.exec((lines[i + 2] ?? "").trim());
    const close = (lines[i + 3] ?? "").trim();
    if (!source || !image || close !== "</picture>") return null;
    const darkUrl = decodeEntities(source[1] ?? "");
    const lightUrl = decodeEntities(image[1] ?? "");
    const alt = decodeEntities(image[2] ?? "");
    const width = Number.parseInt(image[3] ?? "", 10);
    if (!Number.isFinite(width) || width < 1 || width > 640) return null;

    if (alt === "" && width === 360) {
      const darkMatch = /^(https?:\/\/[^\s<>"'?#]+)\/(review-hero-[a-z-]*(?:dark|light)\.png)$/.exec(darkUrl);
      const lightMatch = /^(https?:\/\/[^\s<>"'?#]+)\/(review-hero-[a-z-]*(?:dark|light)\.png)$/.exec(lightUrl);
      if (darkMatch && lightMatch) {
        const darkFile = darkMatch[2] ?? "";
        const lightFile = lightMatch[2] ?? "";
        const stateInfo = REVIEW_HERO_STATES[lightFile];
        if (stateInfo && darkFile === stateInfo.darkSrc.split("/").pop()) {
          const darkBase = safeHeroAssetBase(darkUrl, darkFile);
          const lightBase = safeHeroAssetBase(lightUrl, lightFile);
          if (darkBase && lightBase && darkBase === lightBase) {
            return {
              block: {
                type: "reviewHero",
                lightSrc: stateInfo.lightSrc,
                darkSrc: stateInfo.darkSrc,
                width: 360,
                state: stateInfo.state,
              },
              consumed: 4,
            };
          }
        }
      }
      return null;
    }

    const darkChart = parseReviewChartSource(darkUrl);
    const lightChart = parseReviewChartSource(lightUrl);
    if (!darkChart || !lightChart) return null;
    if (darkChart.base !== lightChart.base) return null;
    if (!lightChart.file.endsWith("-light.svg") || !darkChart.file.endsWith("-dark.svg")) return null;
    if (lightChart.file.slice(0, -"-light.svg".length) !== darkChart.file.slice(0, -"-dark.svg".length)) return null;
    return {
      block: {
        type: "reviewChart",
        lightSrc: lightChart.local,
        darkSrc: darkChart.local,
        alt,
        width,
      },
      consumed: 4,
    };
  }
  const second = (lines[i + 1] ?? "").trim();
  const legacyLight = LEGACY_HERO_LIGHT.exec(first);
  const legacyDark = LEGACY_HERO_DARK.exec(second);
  if (legacyLight && legacyDark) {
    const lightBase = safeHeroAssetBase(decodeEntities(legacyLight[1] ?? ""), "review-hero-light.png");
    const darkBase = safeHeroAssetBase(decodeEntities(legacyDark[1] ?? ""), "review-hero-dark.png");
    if (lightBase && darkBase && lightBase === darkBase) {
      return {
        block: {
          type: "reviewHero",
          lightSrc: REVIEW_HERO.lightSrc,
          darkSrc: REVIEW_HERO.darkSrc,
          width: REVIEW_HERO.width,
          state: "clean",
        },
        consumed: 2,
      };
    }
  }
  return null;
}

const TRUSTED_BRAND_IMAGES: Record<string, string> = {
  "/brand/diffotter-mark.svg": "/brand/diffotter-mark.svg",
  "/brand/diffotter-mark-dark.svg": "/brand/diffotter-mark-dark.svg",
  "/brand/diffotter-logo.svg": "/brand/diffotter-logo.svg",
  "/brand/diffotter-logo-dark.svg": "/brand/diffotter-logo-dark.svg",
  "assets/diffotter-mark.svg": "/brand/diffotter-mark.svg",
  "assets/diffotter-mark-dark.svg": "/brand/diffotter-mark-dark.svg",
  "assets/diffotter-logo.svg": "/brand/diffotter-logo.svg",
  "assets/diffotter-logo-dark.svg": "/brand/diffotter-logo-dark.svg",
};

const NAMED_ENTITIES: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: "\u00a0",
};

/** Decode only the small entity set the shared Go renderer produces. Text is
 * always emitted as React text, never as HTML. */
export function decodeEntities(value: string): string {
  if (!value.includes("&")) return value;
  return value.replace(/&(#x?[0-9a-fA-F]+|[a-zA-Z]+);/g, (whole, body: string) => {
    if (body.startsWith("#")) {
      const hex = body[1] === "x" || body[1] === "X";
      const code = Number.parseInt(body.slice(hex ? 2 : 1), hex ? 16 : 10);
      if (!Number.isFinite(code) || code <= 0 || code > 0x10ffff) return whole;
      if (code < 0x20 && code !== 0x09 && code !== 0x0a && code !== 0x0d) return whole;
      try {
        return String.fromCodePoint(code);
      } catch {
        return whole;
      }
    }
    return NAMED_ENTITIES[body.toLowerCase()] ?? whole;
  });
}

function hasControlChars(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/** Link targets stay http(s) only. Unsupported schemes render as text. */
export function safeLinkHref(raw: string): string | null {
  const value = decodeEntities(raw.trim());
  if (!value || hasControlChars(value)) return null;
  if (!/^https?:\/\//i.test(value)) return null;
  try {
    const parsed = new URL(value);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
    return value;
  } catch {
    return null;
  }
}

/** Images are limited to the approved local Brand kit. Everything else falls
 * back to readable text and never triggers a request. */
export function resolveTrustedImage(raw: string): string | null {
  const value = raw.trim();
  if (!value || value.includes("..") || hasControlChars(value)) return null;
  return TRUSTED_BRAND_IMAGES[value] ?? null;
}

export function trustedBrandImages(): string[] {
  return Object.keys(TRUSTED_BRAND_IMAGES);
}

function isBlank(line: string): boolean {
  return line.trim().length === 0;
}

function leadingSpaces(line: string): number {
  let n = 0;
  while (n < line.length && line[n] === " ") n++;
  return n;
}

function stripIndent(line: string, count: number): string {
  let n = 0;
  while (n < count && n < line.length && line[n] === " ") n++;
  return line.slice(n);
}

function trimTrailingHardBreak(line: string): string {
  return line.replace(/[ ]+$/, "");
}

function findClosingBackticks(input: string, start: number, run: number): number {
  const needle = "`".repeat(run);
  let idx = input.indexOf(needle, start);
  while (idx !== -1) {
    const before = idx === 0 || input[idx - 1] !== "`";
    const after = idx + run >= input.length || input[idx + run] !== "`";
    if (before && after) return idx;
    idx = input.indexOf(needle, idx + 1);
  }
  return -1;
}

function isEscapable(ch: string): boolean {
  return "\\`*_{}[]()#+-.!>|~".includes(ch);
}

function findUnescaped(input: string, needle: string, from: number): number {
  let idx = input.indexOf(needle, from);
  while (idx !== -1) {
    if (input[idx - 1] !== "\\") return idx;
    idx = input.indexOf(needle, idx + needle.length);
  }
  return -1;
}

function isWordChar(ch: string | undefined): boolean {
  return Boolean(ch && /[A-Za-z0-9_]/.test(ch));
}

function matchLinkLike(
  input: string,
  bracketIndex: number,
): { label: string; url: string; end: number } | null {
  let depth = 0;
  let close = -1;
  for (let i = bracketIndex; i < input.length; i++) {
    const ch = input[i];
    if (ch === "\\") {
      i++;
      continue;
    }
    if (ch === "`") {
      let run = 1;
      while (input[i + run] === "`") run++;
      const end = findClosingBackticks(input, i + run, run);
      if (end !== -1) {
        i = end + run - 1;
        continue;
      }
    }
    if (ch === "[") depth++;
    else if (ch === "]") {
      depth--;
      if (depth === 0) {
        close = i;
        break;
      }
    }
  }
  if (close === -1 || input[close + 1] !== "(") return null;
  const label = input.slice(bracketIndex + 1, close);
  let i = close + 2;
  while (i < input.length && /\s/.test(input[i] ?? "")) i++;
  let url = "";
  if (input[i] === "<") {
    const endAngle = input.indexOf(">", i + 1);
    if (endAngle === -1) return null;
    url = input.slice(i + 1, endAngle);
    i = endAngle + 1;
  } else {
    let depthParen = 0;
    const urlStart = i;
    while (i < input.length) {
      const ch = input[i] ?? "";
      if (ch === "\\" && i + 1 < input.length) {
        i += 2;
        continue;
      }
      if (ch === "(") depthParen++;
      else if (ch === ")") {
        if (depthParen === 0) break;
        depthParen--;
      } else if (/\s/.test(ch)) {
        break;
      }
      i++;
    }
    url = input.slice(urlStart, i);
  }
  while (i < input.length && /\s/.test(input[i] ?? "")) i++;
  // Optional quoted title.
  if (input[i] === '"' || input[i] === "'") {
    const quote = input[i];
    i++;
    while (i < input.length && input[i] !== quote) {
      if (input[i] === "\\") i++;
      i++;
    }
    if (input[i] === quote) i++;
    while (i < input.length && /\s/.test(input[i] ?? "")) i++;
  }
  if (input[i] !== ")") return null;
  url = url.replace(/\\([()])/g, "$1");
  return { label, url, end: i + 1 };
}

function trimAutolink(raw: string): string {
  let value = raw;
  while (/[.,;:!?]$/.test(value)) value = value.slice(0, -1);
  while (value.endsWith(")") && (value.match(/\(/g) ?? []).length < (value.match(/\)/g) ?? []).length) {
    value = value.slice(0, -1);
    while (/[.,;:!?]$/.test(value)) value = value.slice(0, -1);
  }
  return value;
}

function plainText(nodes: InlineNode[]): string {
  let out = "";
  for (const node of nodes) {
    if (node.type === "text" || node.type === "code") out += node.value;
    else if (node.type === "break") out += " ";
    else if (node.type === "image") out += node.fallback;
    else out += plainText(node.children);
  }
  return out;
}

/** Parse one renderer-emitted chart <img> tag. The URL must map to a fixed
 * bundled chart file, so raw or remote HTML never becomes a live image. */
function parseInlineChartImage(tag: string): InlineNode | null {
  const match = /^<img src="([^"]+)" alt="([^"]*)"(?: title="([^"]*)")? width="([0-9]{1,3})">$/.exec(tag);
  if (!match) return null;
  const src = resolveReviewChartUrl(decodeEntities(match[1] ?? ""));
  if (!src) return null;
  const width = Number.parseInt(match[4] ?? "", 10);
  if (!Number.isFinite(width) || width < 1 || width > 640) return null;
  const alt = decodeEntities(match[2] ?? "");
  const title = match[3] === undefined ? undefined : decodeEntities(match[3]);
  return {
    type: "image",
    src,
    alt,
    fallback: alt,
    width,
    ...(title ? { title } : {}),
    chart: true,
  };
}

function parseInlineChartLink(raw: string): InlineNode | null {
  const match = /^<a href="([^"]+)">(<img [^>]+>)<\/a>$/.exec(raw);
  if (!match) return null;
  const href = safeLinkHref(match[1] ?? "");
  const image = parseInlineChartImage(match[2] ?? "");
  if (!href || !image) return null;
  return { type: "link", href, children: [image] };
}

function parseInline(input: string, depth: number): InlineNode[] {
  if (depth > 8) return [{ type: "text", value: decodeEntities(input) }];
  const nodes: InlineNode[] = [];
  let text = "";
  const pushText = (value: string) => {
    if (value) text += value;
  };
  const flushText = () => {
    if (text) {
      nodes.push({ type: "text", value: decodeEntities(text) });
      text = "";
    }
  };
  const pushNode = (node: InlineNode) => {
    flushText();
    nodes.push(node);
  };

  let i = 0;
  while (i < input.length) {
    const ch = input[i] ?? "";

    if (ch === "\n") {
      pushNode({ type: "break" });
      i++;
      continue;
    }

    if (ch === "\\" && i + 1 < input.length) {
      const next = input[i + 1] ?? "";
      if (next === "\n") {
        pushNode({ type: "break" });
        i += 2;
        continue;
      }
      if (isEscapable(next)) {
        pushText(next);
        i += 2;
        continue;
      }
    }

    if (ch === "`") {
      let run = 1;
      while (input[i + run] === "`") run++;
      const close = findClosingBackticks(input, i + run, run);
      if (close !== -1) {
        let code = input.slice(i + run, close).replace(/\n/g, " ");
        if (code.length > 1 && code.startsWith(" ") && code.endsWith(" ") && code.trim().length > 0) {
          code = code.slice(1, -1);
        }
        pushNode({ type: "code", value: code });
        i = close + run;
        continue;
      }
    }

    if (ch === "!" && input[i + 1] === "[") {
      const link = matchLinkLike(input, i + 1);
      if (link) {
        const alt = decodeEntities(link.label.replace(/\\(.)/g, "$1").replace(/[*_`~]/g, ""));
        const trusted = resolveTrustedImage(link.url);
        if (trusted) {
          pushNode({ type: "image", src: trusted, alt, fallback: alt || "image" });
        } else {
          pushNode({ type: "text", value: alt ? `[Image: ${alt}]` : "[Image]" });
        }
        i = link.end;
        continue;
      }
    }

    if (ch === "[") {
      const link = matchLinkLike(input, i);
      if (link) {
        const children = parseInline(link.label, depth + 1);
        const href = safeLinkHref(link.url);
        if (href) {
          pushNode({ type: "link", href, children });
        } else {
          pushNode({ type: "text", value: `[${plainText(children)}](${decodeEntities(link.url)})` });
        }
        i = link.end;
        continue;
      }
    }

    if (ch === "<") {
      const rest = input.slice(i);
      if (/^<picture>/i.test(rest)) {
        const close = rest.toLowerCase().indexOf("</picture>");
        if (close !== -1) {
          const raw = rest.slice(0, close + "</picture>".length);
          pushText(raw);
          i += raw.length;
          continue;
        }
      }
      if (/^<a\s/i.test(rest)) {
        const close = rest.toLowerCase().indexOf("</a>");
        if (close === -1) {
          pushText(rest);
          i = input.length;
          continue;
        }
        const raw = rest.slice(0, close + "</a>".length);
        const node = parseInlineChartLink(raw);
        if (node) pushNode(node);
        else pushText(raw);
        i += raw.length;
        continue;
      }
      if (/^<img\s/i.test(rest)) {
        const end = rest.indexOf(">");
        if (end === -1) {
          pushText(rest);
          i = input.length;
          continue;
        }
        const raw = rest.slice(0, end + 1);
        const node = parseInlineChartImage(raw);
        if (node) pushNode(node);
        else pushText(raw);
        i += raw.length;
        continue;
      }
      const close = input.indexOf(">", i + 1);
      if (close !== -1) {
        const inner = input.slice(i + 1, close).trim();
        const href = /^https?:\/\//i.test(inner) ? safeLinkHref(inner) : null;
        if (href) {
          pushNode({
            type: "link",
            href,
            children: [{ type: "text", value: inner }],
          });
          i = close + 1;
          continue;
        }
      }
      if (input.startsWith("<!--", i)) {
        const end = input.indexOf("-->", i + 4);
        if (end !== -1) {
          i = end + 3;
          continue;
        }
      }
      pushText(ch);
      i++;
      continue;
    }

    if (ch === "h" || ch === "H") {
      const rest = input.slice(i);
      const urlMatch = /^https?:\/\/[^\s<>"']+/i.exec(rest);
      if (urlMatch && !isWordChar(input[i - 1])) {
        const raw = trimAutolink(urlMatch[0]);
        const href = safeLinkHref(raw);
        if (href && raw) {
          pushNode({ type: "link", href, children: [{ type: "text", value: raw }] });
          i += raw.length;
          continue;
        }
      }
    }

    if (ch === "~" && input[i + 1] === "~") {
      const close = findUnescaped(input, "~~", i + 2);
      if (close !== -1) {
        const children = parseInline(input.slice(i + 2, close), depth + 1);
        pushNode({ type: "del", children });
        i = close + 2;
        continue;
      }
    }

    if ((ch === "*" || ch === "_") && (input[i + 1] === ch)) {
      const delimiter = ch + ch;
      if (ch === "*" || !isWordChar(input[i - 1])) {
        const close = findUnescaped(input, delimiter, i + 2);
        if (close !== -1 && close > i + 2) {
          const beforeClose = input[close - 1];
          const afterClose = input[close + 2];
          const boundaryOk = ch === "*" || !isWordChar(afterClose);
          if (beforeClose !== " " && beforeClose !== "\n" && boundaryOk) {
            const children = parseInline(input.slice(i + 2, close), depth + 1);
            pushNode({ type: "strong", children });
            i = close + 2;
            continue;
          }
        }
      }
    }

    if (ch === "*" || ch === "_") {
      const next = input[i + 1];
      if (next && next !== " " && next !== "\n" && next !== ch) {
        if (ch === "*" || !isWordChar(input[i - 1])) {
          const close = findUnescaped(input, ch, i + 1);
          if (close !== -1 && close > i + 1) {
            const beforeClose = input[close - 1];
            const afterClose = input[close + 1];
            const boundaryOk = ch === "*" || !isWordChar(afterClose);
            if (beforeClose !== " " && beforeClose !== "\n" && boundaryOk) {
              const children = parseInline(input.slice(i + 1, close), depth + 1);
              pushNode({ type: "em", children });
              i = close + 1;
              continue;
            }
          }
        }
      }
    }

    pushText(ch);
    i++;
  }
  flushText();
  return nodes;
}

export function parseInlineMarkdown(source: string): InlineNode[] {
  return parseInline(source.replace(/\r\n?/g, "\n"), 0);
}

function isFenceStart(line: string): { indent: number; fence: string; lang: string } | null {
  const match = /^(\s{0,3})(`{3,}|~{3,})[ \t]*([^\s`]*)[ \t]*$/.exec(line);
  if (!match) return null;
  return { indent: (match[1] ?? "").length, fence: match[2] ?? "```", lang: (match[3] ?? "").trim() };
}

function isDetailsOpen(line: string): { open: boolean } | null {
  const match = /^<details(?:\s+open)?\s*>$/i.exec(line.trim());
  if (!match) return null;
  return { open: /\sopen\b/i.test(line) };
}

function isDetailsClose(line: string): boolean {
  return /^<\/details\s*>$/i.test(line.trim());
}

function isHeading(line: string): { level: 1 | 2 | 3 | 4 | 5 | 6; text: string } | null {
  const match = /^\s{0,3}(#{1,6})(?:[ \t]+(.*?))?[ \t]*$/.exec(line);
  if (!match) return null;
  const raw = match[2] ?? "";
  const text = raw.replace(/[ \t]+#+[ \t]*$/, "");
  return { level: match[1]?.length as 1 | 2 | 3 | 4 | 5 | 6, text };
}

function isHorizontalRule(line: string): boolean {
  return /^\s{0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$/.test(line);
}

function listMatch(line: string): { indent: number; marker: string; spacing: string; ordered: boolean; start: number; content: string } | null {
  const match = /^(\s{0,3})([-+*]|\d+[.)])([ \t]+)(.*)$/.exec(line);
  if (!match) return null;
  const marker = match[2] ?? "";
  const ordered = /\d/.test(marker);
  const start = ordered ? Number.parseInt(marker, 10) : 1;
  return {
    indent: (match[1] ?? "").length,
    marker,
    spacing: match[3] ?? " ",
    ordered,
    start: Number.isFinite(start) ? start : 1,
    content: match[4] ?? "",
  };
}

function splitTableRow(line: string): string[] {
  let source = line.trim();
  if (source.startsWith("|")) source = source.slice(1);
  if (source.endsWith("|") && source[source.length - 2] !== "\\") source = source.slice(0, -1);
  const cells: string[] = [];
  let current = "";
  let inCode = false;
  let codeRun = 0;
  for (let i = 0; i < source.length; i++) {
    const ch = source[i] ?? "";
    if (ch === "\\" && source[i + 1] === "|") {
      current += "|";
      i++;
      continue;
    }
    if (ch === "`") {
      let run = 1;
      while (source[i + run] === "`") run++;
      if (!inCode) {
        inCode = true;
        codeRun = run;
      } else if (run === codeRun) {
        inCode = false;
        codeRun = 0;
      }
      current += source.slice(i, i + run);
      i += run - 1;
      continue;
    }
    if (ch === "|" && !inCode) {
      cells.push(current.trim());
      current = "";
      continue;
    }
    current += ch;
  }
  cells.push(current.trim());
  return cells;
}

function parseTableAlign(line: string): Array<"left" | "center" | "right" | null> | null {
  if (!line.includes("|") && !/^\s*:?-+:?\s*$/.test(line)) return null;
  const cells = splitTableRow(line);
  if (cells.length === 0) return null;
  const align: Array<"left" | "center" | "right" | null> = [];
  for (const cell of cells) {
    const trimmed = cell.trim();
    if (!/^:?-+:?$/.test(trimmed)) return null;
    const left = trimmed.startsWith(":");
    const right = trimmed.endsWith(":");
    align.push(left && right ? "center" : right ? "right" : left ? "left" : null);
  }
  return align;
}

function startsBlock(lines: string[], i: number): boolean {
  const line = lines[i] ?? "";
  if (isBlank(line)) return true;
  const trimmed = line.trim();
  if (parseReviewPictureAt(lines, i)) return true;
  if (trimmed.startsWith("<!--")) return true;
  if (isFenceStart(line)) return true;
  if (isHeading(line)) return true;
  if (isHorizontalRule(line)) return true;
  if (/^\s{0,3}>/.test(line)) return true;
  if (isDetailsOpen(line)) return true;
  if (listMatch(line)) return true;
  if (line.includes("|") && i + 1 < lines.length && parseTableAlign(lines[i + 1] ?? "")) return true;
  if (leadingSpaces(line) >= 4) return true;
  return false;
}

function parseBlocks(inputLines: string[], depth = 0): BlockNode[] {
  if (depth > 12) {
    return [{ type: "paragraph", children: [{ type: "text", value: decodeEntities(inputLines.join("\n")) }] }];
  }
  const lines = inputLines.slice();
  const blocks: BlockNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i] ?? "";
    if (isBlank(line)) {
      i++;
      continue;
    }
    const trimmed = line.trim();

    if (trimmed.startsWith("<!--")) {
      let end = i;
      let found = false;
      while (end < lines.length) {
        if ((lines[end] ?? "").includes("-->")) {
          found = true;
          break;
        }
        end++;
      }
      if (found) {
        i = end + 1;
        continue;
      }
    }

    const hero = parseReviewPictureAt(lines, i);
    if (hero) {
      blocks.push(hero.block);
      i += hero.consumed;
      continue;
    }

    const details = isDetailsOpen(line);
    if (details) {
      let nest = 1;
      let end = i + 1;
      for (; end < lines.length; end++) {
        if (isDetailsOpen(lines[end] ?? "")) nest++;
        else if (isDetailsClose(lines[end] ?? "")) {
          nest--;
          if (nest === 0) break;
        }
      }
      if (end < lines.length && nest === 0) {
        const inner = lines.slice(i + 1, end);
        let summaryText = "";
        const contentLines: string[] = [];
        let summaryFound = false;
        let k = 0;
        while (k < inner.length) {
          const current = inner[k] ?? "";
          if (!summaryFound && /^\s*<summary(?:\s+[^>]*)?>/i.test(current)) {
            const inlineMatch = /^\s*<summary(?:\s+[^>]*)?>([\s\S]*?)<\/summary>\s*$/i.exec(current);
            if (inlineMatch) {
              summaryText = inlineMatch[1] ?? "";
              summaryFound = true;
              k++;
              continue;
            }
            const collected: string[] = [];
            const rest = current.replace(/^\s*<summary(?:\s+[^>]*)?>/i, "");
            collected.push(rest);
            k++;
            while (k < inner.length) {
              const nextLine = inner[k] ?? "";
              const closeIndex = nextLine.toLowerCase().indexOf("</summary>");
              if (closeIndex !== -1) {
                collected.push(nextLine.slice(0, closeIndex));
                k++;
                break;
              }
              collected.push(nextLine);
              k++;
            }
            summaryText = collected.join(" ");
            summaryFound = true;
            continue;
          }
          contentLines.push(current);
          k++;
        }
        blocks.push({
          type: "details",
          open: details.open,
          summary: parseInlineMarkdown(summaryFound ? summaryText : "Details"),
          children: parseBlocks(contentLines, depth + 1),
        });
        i = end + 1;
        continue;
      }
    }

    const fence = isFenceStart(line);
    if (fence) {
      const fenceChar = fence.fence[0] ?? "`";
      const fenceLen = fence.fence.length;
      const inner: string[] = [];
      let j = i + 1;
      let closed = false;
      for (; j < lines.length; j++) {
        const current = lines[j] ?? "";
        const closeMatch = /^\s*([`~]{3,})\s*$/.exec(current);
        if (closeMatch && (closeMatch[1] ?? "")[0] === fenceChar && (closeMatch[1] ?? "").length >= fenceLen) {
          closed = true;
          break;
        }
        inner.push(stripIndent(current, fence.indent));
      }
      blocks.push({
        type: "code",
        lang: fence.lang.toLowerCase(),
        value: inner.join("\n"),
      });
      i = closed ? j + 1 : lines.length;
      continue;
    }

    if (leadingSpaces(line) >= 4) {
      const inner: string[] = [];
      let j = i;
      while (j < lines.length) {
        const current = lines[j] ?? "";
        if (isBlank(current)) {
          inner.push("");
          j++;
          continue;
        }
        if (leadingSpaces(current) < 4) break;
        inner.push(stripIndent(current, 4));
        j++;
      }
      while (inner.length > 0 && inner[inner.length - 1] === "") inner.pop();
      blocks.push({ type: "code", lang: "", value: inner.join("\n") });
      i = j;
      continue;
    }

    const heading = isHeading(line);
    if (heading) {
      blocks.push({ type: "heading", level: heading.level, children: parseInlineMarkdown(heading.text) });
      i++;
      continue;
    }

    if (isHorizontalRule(line)) {
      blocks.push({ type: "hr" });
      i++;
      continue;
    }

    if (/^\s{0,3}>/.test(line)) {
      const quoteLines: string[] = [];
      let j = i;
      while (j < lines.length) {
        const current = lines[j] ?? "";
        if (isBlank(current)) break;
        const match = /^\s{0,3}>[ ]?(.*)$/.exec(current);
        if (!match) break;
        quoteLines.push(match[1] ?? "");
        j++;
      }
      const alertMatch = /^\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/i.exec(quoteLines[0] ?? "");
      if (alertMatch) {
        const kind = (alertMatch[1] ?? "NOTE").toLowerCase() as AlertKind;
        const restFirst = alertMatch[2] ?? "";
        const alertLines = restFirst.trim() ? [restFirst, ...quoteLines.slice(1)] : quoteLines.slice(1);
        blocks.push({ type: "alert", kind, children: parseBlocks(alertLines, depth + 1) });
      } else {
        blocks.push({ type: "blockquote", children: parseBlocks(quoteLines, depth + 1) });
      }
      i = j;
      continue;
    }

    if (line.includes("|") && i + 1 < lines.length) {
      const align = parseTableAlign(lines[i + 1] ?? "");
      if (align) {
        const headerCells = splitTableRow(line);
        const columnCount = headerCells.length;
        const header = headerCells.map((cell) => parseInlineMarkdown(cell));
        while (align.length < columnCount) align.push(null);
        const rows: InlineNode[][][] = [];
        let j = i + 2;
        while (j < lines.length) {
          const current = lines[j] ?? "";
          if (isBlank(current)) break;
          if (!current.includes("|")) break;
          const cells = splitTableRow(current);
          const row: InlineNode[][] = [];
          for (let c = 0; c < columnCount; c++) {
            row.push(parseInlineMarkdown(cells[c] ?? ""));
          }
          rows.push(row);
          j++;
        }
        blocks.push({ type: "table", align: align.slice(0, columnCount), header, rows });
        i = j;
        continue;
      }
    }

    const firstList = listMatch(line);
    if (firstList) {
      const baseIndent = firstList.indent;
      const ordered = firstList.ordered;
      const start = firstList.start;
      const items: ListItem[] = [];
      let idx = i;
      let keepGoing = true;
      while (idx < lines.length && keepGoing) {
        const current = lines[idx] ?? "";
        const match = listMatch(current);
        if (!match || match.indent !== baseIndent || match.ordered !== ordered) break;
        const markerWidth = match.indent + match.marker.length + match.spacing.length;
        let firstContent = match.content;
        let checked: boolean | null = null;
        const task = /^\[([ xX])\]\s+(.*)$/.exec(firstContent);
        if (task) {
          checked = (task[1] ?? " ").toLowerCase() === "x";
          firstContent = task[2] ?? "";
        }
        const itemLines: string[] = firstContent ? [firstContent] : [];
        idx++;
        let itemFinished = false;
        while (idx < lines.length) {
          const nextLine = lines[idx] ?? "";
          if (isBlank(nextLine)) {
            let look = idx + 1;
            while (look < lines.length && isBlank(lines[look] ?? "")) look++;
            if (look >= lines.length) {
              idx = lines.length;
              itemFinished = true;
              break;
            }
            const following = lines[look] ?? "";
            const followingMatch = listMatch(following);
            if (followingMatch && followingMatch.indent === baseIndent && followingMatch.ordered === ordered) {
              idx = look;
              itemFinished = true;
              break;
            }
            if (leadingSpaces(following) >= markerWidth) {
              itemLines.push("");
              idx++;
              continue;
            }
            idx = look;
            itemFinished = true;
            keepGoing = false;
            break;
          }
          const nextList = listMatch(nextLine);
          if (nextList && nextList.indent === baseIndent) {
            break;
          }
          const nextIndent = leadingSpaces(nextLine);
          if (nextIndent < markerWidth) {
            if (nextList && nextList.indent > baseIndent) {
              itemLines.push(stripIndent(nextLine, Math.min(nextIndent, baseIndent + 2)));
              idx++;
              continue;
            }
            if (nextIndent <= baseIndent) {
              itemFinished = true;
              keepGoing = false;
              break;
            }
            itemLines.push(stripIndent(nextLine, nextIndent));
            idx++;
            continue;
          }
          itemLines.push(stripIndent(nextLine, markerWidth));
          idx++;
        }
        items.push({ children: parseBlocks(itemLines, depth + 1), checked });
        if (itemFinished && !keepGoing) break;
      }
      blocks.push({ type: "list", ordered, start, items });
      i = idx;
      continue;
    }

    // Paragraph: gather until blank or the next block opener.
    const paragraphLines: string[] = [];
    let j = i;
    while (j < lines.length) {
      const current = lines[j] ?? "";
      if (isBlank(current)) break;
      if (j > i && startsBlock(lines, j)) break;
      paragraphLines.push(j === i ? current.trim() : trimTrailingHardBreak(current.trim()));
      j++;
    }
    if (paragraphLines.length > 0) {
      blocks.push({ type: "paragraph", children: parseInlineMarkdown(paragraphLines.join("\n")) });
    }
    i = j > i ? j : i + 1;
  }
  return blocks;
}

/** Parse Markdown into a bounded, safe block tree. Never throws on malformed
 * input; unsupported constructs remain readable text. */
export function parseMarkdown(source: string): BlockNode[] {
  try {
    const normalized = source.replace(/\r\n?/g, "\n");
    return parseBlocks(normalized.split("\n"));
  } catch {
    return source.trim()
      ? [{ type: "paragraph", children: [{ type: "text", value: decodeEntities(source) }] }]
      : [];
  }
}

export function countPublishMarkers(source: string): number {
  return (source.match(/<!--\s*diffotter:run=/g) ?? []).length;
}
