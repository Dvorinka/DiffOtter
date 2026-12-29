import { useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import type { DiffFile, Finding, SnapshotDiff } from "@/api/client";
import type { DiffMode } from "@/components/diff/model";
import { isDecided } from "@/lib/verdict";
import type { FindingDisposition } from "./helpers";

export interface UseReviewDeskNavigationParams {
  diff: SnapshotDiff | null;
  findings: Finding[];
  filteredFindings: Finding[];
  selectedFile: string;
  setSelectedFile: Dispatch<SetStateAction<string>>;
  selectedFindingId: string | null;
  selectedFinding: Finding | null;
  reviewedMap: Map<string, boolean>;
  openFile: (path: string) => void;
  jumpToFinding: (finding: Finding) => void;
  showFindingWhy: (finding: Finding) => void;
  readAndAdvance: (path: string) => Promise<void>;
  setDeckOpen: Dispatch<SetStateAction<boolean>>;
  setDispositionDraft: Dispatch<SetStateAction<FindingDisposition>>;
  setDiffMode: (mode: DiffMode) => void;
  setFocusMode: Dispatch<SetStateAction<boolean>>;
  target?: { file?: string; finding?: string };
  snapshotId: string;
  orderedFiles?: DiffFile[];
}

export function useReviewDeskNavigation({
  diff,
  findings,
  filteredFindings,
  selectedFile,
  setSelectedFile,
  selectedFindingId,
  selectedFinding,
  reviewedMap,
  openFile,
  jumpToFinding,
  showFindingWhy,
  readAndAdvance,
  setDeckOpen,
  setDispositionDraft,
  setDiffMode,
  setFocusMode,
  target,
  snapshotId,
  orderedFiles = [],
}: UseReviewDeskNavigationParams): string {
  const landed = useRef("");
  const [nav, setNav] = useState({ path: "", slide: "" });

  // Review Desk power keyboard shortcuts.
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const eventTarget = e.target as HTMLElement | null;
      if (eventTarget && (eventTarget.tagName === "INPUT" || eventTarget.tagName === "TEXTAREA" || eventTarget.tagName === "SELECT")) {
        return;
      }
      if (document.querySelector("[role=dialog]")) return;
      if (!diff || diff.files.length === 0) return;
      const navFiles = orderedFiles.length > 0 ? orderedFiles : diff.files;
      const fileIdx = navFiles.findIndex((f) => f.path === selectedFile);
      if (e.key === "]") {
        e.preventDefault();
        const next = navFiles[(fileIdx + 1) % navFiles.length];
        if (next) openFile(next.path);
      } else if (e.key === "[") {
        e.preventDefault();
        const prev = navFiles[(fileIdx - 1 + navFiles.length) % navFiles.length];
        if (prev) openFile(prev.path);
      } else if (e.key === "t" && findings.some((f) => !isDecided(f))) {
        e.preventDefault();
        setDeckOpen(true);
      } else if (e.key === "n" && filteredFindings.length > 0) {
        e.preventDefault();
        const fi = filteredFindings.findIndex((f) => f.id === selectedFindingId);
        const next = filteredFindings[(fi + 1) % filteredFindings.length];
        if (next) jumpToFinding(next);
      } else if (e.key === "p" && filteredFindings.length > 0) {
        e.preventDefault();
        const fi = filteredFindings.findIndex((f) => f.id === selectedFindingId);
        const prev = filteredFindings[(fi - 1 + filteredFindings.length) % filteredFindings.length];
        if (prev) jumpToFinding(prev);
      } else if (e.key === "w" && selectedFinding) {
        e.preventDefault();
        showFindingWhy(selectedFinding);
      } else if (e.key === "v" && selectedFile) {
        const fileObj = diff.files.find((f) => f.path === selectedFile);
        if (fileObj && !fileObj.binary) {
          e.preventDefault();
          void readAndAdvance(selectedFile);
        }
      } else if (e.key === "u") {
        e.preventDefault();
        setDiffMode("unified");
      } else if (e.key === "s") {
        e.preventDefault();
        setDiffMode("split");
      } else if (e.key === "f") {
        e.preventDefault();
        setFocusMode((prev) => !prev);
      } else if (selectedFinding && e.key === "a") {
        setDispositionDraft("accepted");
      } else if (selectedFinding && e.key === "d") {
        setDispositionDraft("dismissed");
      } else if (selectedFinding && e.key === "x") {
        setDispositionDraft("resolved");
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [diff, orderedFiles, selectedFile, filteredFindings, selectedFindingId, selectedFinding, reviewedMap, showFindingWhy]);

  // A deep link lands once per target, after its file or finding has loaded.
  useEffect(() => {
    if (!diff || !(target?.file || target?.finding)) return;
    const key = `${snapshotId} ${target.file ?? ""} ${target.finding ?? ""}`;
    if (landed.current === key) return;
    const finding = findings.find((f) => f.id === target.finding);
    if (finding) {
      landed.current = key;
      jumpToFinding(finding);
    } else if (target.file && diff.files.some((f) => f.path === target.file)) {
      landed.current = key;
      setSelectedFile(target.file);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [diff, findings, target, snapshotId]);

  if (diff && selectedFile !== nav.path) {
    const navFiles = orderedFiles.length > 0 ? orderedFiles : diff.files;
    const at = (path: string) => navFiles.findIndex((f) => f.path === path);
    const was = at(nav.path);
    setNav({ path: selectedFile, slide: was < 0 ? "" : at(selectedFile) > was ? "from-right" : "from-left" });
  }

  return nav.slide;
}
