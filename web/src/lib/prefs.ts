import { useCallback, useEffect, useState } from "react";
import { DEFAULT_EDITOR_PREFS, type EditorPrefs, type EditorPreset } from "@/lib/editorLinks";

export type DiffModePref = "unified" | "split";
export type CodeSizePref = "sm" | "md" | "lg";
export type DensityPref = "comfortable" | "compact";

export interface DisplayPrefs {
  diffMode: DiffModePref;
  wrapLines: boolean;
  codeSize: CodeSizePref;
  density: DensityPref;
  editor: EditorPrefs;
}

const STORAGE_KEY = "diffotter:prefs:v1";
const EVENT_NAME = "diffotter:prefs-change";

export const DEFAULT_PREFS: DisplayPrefs = {
  diffMode: "unified",
  wrapLines: true,
  codeSize: "md",
  density: "comfortable",
  editor: DEFAULT_EDITOR_PREFS,
};

const CODE_METRICS: Record<CodeSizePref, { size: string; lh: string; splitSize: string; splitLh: string }> = {
  sm: { size: "12px", lh: "20px", splitSize: "11.5px", splitLh: "19px" },
  md: { size: "13.5px", lh: "22px", splitSize: "13px", splitLh: "21px" },
  lg: { size: "15px", lh: "26px", splitSize: "14.5px", splitLh: "24px" },
};

function sanitize(raw: unknown): DisplayPrefs {
  if (!raw || typeof raw !== "object") return DEFAULT_PREFS;
  const obj = raw as Record<string, unknown>;
  const diffMode: DiffModePref = obj.diffMode === "split" ? "split" : "unified";
  const wrapLines = typeof obj.wrapLines === "boolean" ? obj.wrapLines : DEFAULT_PREFS.wrapLines;
  const codeSize: CodeSizePref =
    obj.codeSize === "sm" || obj.codeSize === "lg" ? obj.codeSize : "md";
  const density: DensityPref = obj.density === "compact" ? "compact" : "comfortable";
  const editor = sanitizeEditorPrefs(obj.editor);
  return { diffMode, wrapLines, codeSize, density, editor };
}

function sanitizeEditorPrefs(raw: unknown): EditorPrefs {
  if (!raw || typeof raw !== "object") return { ...DEFAULT_EDITOR_PREFS };
  const obj = raw as Record<string, unknown>;
  const preset: EditorPreset =
    obj.preset === "jetbrains" || obj.preset === "custom" ? obj.preset : "vscode";
  // Keep the raw template text so the preferences UI can show validation
  // errors while the user edits; buildEditorUrl falls back to the VS Code
  // default whenever the template is invalid.
  const customTemplate = typeof obj.customTemplate === "string" ? obj.customTemplate : "";
  return { preset, customTemplate };
}

export function loadDisplayPrefs(): DisplayPrefs {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_PREFS;
    return sanitize(JSON.parse(raw));
  } catch {
    return DEFAULT_PREFS;
  }
}

export function applyDisplayPrefs(prefs: DisplayPrefs): void {
  const root = document.documentElement;
  const m = CODE_METRICS[prefs.codeSize];
  root.style.setProperty("--code-font-size", m.size);
  root.style.setProperty("--code-line-height", m.lh);
  root.style.setProperty("--code-split-font-size", m.splitSize);
  root.style.setProperty("--code-split-line-height", m.splitLh);
  root.dataset.density = prefs.density;
}

export function saveDisplayPrefs(next: DisplayPrefs): void {
  applyDisplayPrefs(next);
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Storage may be unavailable in private browsing.
  }
  window.dispatchEvent(new CustomEvent<DisplayPrefs>(EVENT_NAME, { detail: next }));
}

export function useDisplayPrefs(): [
  DisplayPrefs,
  (patch: Partial<DisplayPrefs>) => void,
  () => void,
] {
  const [prefs, setPrefs] = useState<DisplayPrefs>(() => loadDisplayPrefs());

  useEffect(() => {
    applyDisplayPrefs(prefs);
  }, [prefs]);

  useEffect(() => {
    const onCustom = (e: Event) => {
      const detail = (e as CustomEvent<DisplayPrefs>).detail;
      if (detail) setPrefs(sanitize(detail));
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === STORAGE_KEY) setPrefs(loadDisplayPrefs());
    };
    window.addEventListener(EVENT_NAME, onCustom);
    window.addEventListener("storage", onStorage);
    return () => {
      window.removeEventListener(EVENT_NAME, onCustom);
      window.removeEventListener("storage", onStorage);
    };
  }, []);

  const update = useCallback((patch: Partial<DisplayPrefs>) => {
    const merged = sanitize({ ...loadDisplayPrefs(), ...patch });
    saveDisplayPrefs(merged);
  }, []);

  const reset = useCallback(() => {
    saveDisplayPrefs(DEFAULT_PREFS);
  }, []);

  return [prefs, update, reset];
}
