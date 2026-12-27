import type { ReviewAppearance, ReviewLook } from "@/api/client";

/** Every setting a look decides, with nothing left open. */
export interface LookSettings {
  artwork: boolean;
  charts: boolean;
  scorecard: boolean;
  labels: boolean;
  codeContext: boolean;
  applySuggestions: boolean;
  changeMap: boolean;
  agentView: boolean;
  findings: "full" | "short";
  findingsShown: number;
  note: string;
}

/** What DiffOtter writes when nothing was chosen. */
export const DEFAULT_LOOK = "standard";

const KEYS = [
  "artwork",
  "charts",
  "scorecard",
  "labels",
  "codeContext",
  "applySuggestions",
  "changeMap",
  "agentView",
  "findings",
  "findingsShown",
  "note",
] as const satisfies ReadonlyArray<keyof LookSettings>;

/** Fill what an appearance leaves out: first from its look, then from the
 * renderer's defaults. Mirrors OutputAppearance.Resolved in internal/policy. */
export function resolveLook(a: ReviewAppearance | undefined, builtIn: ReviewLook[]): LookSettings {
  const base = builtIn.find((l) => l.id === a?.look)?.appearance ?? {};
  const pictures = Boolean(a?.heroImageBaseUrl);
  const pick = <K extends keyof ReviewAppearance>(key: K) => a?.[key] ?? base[key];
  return {
    artwork: pick("artwork") ?? pictures,
    charts: pick("charts") ?? pictures,
    scorecard: pick("scorecard") ?? pictures,
    labels: pick("labels") ?? false,
    codeContext: pick("codeContext") ?? true,
    applySuggestions: pick("applySuggestions") ?? true,
    changeMap: pick("changeMap") ?? true,
    agentView: pick("agentView") ?? true,
    findings: pick("findings") ?? "full",
    findingsShown: pick("findingsShown") ?? 5,
    note: a?.note ?? "",
  };
}

/** Settings as they behave: some do nothing while another one is off. */
function effective(s: LookSettings): LookSettings {
  return {
    ...s,
    scorecard: s.scorecard && s.charts,
    codeContext: s.codeContext && s.findings === "full",
    note: s.note.trim(),
  };
}

export function sameLook(a: LookSettings, b: LookSettings): boolean {
  const x = effective(a);
  const y = effective(b);
  return KEYS.every((k) => x[k] === y[k]);
}

export function usesPictures(s: LookSettings): boolean {
  return s.artwork || s.charts || s.labels;
}

/** The shortest appearance that gives these settings: the closest built-in
 * look plus what differs from it. */
export function toAppearance(s: LookSettings, builtIn: ReviewLook[]): ReviewAppearance {
  let best: ReviewAppearance = {};
  let fewest = Infinity;
  for (const look of builtIn) {
    const base = resolveLook(look.appearance, builtIn);
    const diff: ReviewAppearance = { look: look.id as ReviewAppearance["look"] };
    for (const key of KEYS) {
      if (s[key] !== base[key]) Object.assign(diff, { [key]: key === "note" ? s.note.trim() : s[key] });
    }
    if (diff.note === "") delete diff.note;
    const size = Object.keys(diff).length;
    if (size < fewest) {
      fewest = size;
      best = diff;
    }
  }
  return best;
}

/** Read pasted settings: a whole policy file, its output part, or just the appearance. */
export function parsePastedLook(text: string): ReviewAppearance | null {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  for (const key of ["output", "appearance"]) {
    if (value && typeof value === "object" && key in value) value = (value as Record<string, unknown>)[key];
  }
  return value && typeof value === "object" && !Array.isArray(value) ? (value as ReviewAppearance) : null;
}
