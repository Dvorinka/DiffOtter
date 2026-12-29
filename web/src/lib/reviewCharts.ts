/**
 * Fixed review chart pieces emitted by the shared Go renderer under
 * `<base>/charts/`. The preview maps only these known file names to the
 * bundled local copies and never fetches the operator URL.
 */

const RISK = /^risk-(?:[0-5])-(?:light|dark)\.svg$/;
const COVERAGE = /^coverage-(?:unknown|10|[0-9])-(?:light|dark)\.svg$/;
const RING = /^ring-(?:100|[1-9][0-9]|[0-9])\.svg$/;
const SCORE = /^score-(?:3[01]|[12][0-9]|[0-9])\.svg$/;
const COUNT = /^count-(?:none|(?:error|warning|info)-(?:10|[1-9]|more))\.svg$/;
const CURRENT = /^current-(?:done|error|warning|info|gap)-(?:1[0-2]|[1-9])\.svg$/;
const LABEL = /^label-(?:severity-(?:error|warning|info)|fix-ready|confidence-(?:high|medium|low)|area-(?:security|correctness|reliability|maintainability|clarity|database|secret|supply-chain|debug-leftover|merge-conflict))\.svg$/;
const MARK = /^mark-(?:error|warning|info|pass|gap)\.svg$/;

export const REVIEW_CHART_PREFIX = "/brand/charts/";

export function isReviewChartFile(file: string): boolean {
  return (
    RISK.test(file) ||
    COVERAGE.test(file) ||
    RING.test(file) ||
    SCORE.test(file) ||
    COUNT.test(file) ||
    CURRENT.test(file) ||
    MARK.test(file) ||
    LABEL.test(file)
  );
}

export interface ReviewChartSource {
  local: string;
  base: string;
  file: string;
}

function hasUnsafeUrlChars(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) return true;
  }
  return /[<>"'\\%?#]/.test(value);
}

function isLoopbackHost(hostname: string): boolean {
  const host = hostname.toLowerCase();
  return host === "localhost" || host === "127.0.0.1" || host === "::1" || host === "[::1]";
}

function hasDotSegments(pathname: string): boolean {
  return pathname.split("/").some((segment) => segment === "." || segment === "..");
}

/** Parse one operator-hosted chart URL ending in `/charts/<fixed-name>.svg`.
 * Only http(s) without credentials, query, fragment or dot segments is
 * accepted, and only for the fixed files shipped by the renderer. */
export function parseReviewChartSource(raw: string): ReviewChartSource | null {
  const value = raw.trim();
  if (!value || value.length > 600 || hasUnsafeUrlChars(value)) return null;
  if (!/^https?:\/\//i.test(value)) return null;
  if (value.includes("/../") || value.includes("/./") || value.endsWith("/..") || value.endsWith("/.")) return null;
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  if (!parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash) return null;
  if (hasDotSegments(parsed.pathname)) return null;
  if (parsed.protocol === "http:" && !isLoopbackHost(parsed.hostname)) return null;
  const marker = "/charts/";
  const index = parsed.pathname.lastIndexOf(marker);
  if (index < 0) return null;
  const file = parsed.pathname.slice(index + marker.length);
  if (!isReviewChartFile(file)) return null;
  const prefixPath = parsed.pathname.slice(0, index + marker.length);
  if (prefixPath.includes("//")) return null;
  return {
    local: `${REVIEW_CHART_PREFIX}${file}`,
    base: `${parsed.origin}${prefixPath}`,
    file,
  };
}

export function resolveReviewChartUrl(raw: string): string | null {
  return parseReviewChartSource(raw)?.local ?? null;
}
