import type { DiffFile, Finding } from "@/api/client";

function isDecidedFinding(finding: Finding): boolean {
  return (finding.disposition ?? "open") !== "open";
}

/** A pull request at or above these bounds gets the chunked large-review workflow. */
export const LARGE_REVIEW_FILE_THRESHOLD = 40;
export const LARGE_REVIEW_LINE_THRESHOLD = 2000;
/** Large reviews are split into readable chunks instead of one segment per file. */
export const CHUNK_FILE_COUNT = 10;

export type FileCategory = "code" | "tests" | "docs" | "config" | "lock" | "generated" | "other";
export type FileCategoryFilter = "all" | "important" | "risky" | FileCategory;
export type FileSortMode = "patch" | "impact";

export interface ReviewFileInfo {
  file: DiffFile;
  category: FileCategory;
  lowSignal: boolean;
  directory: string;
  name: string;
  churn: number;
  openFindings: Finding[];
  worstSeverity: number;
  score: number;
}

export interface ReviewDirectoryGroup {
  directory: string;
  files: ReviewFileInfo[];
  unread: number;
  changed: number;
}

export interface ReviewChunk {
  index: number;
  from: number;
  to: number;
  files: DiffFile[];
  changedLines: number;
  readFiles: number;
  readLines: number;
  unreadFiles: DiffFile[];
}

export interface ReviewProgress {
  totalFiles: number;
  textFiles: number;
  reviewedFiles: number;
  totalChangedLines: number;
  reviewedChangedLines: number;
  unreadChangedLines: number;
  percent: number;
  unreadFiles: DiffFile[];
}

const LOCK_NAMES = new Set([
  "package-lock.json",
  "pnpm-lock.yaml",
  "yarn.lock",
  "npm-shrinkwrap.json",
  "bun.lockb",
  "go.sum",
  "cargo.lock",
  "poetry.lock",
  "pipfile.lock",
  "gemfile.lock",
  "composer.lock",
  "flake.lock",
  "uv.lock",
]);

const CODE_EXTENSIONS = new Set([
  "go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rb", "php", "rs", "java", "kt", "kts",
  "swift", "c", "h", "cc", "cpp", "hpp", "cs", "scala", "sh", "bash", "zsh", "ps1", "sql",
  "proto", "graphql", "gql", "vue", "svelte", "css", "scss", "less", "html", "htm", "lua",
  "ex", "exs", "dart", "clj", "cljs", "zig", "nim",
]);

const DOC_EXTENSIONS = new Set(["md", "mdx", "txt", "rst", "adoc"]);
const CONFIG_EXTENSIONS = new Set(["yaml", "yml", "json", "toml", "ini", "cfg", "conf", "properties", "xml"]);
const GENERATED_SUFFIXES = [".min.js", ".min.css", ".bundle.js", ".pb.go", ".gen.go", ".gen.ts", ".map", ".snap"];

const SEVERITY_RANK: Record<string, number> = { error: 0, warning: 1, info: 2 };

export function fileBasename(path: string): string {
  const slash = path.lastIndexOf("/");
  return slash >= 0 ? path.slice(slash + 1) : path;
}

export function fileDirectory(path: string): string {
  const slash = path.lastIndexOf("/");
  return slash >= 0 ? path.slice(0, slash) : "";
}

function extensionOf(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : "";
}

function isTestPath(path: string, name: string): boolean {
  const lower = path.toLowerCase();
  const base = name.toLowerCase();
  if (/\.(test|spec)\.[cm]?[jt]sx?$/.test(base)) return true;
  if (base.endsWith("_test.go")) return true;
  if (/(^|\/)(__tests__|test|tests|e2e)(\/|$)/.test(lower)) return true;
  return false;
}

function isGeneratedPath(path: string, name: string): boolean {
  const lower = path.toLowerCase();
  const base = name.toLowerCase();
  if (base === "schema.d.ts") return true;
  if (GENERATED_SUFFIXES.some((suffix) => base.endsWith(suffix))) return true;
  if (/(^|\/)(dist|build|generated|__generated__|vendor)(\/|$)/.test(lower)) return true;
  if (lower.startsWith("web/public/brand/charts/") || lower.startsWith("assets/review/charts/")) return true;
  return false;
}

function isLockPath(name: string): boolean {
  const base = name.toLowerCase();
  return LOCK_NAMES.has(base) || base.endsWith(".lock") || base.endsWith("-lock.json");
}

function isDocPath(path: string, name: string): boolean {
  const lower = path.toLowerCase();
  const base = name.toLowerCase();
  if (DOC_EXTENSIONS.has(extensionOf(base))) return true;
  if (/(^|\/)docs?\//.test(lower)) return true;
  return /^(readme|license|licence|changelog|contributing|agents|codeowners)(\.|$)/.test(base);
}

function isConfigPath(path: string, name: string): boolean {
  const lower = path.toLowerCase();
  const base = name.toLowerCase();
  if (base.startsWith(".env")) return true;
  if (["go.mod", "dockerfile", "makefile", "tsconfig.json", "package.json", "vite.config.ts"].includes(base)) return true;
  if (base.startsWith("docker-compose")) return true;
  if (/(^|\/)(\.github|deploy|k8s|config|configs)\//.test(lower)) return true;
  if (CONFIG_EXTENSIONS.has(extensionOf(base)) && !/[._-]test\./.test(base)) return true;
  return false;
}

export function classifyFile(file: DiffFile): FileCategory {
  const path = file.path;
  const name = fileBasename(path);
  if (isTestPath(path, name)) return "tests";
  if (isGeneratedPath(path, name)) return "generated";
  if (isLockPath(name)) return "lock";
  if (isDocPath(path, name)) return "docs";
  if (isConfigPath(path, name)) return "config";
  if (CODE_EXTENSIONS.has(extensionOf(name))) return "code";
  return "other";
}

export function isLowSignalCategory(category: FileCategory): boolean {
  return category === "tests" || category === "docs" || category === "lock" || category === "generated";
}

export function isLargeReview(files: DiffFile[]): boolean {
  if (files.length === 0) return false;
  const lines = files.reduce((sum, f) => sum + f.added + f.deleted, 0);
  return files.length >= LARGE_REVIEW_FILE_THRESHOLD || lines >= LARGE_REVIEW_LINE_THRESHOLD;
}

export function totalChangedLines(files: DiffFile[]): number {
  return files.reduce((sum, f) => sum + f.added + f.deleted, 0);
}

export function formatCount(value: number): string {
  return value.toLocaleString("en-US");
}

function categoryWeight(category: FileCategory): number {
  switch (category) {
    case "code":
      return 4000;
    case "config":
      return 3500;
    case "other":
      return 3000;
    case "tests":
      return 2500;
    case "docs":
      return 1500;
    case "generated":
      return 500;
    case "lock":
      return 0;
  }
}

function findingWeight(finding: Finding): number {
  return finding.severity === "error" ? 10000 : finding.severity === "warning" ? 5000 : 2000;
}

export function scoreReviewFile(file: DiffFile, findings: Finding[]): number {
  const category = classifyFile(file);
  const open = findings.filter((f) => !isDecidedFinding(f));
  const findingScore = open.reduce((sum, f) => sum + findingWeight(f), 0);
  const churnScore = Math.min(180, Math.round(Math.sqrt(Math.max(0, file.added + file.deleted)) * 6));
  return categoryWeight(category) + findingScore + churnScore;
}

export function buildReviewFileInfo(
  file: DiffFile,
  findingsByFile: Map<string, Finding[]>,
): ReviewFileInfo {
  const findings = findingsByFile.get(file.path) ?? [];
  const openFindings = findings.filter((f) => !isDecidedFinding(f)).sort(
    (a, b) => (SEVERITY_RANK[a.severity] ?? 3) - (SEVERITY_RANK[b.severity] ?? 3),
  );
  const category = classifyFile(file);
  const churn = file.added + file.deleted;
  return {
    file,
    category,
    lowSignal: isLowSignalCategory(category),
    directory: fileDirectory(file.path) || "Root",
    name: fileBasename(file.path),
    churn,
    openFindings,
    worstSeverity: openFindings[0] ? (SEVERITY_RANK[openFindings[0].severity] ?? 3) : 3,
    score: scoreReviewFile(file, findings),
  };
}

/** Order files for the sidebar and next-unread navigation. */
export function orderReviewFiles(
  files: DiffFile[],
  findingsByFile: Map<string, Finding[]>,
  mode: FileSortMode,
): ReviewFileInfo[] {
  const infos = files.map((file) => buildReviewFileInfo(file, findingsByFile));
  if (mode === "patch") return infos;
  return infos
    .map((info, index) => ({ info, index }))
    .sort(
      (a, b) =>
        b.info.score - a.info.score ||
        b.info.churn - a.info.churn ||
        a.info.file.path.localeCompare(b.info.file.path) ||
        a.index - b.index,
    )
    .map(({ info }) => info);
}

export function filterReviewFiles(
  infos: ReviewFileInfo[],
  opts: {
    query: string;
    categoryFilter: FileCategoryFilter;
    hideReviewed: boolean;
    showLowSignal: boolean;
    reviewedMap: Map<string, boolean>;
    currentPath?: string;
  },
): ReviewFileInfo[] {
  const query = opts.query.trim().toLowerCase();
  return infos.filter((info) => {
    const { file, category, lowSignal } = info;
    const reviewed = Boolean(opts.reviewedMap.get(file.path));
    if (opts.hideReviewed && reviewed && !file.binary) return false;
    if (query && !file.path.toLowerCase().includes(query)) return false;
    if (opts.categoryFilter === "important") {
      if (lowSignal) return false;
    } else if (opts.categoryFilter === "risky") {
      if (info.openFindings.length === 0) return false;
    } else if (opts.categoryFilter !== "all" && category !== opts.categoryFilter) {
      return false;
    }
    // Searching or choosing a low-signal/risk type deliberately reaches those
    // files; otherwise keep the selected file visible so the diff never points
    // at a missing row.
    const lowSignalChosen =
      opts.categoryFilter === "risky" ||
      (opts.categoryFilter !== "all" &&
        opts.categoryFilter !== "important" &&
        isLowSignalCategory(opts.categoryFilter));
    if (!opts.showLowSignal && lowSignal && !query && !lowSignalChosen && file.path !== opts.currentPath) return false;
    return true;
  });
}

export function groupReviewFiles(
  infos: ReviewFileInfo[],
  reviewedMap: Map<string, boolean>,
): ReviewDirectoryGroup[] {
  const groups = new Map<string, ReviewDirectoryGroup>();
  for (const info of infos) {
    const directory = info.directory;
    let group = groups.get(directory);
    if (!group) {
      group = { directory, files: [], unread: 0, changed: 0 };
      groups.set(directory, group);
    }
    group.files.push(info);
    group.changed += info.churn;
    if (!info.file.binary && !reviewedMap.get(info.file.path)) group.unread += 1;
  }
  return Array.from(groups.values());
}

export function reviewProgress(files: DiffFile[], reviewedMap: Map<string, boolean>): ReviewProgress {
  const textFiles = files.filter((f) => !f.binary);
  const unreadFiles = textFiles.filter((f) => !reviewedMap.get(f.path));
  const totalChanged = totalChangedLines(files);
  const reviewedChanged = textFiles
    .filter((f) => reviewedMap.get(f.path))
    .reduce((sum, f) => sum + f.added + f.deleted, 0);
  const unreadChanged = unreadFiles.reduce((sum, f) => sum + f.added + f.deleted, 0);
  const rawPercent =
    totalChanged > 0
      ? (reviewedChanged / totalChanged) * 100
      : textFiles.length > 0
        ? ((textFiles.length - unreadFiles.length) / textFiles.length) * 100
        : 0;
  const percent = rawPercent > 0 ? Math.min(100, Math.max(1, Math.round(rawPercent))) : 0;
  return {
    totalFiles: files.length,
    textFiles: textFiles.length,
    reviewedFiles: textFiles.length - unreadFiles.length,
    totalChangedLines: totalChanged,
    reviewedChangedLines: reviewedChanged,
    unreadChangedLines: unreadChanged,
    percent,
    unreadFiles,
  };
}

export function buildReviewChunks(
  files: DiffFile[],
  reviewedMap: Map<string, boolean>,
  chunkSize = CHUNK_FILE_COUNT,
): ReviewChunk[] {
  if (files.length === 0) return [];
  const size = Math.max(1, chunkSize);
  const chunks: ReviewChunk[] = [];
  for (let start = 0; start < files.length; start += size) {
    const slice = files.slice(start, start + size);
    let changedLines = 0;
    let readFiles = 0;
    let readLines = 0;
    const unreadFiles: DiffFile[] = [];
    for (const file of slice) {
      const lines = file.added + file.deleted;
      changedLines += lines;
      const reviewed = Boolean(reviewedMap.get(file.path));
      if (reviewed) {
        readFiles += 1;
        readLines += lines;
      } else if (!file.binary) {
        unreadFiles.push(file);
      }
    }
    chunks.push({
      index: chunks.length,
      from: start + 1,
      to: start + slice.length,
      files: slice,
      changedLines,
      readFiles,
      readLines,
      unreadFiles,
    });
  }
  return chunks;
}

export function chunkIndexForPath(chunks: ReviewChunk[], path: string | undefined): number {
  if (!path) return 0;
  const found = chunks.findIndex((chunk) => chunk.files.some((f) => f.path === path));
  return found >= 0 ? found : 0;
}

export function nextUnreadInOrder(
  files: DiffFile[],
  reviewedMap: Map<string, boolean>,
  afterPath?: string,
): DiffFile | undefined {
  if (files.length === 0) return undefined;
  const at = afterPath ? files.findIndex((f) => f.path === afterPath) : -1;
  const ordered = [...files.slice(at + 1), ...files.slice(0, Math.max(0, at))];
  return ordered.find((f) => !f.binary && !reviewedMap.get(f.path));
}

export function chunkStartFile(chunk: ReviewChunk, reviewedMap: Map<string, boolean>): DiffFile | undefined {
  return chunk.unreadFiles.find((f) => !reviewedMap.get(f.path)) ?? chunk.files[0];
}

export function fileCategoryLabel(category: FileCategory): string {
  switch (category) {
    case "code":
      return "Code";
    case "tests":
      return "Tests";
    case "docs":
      return "Docs";
    case "config":
      return "Config";
    case "lock":
      return "Lockfiles";
    case "generated":
      return "Generated";
    case "other":
      return "Other";
  }
}
