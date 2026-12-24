/**
 * Editor link building for the Review Desk "Open in editor" action (local
 * mode only). Links are built from the checkout root reported by the API and
 * a repository-relative path from the diff. Anything that could leave the
 * checkout root is rejected, and custom URL templates are validated against a
 * small allowlist of editor URL schemes.
 */

export type EditorPreset = "vscode" | "jetbrains" | "custom";

export interface EditorPrefs {
  preset: EditorPreset;
  customTemplate: string;
}

export const DEFAULT_EDITOR_PREFS: EditorPrefs = { preset: "vscode", customTemplate: "" };

/** Placeholders a custom template may use. */
export const EDITOR_PLACEHOLDERS = ["{path}", "{relPath}", "{root}", "{line}", "{column}"] as const;

/** Default templates. {path} is the absolute path inside the checkout. */
export const VSCODE_TEMPLATE = "vscode://file{path}:{line}:{column}";
export const JETBRAINS_TEMPLATE = "jetbrains://idea/open?file={path}&line={line}&column={column}";

/** URL schemes a custom template may use. Anything else is rejected. */
const ALLOWED_TEMPLATE_SCHEMES = ["vscode", "jetbrains", "http", "https"];

const DRIVE_PATH = /^[A-Za-z]:($|[/\\])/;

/** True when value contains NUL or other C0/DEL control characters. */
function hasControlChars(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return true;
  }
  return false;
}

/**
 * True when path is a safe repository-relative path: non-empty, no control
 * characters, no backslashes, not absolute, not a drive path, and no empty,
 * "." or ".." segments that could escape the checkout root.
 */
export function isSafeRepoRelativePath(path: string): boolean {
  if (typeof path !== "string" || path.length === 0) return false;
  if (hasControlChars(path)) return false;
  if (path.includes("\\")) return false;
  if (path.startsWith("/")) return false;
  if (DRIVE_PATH.test(path)) return false;
  return path.split("/").every((segment) => segment !== "" && segment !== "." && segment !== "..");
}

/**
 * True when root is a usable absolute checkout root: POSIX absolute or a
 * Windows drive root, no control characters and no "." or ".." segments.
 */
export function isSafeCheckoutRoot(root: string): boolean {
  if (typeof root !== "string" || root.length === 0) return false;
  if (hasControlChars(root)) return false;
  const normalized = root.replace(/\\/g, "/").replace(/\/+$/, "");
  if (normalized.length === 0) return false;
  const absolute = normalized.startsWith("/") || DRIVE_PATH.test(normalized);
  if (!absolute) return false;
  const segments = normalized.startsWith("/") ? normalized.slice(1).split("/") : normalized.split("/");
  return segments.every((segment) => segment !== "" && segment !== "." && segment !== "..");
}

export interface EditorTemplateValidation {
  ok: boolean;
  error?: string;
}

/**
 * Validate a custom editor URL template. The template must use an allowed
 * scheme (vscode, jetbrains, http, https), contain no whitespace or control
 * characters, use only known placeholders, be brace-balanced, and reference
 * at least one path placeholder.
 */
export function validateEditorTemplate(template: string): EditorTemplateValidation {
  const t = typeof template === "string" ? template.trim() : "";
  if (t.length === 0) return { ok: false, error: "Template is empty." };
  if (hasControlChars(t) || /\s/.test(t)) {
    return { ok: false, error: "Template must not contain spaces or control characters." };
  }
  const schemeMatch = /^([A-Za-z][A-Za-z0-9+.-]*):\/\//.exec(t);
  if (!schemeMatch) {
    return { ok: false, error: "Template must start with a scheme such as vscode:// or https://." };
  }
  const scheme = (schemeMatch[1] ?? "").toLowerCase();
  if (!ALLOWED_TEMPLATE_SCHEMES.includes(scheme)) {
    return { ok: false, error: `Scheme "${scheme}" is not allowed. Use vscode, jetbrains, http or https.` };
  }
  const placeholders = t.match(/\{[^{}]*\}/g) ?? [];
  if (placeholders.length === 0) {
    return { ok: false, error: "Template needs at least one placeholder such as {path}." };
  }
  for (const placeholder of placeholders) {
    if (!(EDITOR_PLACEHOLDERS as readonly string[]).includes(placeholder)) {
      return {
        ok: false,
        error: `Unknown placeholder ${placeholder}. Use {path}, {relPath}, {root}, {line} or {column}.`,
      };
    }
  }
  const remainder = t.replace(/\{[^{}]*\}/g, "");
  if (remainder.includes("{") || remainder.includes("}")) {
    return { ok: false, error: "Template has unbalanced braces." };
  }
  if (!t.includes("{path}") && !t.includes("{relPath}")) {
    return { ok: false, error: "Template must include {path} or {relPath}." };
  }
  return { ok: true };
}

function encodePathSegments(path: string): string {
  return path
    .split("/")
    .map((segment) => encodeURIComponent(segment))
    .join("/");
}

function positiveInt(value: number, fallback: number): number {
  return Number.isInteger(value) && value > 0 ? value : fallback;
}

/**
 * Build an editor URL for a repository-relative path inside the checkout
 * root, or null when the root or path is unsafe. An invalid custom template
 * falls back to the VS Code default so the action keeps working safely.
 *
 * Placeholders: {path} absolute path, {relPath} repository-relative path,
 * {root} checkout root (each URL-encoded per segment), {line} and {column}.
 */
export function buildEditorUrl(
  prefs: EditorPrefs,
  root: string,
  relPath: string,
  line = 1,
  column = 1,
): string | null {
  if (!isSafeCheckoutRoot(root) || !isSafeRepoRelativePath(relPath)) return null;
  const normalizedRoot = root.replace(/\\/g, "/").replace(/\/+$/, "");
  const absPath = `${normalizedRoot}/${relPath}`;
  const safeLine = positiveInt(line, 1);
  const safeColumn = positiveInt(column, 1);

  let template: string;
  if (prefs.preset === "jetbrains") {
    template = JETBRAINS_TEMPLATE;
  } else if (prefs.preset === "custom") {
    const custom = prefs.customTemplate.trim();
    template = validateEditorTemplate(custom).ok ? custom : VSCODE_TEMPLATE;
  } else {
    template = VSCODE_TEMPLATE;
  }

  const values: Record<string, string> = {
    "{path}": encodePathSegments(absPath),
    "{relPath}": encodePathSegments(relPath),
    "{root}": encodePathSegments(normalizedRoot),
    "{line}": String(safeLine),
    "{column}": String(safeColumn),
  };
  let url = template;
  for (const [placeholder, value] of Object.entries(values)) {
    url = url.split(placeholder).join(value);
  }
  return url;
}
