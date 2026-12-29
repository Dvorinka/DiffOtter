import assert from "node:assert/strict";
import test from "node:test";

import {
  CHUNK_FILE_COUNT,
  LARGE_REVIEW_FILE_THRESHOLD,
  LARGE_REVIEW_LINE_THRESHOLD,
  buildReviewChunks,
  chunkIndexForPath,
  chunkStartFile,
  classifyFile,
  filterReviewFiles,
  formatCount,
  groupReviewFiles,
  isLargeReview,
  nextUnreadInOrder,
  orderReviewFiles,
  reviewProgress,
} from "../src/pages/reviewdesk/reviewFiles.ts";

function file(path, added = 10, deleted = 0, extra = {}) {
  return {
    path,
    status: "modified",
    binary: false,
    added,
    deleted,
    hunks: [],
    ...extra,
  };
}

function finding(id, severity, path) {
  return {
    id,
    runId: "run_1",
    severity,
    category: "bug",
    message: `finding ${id}`,
    disposition: "open",
    evidence: [{ path, side: "new", startLine: 1, endLine: 1 }],
    createdAt: "2026-12-29T00:00:00Z",
  };
}

test("classifies docs, tests, lockfiles, generated and code", () => {
  assert.equal(classifyFile(file("docs/INTELLIGENCE.md")), "docs");
  assert.equal(classifyFile(file("AGENTS.md")), "docs");
  assert.equal(classifyFile(file("llms.txt")), "docs");
  assert.equal(classifyFile(file("apps/web/e2e/intelligence.spec.ts")), "tests");
  assert.equal(classifyFile(file("apps/web/src/lib/feed.test.ts")), "tests");
  assert.equal(classifyFile(file("internal/api/intel_query_test.go")), "tests");
  assert.equal(classifyFile(file("pnpm-lock.yaml")), "lock");
  assert.equal(classifyFile(file("go.sum")), "lock");
  assert.equal(classifyFile(file("web/src/api/schema.d.ts")), "generated");
  assert.equal(classifyFile(file("internal/webui/dist/assets/index-old.js")), "generated");
  assert.equal(classifyFile(file("web/public/brand/charts/label-confidence-high.svg")), "generated");
  assert.equal(classifyFile(file(".env.example")), "config");
  assert.equal(classifyFile(file("openapi.yaml")), "config");
  assert.equal(classifyFile(file(".github/workflows/ci.yml")), "config");
  assert.equal(classifyFile(file("apps/web/src/components/cwe-tag.tsx")), "code");
  assert.equal(classifyFile(file("internal/api/intel_query.go")), "code");
});

test("large review threshold uses files or changed lines", () => {
  const many = Array.from({ length: LARGE_REVIEW_FILE_THRESHOLD }, (_, i) => file(`src/f${i}.ts`, 2));
  assert.equal(isLargeReview(many), true);
  const heavy = [file("src/one.ts", LARGE_REVIEW_LINE_THRESHOLD, 0)];
  assert.equal(isLargeReview(heavy), true);
  assert.equal(isLargeReview([file("src/a.ts", 10), file("README.md", 4)]), false);
  assert.equal(isLargeReview([]), false);
});

test("impact order puts findings, code and churn first and low-signal last", () => {
  const files = [
    file("pnpm-lock.yaml", 1000),
    file("docs/INTELLIGENCE.md", 300),
    file("apps/web/e2e/feed.spec.ts", 200),
    file(".env.example", 11),
    file("apps/web/src/components/cwe-tag.tsx", 127),
    file("internal/api/intel_query.go", 400),
  ];
  const findingsByFile = new Map([
    ["apps/web/src/components/cwe-tag.tsx", [finding("f1", "error", "apps/web/src/components/cwe-tag.tsx")]],
  ]);
  const ordered = orderReviewFiles(files, findingsByFile, "impact").map((info) => info.file.path);
  assert.equal(ordered[0], "apps/web/src/components/cwe-tag.tsx");
  assert.ok(ordered.indexOf("internal/api/intel_query.go") < ordered.indexOf("apps/web/e2e/feed.spec.ts"));
  assert.ok(ordered.indexOf("apps/web/e2e/feed.spec.ts") < ordered.indexOf("docs/INTELLIGENCE.md"));
  assert.ok(ordered.indexOf("docs/INTELLIGENCE.md") < ordered.indexOf("pnpm-lock.yaml"));
  assert.equal(orderReviewFiles(files, findingsByFile, "patch")[0].file.path, "pnpm-lock.yaml");
});

test("filter combines query, category, hide reviewed and low-signal collapse", () => {
  const files = [
    file(".env.example", 11),
    file("apps/web/src/components/cwe-tag.tsx", 127),
    file("apps/web/e2e/intelligence.spec.ts", 17),
    file("docs/INTELLIGENCE.md", 80),
    file("pnpm-lock.yaml", 500),
  ];
  const infos = orderReviewFiles(files, new Map(), "patch");
  const reviewed = new Map([["apps/web/e2e/intelligence.spec.ts", true]]);
  const base = {
    query: "",
    categoryFilter: "all",
    hideReviewed: false,
    showLowSignal: false,
    reviewedMap: reviewed,
  };
  assert.deepEqual(
    filterReviewFiles(infos, base).map((i) => i.file.path),
    [".env.example", "apps/web/src/components/cwe-tag.tsx"],
  );
  assert.equal(filterReviewFiles(infos, { ...base, showLowSignal: true }).length, 5);
  assert.deepEqual(
    filterReviewFiles(infos, { ...base, showLowSignal: true, categoryFilter: "tests" }).map((i) => i.file.path),
    ["apps/web/e2e/intelligence.spec.ts"],
  );
  assert.deepEqual(
    filterReviewFiles(infos, { ...base, showLowSignal: true, hideReviewed: true }).map((i) => i.file.path),
    [".env.example", "apps/web/src/components/cwe-tag.tsx", "docs/INTELLIGENCE.md", "pnpm-lock.yaml"],
  );
  // Search reaches a hidden low-signal file.
  assert.deepEqual(
    filterReviewFiles(infos, { ...base, query: "lock" }).map((i) => i.file.path),
    ["pnpm-lock.yaml"],
  );
  // Active file stays visible even when low-signal files are collapsed.
  assert.deepEqual(
    filterReviewFiles(infos, { ...base, currentPath: "docs/INTELLIGENCE.md" }).map((i) => i.file.path),
    [".env.example", "apps/web/src/components/cwe-tag.tsx", "docs/INTELLIGENCE.md"],
  );
  assert.deepEqual(
    filterReviewFiles(infos, { ...base, categoryFilter: "important" }).map((i) => i.file.path),
    [".env.example", "apps/web/src/components/cwe-tag.tsx"],
  );
});

test("risk filter keeps only files with open findings, even low-signal ones", () => {
  const files = [
    file("src/app.ts", 20),
    file("docs/SECURITY.md", 10),
    file("src/other.ts", 8),
  ];
  const findingsByFile = new Map([
    ["docs/SECURITY.md", [finding("f2", "warning", "docs/SECURITY.md")]],
  ]);
  const infos = orderReviewFiles(files, findingsByFile, "impact");
  const filtered = filterReviewFiles(infos, {
    query: "",
    categoryFilter: "risky",
    hideReviewed: false,
    showLowSignal: false,
    reviewedMap: new Map(),
  });
  assert.deepEqual(filtered.map((i) => i.file.path), ["docs/SECURITY.md"]);
});

test("groups keep important order and count unread", () => {
  const files = [
    file("src/a.ts", 10),
    file("src/b.ts", 20),
    file("Root.md", 4),
  ];
  const infos = orderReviewFiles(files, new Map(), "impact");
  const reviewed = new Map([["src/b.ts", true]]);
  const groups = groupReviewFiles(infos, reviewed);
  assert.deepEqual(groups.map((g) => g.directory), ["src", "Root"]);
  assert.equal(groups[0].files.length, 2);
  assert.equal(groups[0].unread, 1);
  assert.equal(groups[1].directory, "Root");
  assert.equal(groups[1].unread, 1);
});

test("progress uses changed lines and chunk navigation stays within bounds", () => {
  const files = Array.from({ length: 23 }, (_, i) => file(`src/f${i}.ts`, i + 1));
  const reviewed = new Map(files.slice(0, 3).map((f) => [f.path, true]));
  const progress = reviewProgress(files, reviewed);
  assert.equal(progress.totalFiles, 23);
  assert.equal(progress.reviewedFiles, 3);
  assert.equal(progress.totalChangedLines, files.reduce((s, f) => s + f.added, 0));
  assert.equal(
    progress.reviewedChangedLines,
    files.slice(0, 3).reduce((s, f) => s + f.added, 0),
  );
  assert.equal(progress.unreadChangedLines, progress.totalChangedLines - progress.reviewedChangedLines);
  assert.ok(progress.percent >= 1, "partial progress should display at least 1%");
  const tiny = reviewProgress([file("src/tiny.ts", 5), file("src/huge.ts", 5000)], new Map([["src/tiny.ts", true]]));
  assert.equal(tiny.percent, 1);
  const chunks = buildReviewChunks(files, reviewed);
  assert.equal(chunks.length, Math.ceil(23 / CHUNK_FILE_COUNT));
  assert.equal(chunks[0].from, 1);
  assert.equal(chunks[0].to, 10);
  assert.equal(chunks[2].from, 21);
  assert.equal(chunks[2].to, 23);
  assert.equal(chunkIndexForPath(chunks, "src/f22.ts"), 2);
  assert.equal(chunkIndexForPath(chunks, "missing.ts"), 0);
  assert.equal(chunkStartFile(chunks[0], reviewed)?.path, "src/f3.ts");
  assert.equal(nextUnreadInOrder(files, reviewed, "src/f2.ts")?.path, "src/f3.ts");
  assert.equal(nextUnreadInOrder(files.slice(0, 3), new Map(files.slice(0, 3).map((f) => [f.path, true])), "src/f2.ts"), undefined);
});

test("counts format with grouping that matches the large review header", () => {
  assert.equal(formatCount(7230), "7,230");
  assert.equal(formatCount(97), "97");
});
