import React from "react";
import {
  Check,
  ChevronDown,
  ChevronUp,
  ChevronsDownUp,
  ChevronsUpDown,
  Copy,
  ExternalLink,
  Search,
  WrapText,
  X,
} from "lucide-react";
import type { DiffFile } from "@/api/client";
import { Churn } from "@/components/StatusBadges";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/Page";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import type { DiffMode } from "./model";

export interface DiffToolbarProps {
  file: DiffFile;
  narrow: boolean;
  mode: DiffMode;
  onModeChange: (mode: DiffMode) => void;
  searchOpen: boolean;
  onToggleSearch: () => void;
  collapsedHunks: Set<number>;
  onToggleAllHunks: () => void;
  wrapLines: boolean;
  onToggleWrap: () => void;
  reviewed: boolean;
  onToggleReviewed?: () => void;
  editorUrl: string | null;
  copiedPath: boolean;
  onCopyPath: () => void;
  stickyHeaderClass?: string;
  findQuery: string;
  onFindQueryChange: (value: string) => void;
  findMatchesCount: number;
  activeFindIdx: number;
  lowerQuery: string;
  onStepFind: (delta: number) => void;
  onCloseSearch: () => void;
}

export function DiffToolbar({
  file,
  narrow,
  mode,
  onModeChange,
  searchOpen,
  onToggleSearch,
  collapsedHunks,
  onToggleAllHunks,
  wrapLines,
  onToggleWrap,
  reviewed,
  onToggleReviewed,
  editorUrl,
  copiedPath,
  onCopyPath,
  stickyHeaderClass,
  findQuery,
  onFindQueryChange,
  findMatchesCount,
  activeFindIdx,
  lowerQuery,
  onStepFind,
  onCloseSearch,
}: DiffToolbarProps): React.ReactElement {
  return (
    <>
      <div className={cn("flex items-center justify-between gap-x-3 gap-y-2 border-b border-line bg-surface px-4 py-3 sm:flex-wrap", stickyHeaderClass)}>
        <div className="flex min-w-0 items-center gap-2">
          <Tooltip content={<span className="break-all font-mono">{file.path}</span>} side="bottom" portal>
            <span className="min-w-0 truncate font-mono text-[14px] font-medium text-ink">
              {narrow ? file.path.split("/").pop() : file.path}
            </span>
          </Tooltip>
          <button
            type="button"
            onClick={onCopyPath}
            aria-label="Copy file path"
            data-testid="diff-copy-path"
            className="shrink-0 cursor-pointer rounded p-1.5 text-ink-subtle hover:bg-surface-hover hover:text-ink"
          >
            {copiedPath ? <Check className="size-4 text-ok" /> : <Copy className="size-4" />}
          </button>
          {editorUrl ? (
            <a
              href={editorUrl}
              data-testid="open-in-editor"
              aria-label={`Open ${file.path} in editor`}
              className="inline-flex size-7 shrink-0 items-center justify-center rounded text-ink-subtle hover:bg-surface-hover hover:text-ink"
            >
              <ExternalLink className="size-4" />
            </a>
          ) : null}
          <Churn added={file.added} deleted={file.deleted} className="shrink-0 text-[13px]" />
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {file.hunks.length > 0 ? (
            <Button
              variant="ghost"
              size="sm"
              className={cn("px-2", searchOpen && "text-ink")}
              data-testid="diff-search-toggle"
              aria-pressed={searchOpen}
              title="Search in file"
              onClick={onToggleSearch}
            >
              <Search className="size-4" />
              <span className="sr-only">Search in file</span>
            </Button>
          ) : null}
          {file.hunks.length > 1 ? (
            <Button
              variant="ghost"
              size="sm"
              className="px-2"
              data-testid="diff-collapse-all-hunks"
              title={collapsedHunks.size === file.hunks.length ? "Expand all hunks" : "Collapse all hunks"}
              onClick={onToggleAllHunks}
            >
              {collapsedHunks.size === file.hunks.length ? (
                <ChevronsUpDown className="size-4" />
              ) : (
                <ChevronsDownUp className="size-4" />
              )}
              <span className="sr-only">Toggle all hunks</span>
            </Button>
          ) : null}
          <Button
            variant="ghost"
            size="sm"
            className={cn("px-2", wrapLines && "text-ink")}
            data-testid="diff-wrap-toggle"
            onClick={onToggleWrap}
            aria-pressed={wrapLines}
            title={wrapLines ? "Long lines wrap" : "Long lines scroll"}
          >
            <WrapText className="size-4" />
            <span className="sr-only">Wrap long lines</span>
          </Button>
          <Segmented
            className="max-sm:hidden"
            label="Diff layout"
            value={mode}
            onChange={onModeChange}
            size="md"
            options={[
              { value: "unified", label: "Unified", testId: "diff-mode-unified" },
              { value: "split", label: "Split", testId: "diff-mode-split" },
            ]}
          />
          {onToggleReviewed && !file.binary ? (
            <Button
              size="sm"
              variant={reviewed ? "outline" : "default"}
              aria-pressed={reviewed}
              data-testid="diff-mark-read"
              className="h-9 max-lg:hidden"
              onClick={onToggleReviewed}
            >
              {reviewed ? <Check className="size-3.5" /> : null}
              {reviewed ? "Read" : "Mark as read"}
            </Button>
          ) : null}
        </div>
      </div>

      {searchOpen ? (
        <div className="flex items-center gap-2 border-b border-line bg-surface-inset px-4 py-2.5" data-testid="diff-search-bar">
          <Search className="size-4 shrink-0 text-ink-subtle" />
          <input
            type="search"
            value={findQuery}
            onChange={(e) => onFindQueryChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onStepFind(e.shiftKey ? -1 : 1);
              }
            }}
            placeholder="Find text in this file"
            aria-label="Find text in this file"
            data-testid="diff-search-input"
            autoFocus
            className="h-8 min-w-0 flex-1 bg-transparent text-[13.5px] text-ink outline-none placeholder:text-ink-subtle"
          />
          {lowerQuery ? (
            <span className="shrink-0 text-xs tabular-nums text-ink-subtle" data-testid="diff-search-count">
              {findMatchesCount > 0 ? `${activeFindIdx + 1} of ${findMatchesCount}` : "0 matches"}
            </span>
          ) : null}
          <button
            type="button"
            aria-label="Previous match"
            data-testid="diff-search-prev"
            disabled={findMatchesCount === 0}
            onClick={() => onStepFind(-1)}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink disabled:cursor-default disabled:opacity-40"
          >
            <ChevronUp className="size-3.5" />
          </button>
          <button
            type="button"
            aria-label="Next match"
            data-testid="diff-search-next"
            disabled={findMatchesCount === 0}
            onClick={() => onStepFind(1)}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink disabled:cursor-default disabled:opacity-40"
          >
            <ChevronDown className="size-3.5" />
          </button>
          <button
            type="button"
            aria-label="Close search"
            onClick={onCloseSearch}
            className="cursor-pointer rounded p-1 text-ink-subtle hover:text-ink"
          >
            <X className="size-3.5" />
          </button>
        </div>
      ) : null}
    </>
  );
}
