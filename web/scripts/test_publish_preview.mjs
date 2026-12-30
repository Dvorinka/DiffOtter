import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";

import {
  REVIEW_HERO,
  countPublishMarkers,
  decodeEntities,
  parseMarkdown,
  resolveTrustedImage,
  safeLinkHref,
  trustedBrandImages,
} from "../src/lib/publishMarkdown.ts";
import { isReviewChartFile, resolveReviewChartUrl } from "../src/lib/reviewCharts.ts";
import {
  derivePublishGates,
  describeCommitContext,
  describeHeadFreshness,
  describeIntentState,
  inspectPreviewBody,
  shortHead,
} from "../src/lib/publishPreview.ts";

const LEGACY_HERO_BASE = "https://static.diffotter.example/review";
const LEGACY_HERO_LINES = {
  lightLine: `<img src="${LEGACY_HERO_BASE}/review-hero-light.png#gh-light-mode-only" alt="" width="360">`,
  darkLine: `<img src="${LEGACY_HERO_BASE}/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">`,
};

function flattenText(nodes) {
  let out = "";
  for (const node of nodes ?? []) {
    if (node.type === "text" || node.type === "code") out += node.value;
    else if (node.type === "break") out += "\n";
    else if (node.type === "image") out += node.fallback;
    else if (node.children) out += flattenText(node.children);
  }
  return out;
}

function walkBlocks(blocks, visit) {
  for (const block of blocks) {
    visit(block);
    if (block.children) walkBlocks(block.children, visit);
    if (block.items) {
      for (const item of block.items) {
        assert.equal(typeof item.checked === "boolean" || item.checked === null, true);
        walkBlocks(item.children, visit);
      }
    }
  }
}

function walkInline(nodes, visit) {
  for (const node of nodes ?? []) {
    visit(node);
    if (node.children) walkInline(node.children, visit);
  }
}

test("headings, paragraphs and inline GFM render to typed nodes", () => {
  const blocks = parseMarkdown(
    "## Summary\n\nState: **warning** with _context_ and ~~old~~ `code` [Docs](https://example.com/a) <https://example.org/b> &lt;script&gt; &amp; escaped \\*star\\*.\n\n- first\n- second\n  - nested\n",
  );
  assert.equal(blocks[0].type, "heading");
  assert.equal(blocks[0].level, 2);
  assert.equal(flattenText(blocks[0].children), "Summary");
  const paragraph = blocks[1];
  assert.equal(paragraph.type, "paragraph");
  const types = [];
  walkInline(paragraph.children, (node) => types.push(node.type));
  assert.ok(types.includes("strong"));
  assert.ok(types.includes("em"));
  assert.ok(types.includes("del"));
  assert.ok(types.includes("code"));
  assert.ok(types.includes("link"));
  const links = [];
  walkInline(paragraph.children, (node) => {
    if (node.type === "link") links.push(node.href);
  });
  assert.deepEqual(links, ["https://example.com/a", "https://example.org/b"]);
  const text = flattenText(paragraph.children);
  assert.ok(text.includes("<script>"));
  assert.ok(text.includes("&"));
  assert.ok(text.includes("*star*"));
  const list = blocks[2];
  assert.equal(list.type, "list");
  assert.equal(list.items.length, 2);
  assert.ok(list.items[1].children.some((child) => child.type === "list"));
});

test("raw HTML, unsafe links and untrusted images stay inert text", () => {
  assert.equal(safeLinkHref("javascript:alert(1)"), null);
  assert.equal(safeLinkHref("data:text/html,hi"), null);
  assert.equal(safeLinkHref("vbscript:msgbox(1)"), null);
  assert.equal(safeLinkHref("https://example.com/path"), "https://example.com/path");
  assert.equal(resolveTrustedImage("https://evil.test/logo.svg"), null);
  assert.equal(resolveTrustedImage("/brand/../logo.svg"), null);
  assert.equal(resolveTrustedImage("/brand/diffotter-mark.svg"), "/brand/diffotter-mark.svg");
  assert.equal(resolveTrustedImage("assets/diffotter-logo.svg"), "/brand/diffotter-logo.svg");
  assert.ok(trustedBrandImages().length >= 4);

  const blocks = parseMarkdown(
    "[bad](javascript:alert(1)) ![Remote](https://evil.test/x.png) ![Missing](/brand/missing.svg) ![Otter](/brand/diffotter-mark.svg) <img src=x onerror=alert(1)> <script>alert(2)</script>",
  );
  const paragraph = blocks[0];
  assert.equal(paragraph.type, "paragraph");
  const nodes = [];
  walkInline(paragraph.children, (node) => nodes.push(node));
  assert.equal(nodes.some((node) => node.type === "link"), false);
  const images = nodes.filter((node) => node.type === "image");
  assert.equal(images.length, 1);
  assert.equal(images[0].src, "/brand/diffotter-mark.svg");
  const text = flattenText(paragraph.children);
  assert.ok(text.includes("[Image: Remote]"));
  assert.ok(text.includes("[Image: Missing]"));
  assert.ok(text.includes("<img src=x onerror=alert(1)>"));
  assert.ok(text.includes("<script>alert(2)</script>"));
  assert.ok(text.includes("[bad](javascript:alert(1))"));
});

test("details/summary, tables, task lists, diff blocks and notices parse safely", () => {
  const source = [
    "<details open>",
    "<summary>What changed and review scope</summary>",
    "",
    "- [x] Reviewed the patch",
    "- [ ] Verify the follow-up",
    "  - nested check",
    "",
    "| Area | Detail | Files |",
    "| :--- | --- | ---: |",
    "| CI | Runs two shards | 1 |",
    "| Tests | Scope editor checks | 3 |",
    "",
    "```diff",
    "diff --git a/x b/x",
    "--- a/x",
    "+++ b/x",
    "@@ -1 +1 @@",
    "-old",
    "+new",
    "```",
    "</details>",
    "",
    "> [!WARNING]",
    "> Coverage is partial. One generated file was skipped.",
    "",
    "> **Incomplete run:** snapshot complete=false.",
    "> - reason one",
  ].join("\n");
  const blocks = parseMarkdown(source);
  const details = blocks.find((block) => block.type === "details");
  assert.ok(details);
  assert.equal(details.open, true);
  assert.equal(flattenText(details.summary), "What changed and review scope");
  const list = details.children.find((block) => block.type === "list");
  assert.ok(list);
  assert.equal(list.items[0].checked, true);
  assert.equal(list.items[1].checked, false);
  assert.ok(list.items[1].children.some((block) => block.type === "list"));
  const table = details.children.find((block) => block.type === "table");
  assert.ok(table);
  assert.deepEqual(table.align, ["left", null, "right"]);
  assert.equal(flattenText(table.header[0]), "Area");
  assert.equal(table.rows.length, 2);
  assert.equal(flattenText(table.rows[0][1]), "Runs two shards");
  const code = details.children.find((block) => block.type === "code");
  assert.ok(code);
  assert.equal(code.lang, "diff");
  assert.ok(code.value.includes("+new"));
  const alert = blocks.find((block) => block.type === "alert");
  assert.ok(alert);
  assert.equal(alert.kind, "warning");
  assert.ok(flattenText(alert.children[0].children).includes("Coverage is partial"));
  const quote = blocks.find((block) => block.type === "blockquote");
  assert.ok(quote);
  assert.equal(quote.children[0].type, "paragraph");
  assert.ok(flattenText(quote.children[0].children).includes("Incomplete run"));
  assert.equal(quote.children[1].type, "list");
});

test("diffs inside nested list items keep their content readable", () => {
  const source = [
    "## Suggestions",
    "",
    "- **Use an explicit timeout** at `internal/webhook/client.go` line 28: add one.",
    "  ```diff",
    "  diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
    "  --- a/internal/webhook/client.go",
    "  +++ b/internal/webhook/client.go",
    "  @@ -28,1 +28,2 @@",
    "  - c.HTTP = nil",
    "  + c.HTTP = &http.Client{Timeout: 30 * time.Second}",
    "  ```",
    "  - Skipped: generated client cannot be edited",
  ].join("\n");
  const blocks = parseMarkdown(source);
  const list = blocks[1];
  assert.equal(list.type, "list");
  assert.ok(flattenText(list.items[0].children[0].children).includes("Use an explicit timeout"));
  const code = list.items[0].children.find((block) => block.type === "code");
  assert.ok(code);
  assert.equal(code.lang, "diff");
  assert.ok(code.value.startsWith("diff --git"));
  assert.ok(code.value.includes("+ c.HTTP = &http.Client{Timeout: 30 * time.Second}"));
  const nested = list.items[0].children.find((block) => block.type === "list");
  assert.ok(nested);
  assert.ok(flattenText(nested.items[0].children[0].children).includes("generated client cannot be edited"));
});

test("ordered lists and task lists parse with the expected markers", () => {
  const blocks = parseMarkdown("1. First step\n2. Second step\n\n- [ ] Open task\n- [X] Done task\n\n---\n");
  assert.equal(blocks[0].type, "list");
  assert.equal(blocks[0].ordered, true);
  assert.equal(blocks[0].start, 1);
  assert.equal(blocks[0].items.length, 2);
  assert.equal(flattenText(blocks[0].items[1].children[0].children), "Second step");
  assert.equal(blocks[1].type, "list");
  assert.equal(blocks[1].ordered, false);
  assert.equal(blocks[1].items[0].checked, false);
  assert.equal(blocks[1].items[1].checked, true);
  assert.equal(blocks[2].type, "hr");
});

test("comments and markers are hidden from reading output but preserved in source", () => {
  const source = "Review line\n\n<!-- diffotter:run=run_1:head=abc123 -->\n";
  const blocks = parseMarkdown(source);
  assert.equal(blocks.length, 1);
  assert.equal(flattenText(blocks[0].children), "Review line");
  assert.equal(countPublishMarkers(source), 1);
  const decoded = decodeEntities("&lt;b&gt;safe&lt;/b&gt; &#38; &#x41; &nbsp; &unknown;");
  assert.equal(decoded, "<b>safe</b> & A \u00a0 &unknown;");
});

test("approved review hero PNGs are bundled locally with valid PNG headers", () => {
  for (const variant of ["light", "dark"]) {
    assert.equal(REVIEW_HERO[`${variant}Src`], `/brand/review-hero-${variant}.png`);
  }
  for (const asset of [
    "review-hero-light.png",
    "review-hero-dark.png",
    "review-hero-attention-light.png",
    "review-hero-attention-dark.png",
    "review-hero-incomplete-light.png",
    "review-hero-incomplete-dark.png",
  ]) {
    const bytes = fs.readFileSync(new URL(`../public/brand/${asset}`, import.meta.url));
    assert.equal(bytes.subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    assert.ok(bytes.length > 1000);
  }
});

test("approved review chart pieces are bundled locally and every file is a fixed known name", () => {
  const dir = new URL("../public/brand/charts/", import.meta.url);
  const files = fs.readdirSync(dir).sort();
  // Matches the generated Go renderer golden (internal/publish/charts_test.go):
  // risk/coverage panels, 101 ring, 32 score, 34 count, 60 current, 17 label, 5 mark.
  assert.equal(files.length, 285);
  for (const file of files) {
    assert.equal(isReviewChartFile(file), true, `unexpected chart asset ${file}`);
    const bytes = fs.readFileSync(new URL(file, dir), "utf8");
    assert.ok(bytes.trimStart().startsWith("<svg "), `${file} is not an SVG`);
    assert.ok(bytes.includes("</svg>"), `${file} is truncated`);
  }
  for (const file of files.filter((name) => /-(light|dark)\.svg$/.test(name))) {
    const other = file.replace(/-(light|dark)\.svg$/, (_match, tone) => `-${tone === "light" ? "dark" : "light"}.svg`);
    assert.equal(files.includes(other), true, `${file} lacks its pair ${other}`);
  }
  assert.equal(resolveReviewChartUrl("https://static.diffotter.example/review/charts/risk-5-light.svg"), "/brand/charts/risk-5-light.svg");
  assert.equal(resolveReviewChartUrl("https://static.diffotter.example/review/charts/risk-9-light.svg"), null);
  assert.equal(resolveReviewChartUrl("https://static.diffotter.example/review/charts/risk-5-light.svg?x=1"), null);
  assert.equal(resolveReviewChartUrl("https://static.diffotter.example/review/charts/risk-5-light.svg#frag"), null);
  assert.equal(resolveReviewChartUrl("https://user:pass@static.diffotter.example/review/charts/risk-5-light.svg"), null);
  assert.equal(resolveReviewChartUrl("https://static.diffotter.example/review/charts/../charts/risk-5-light.svg"), null);
  assert.equal(resolveReviewChartUrl("http://static.diffotter.example/review/charts/risk-5-light.svg"), null);
  assert.equal(resolveReviewChartUrl("http://127.0.0.1:8787/review/charts/risk-5-light.svg"), "/brand/charts/risk-5-light.svg");
  assert.equal(resolveReviewChartUrl("http://localhost:8787/charts/risk-5-light.svg"), "/brand/charts/risk-5-light.svg");
  assert.equal(resolveReviewChartUrl("https://evil.test/review-hero-light.png"), null);
});

test("renderer chart picture pairs map to local theme-aware chart files", () => {
  const base = "https://static.diffotter.example/review";
  const source = [
    "<picture>",
    `<source media="(prefers-color-scheme: dark)" srcset="${base}/charts/risk-5-dark.svg">`,
    `<img src="${base}/charts/risk-5-light.svg" alt="Merge risk level 5 of 5, Critical" width="320">`,
    "</picture>",
    "<picture>",
    `<source media="(prefers-color-scheme: dark)" srcset="${base}/charts/coverage-10-dark.svg">`,
    `<img src="${base}/charts/coverage-10-light.svg" alt="3 of 3 files analyzed" width="320">`,
    "</picture>",
    "",
    "<!-- diffotter:run=run_1:head=abc -->",
  ].join("\n");
  const blocks = parseMarkdown(source);
  assert.equal(blocks.length, 2);
  assert.equal(blocks[0].type, "reviewChart");
  assert.equal(blocks[0].lightSrc, "/brand/charts/risk-5-light.svg");
  assert.equal(blocks[0].darkSrc, "/brand/charts/risk-5-dark.svg");
  assert.equal(blocks[0].alt, "Merge risk level 5 of 5, Critical");
  assert.equal(blocks[0].width, 320);
  assert.equal(blocks[1].type, "reviewChart");
  assert.equal(blocks[1].lightSrc, "/brand/charts/coverage-10-light.svg");
  assert.equal(blocks[1].darkSrc, "/brand/charts/coverage-10-dark.svg");
  assert.equal(blocks[1].alt, "3 of 3 files analyzed");
  const serialized = JSON.stringify(blocks);
  assert.equal(serialized.includes("static.diffotter.example"), false);
  assert.equal(serialized.includes("https://"), false);
  assert.equal(serialized.includes("<picture>"), false);
});

test("inline renderer chart marks, scorecard images and linked current segments map locally", () => {
  const base = "https://static.diffotter.example/review";
  const source = [
    `## <img src="${base}/charts/mark-error.svg" alt="◆" width="20"> Error in security at [file](https://example.com/file#L1)`,
    "",
    "| Open findings | Risk score | Coverage |",
    "| :-: | :-: | :-: |",
    `| <img src="${base}/charts/count-error-1.svg" alt="1" width="64"> <img src="${base}/charts/count-warning-2.svg" alt="2" width="64"> | <img src="${base}/charts/score-11.svg" alt="11" width="64"> | <img src="${base}/charts/ring-100.svg" alt="100%" width="64"> |`,
    "",
    `<img src="${base}/charts/current-done-3.svg" alt="Data: 1 line changed" title="Data: 1 line changed" width="75"><a href="https://github.com/octo/example/blob/abc/file#L1"><img src="${base}/charts/current-error-6.svg" alt="Runtime: 2 lines changed, 1 error" title="Runtime: 2 lines changed, 1 error" width="150"></a>`,
    "",
    `- <img src="${base}/charts/mark-pass.svg" alt="" width="16"> **Pass:** Tests updated.`,
    `- <img src="${base}/charts/mark-gap.svg" alt="" width="16"> **Skipped:** PR title requirements.`,
  ].join("\n");
  const blocks = parseMarkdown(source);
  assert.equal(blocks[0].type, "heading");
  const headingImages = [];
  walkInline(blocks[0].children, (node) => {
    if (node.type === "image") headingImages.push(node);
  });
  assert.equal(headingImages.length, 1);
  assert.equal(headingImages[0].src, "/brand/charts/mark-error.svg");
  assert.equal(headingImages[0].alt, "◆");
  assert.equal(headingImages[0].width, 20);
  assert.equal(headingImages[0].chart, true);
  assert.equal(flattenText(blocks[0].children).includes("Error in security"), true);

  assert.equal(blocks[1].type, "table");
  const row = blocks[1].rows[0];
  const countImages = row[0].filter((node) => node.type === "image");
  assert.deepEqual(countImages.map((node) => node.src), [
    "/brand/charts/count-error-1.svg",
    "/brand/charts/count-warning-2.svg",
  ]);
  assert.deepEqual(countImages.map((node) => node.width), [64, 64]);
  assert.equal(row[1][0].type, "image");
  assert.equal(row[1][0].src, "/brand/charts/score-11.svg");
  assert.equal(row[2][0].src, "/brand/charts/ring-100.svg");
  assert.equal(row[2][0].alt, "100%");

  assert.equal(blocks[2].type, "paragraph");
  assert.equal(blocks[2].children[0].type, "image");
  assert.equal(blocks[2].children[0].src, "/brand/charts/current-done-3.svg");
  assert.equal(blocks[2].children[0].title, "Data: 1 line changed");
  assert.equal(blocks[2].children[0].width, 75);
  assert.equal(blocks[2].children[1].type, "link");
  assert.equal(blocks[2].children[1].href, "https://github.com/octo/example/blob/abc/file#L1");
  assert.equal(blocks[2].children[1].children[0].type, "image");
  assert.equal(blocks[2].children[1].children[0].src, "/brand/charts/current-error-6.svg");
  assert.equal(blocks[2].children[1].children[0].title, "Runtime: 2 lines changed, 1 error");
  assert.equal(blocks[2].children[1].children[0].width, 150);

  assert.equal(blocks[3].type, "list");
  assert.equal(blocks[3].items.length, 2);
  assert.equal(blocks[3].items[0].children[0].children[0].type, "image");
  assert.equal(blocks[3].items[0].children[0].children[0].src, "/brand/charts/mark-pass.svg");
  assert.equal(blocks[3].items[1].children[0].children[0].src, "/brand/charts/mark-gap.svg");
  const serialized = JSON.stringify(blocks);
  assert.equal(serialized.includes("static.diffotter.example"), false);
  assert.equal(serialized.includes('"href":"https://example.com/file#L1"'), true);
  assert.equal(serialized.includes('"href":"https://github.com/octo/example/blob/abc/file#L1"'), true);
});

test("malformed chart pictures and raw chart HTML stay inert without remote fetches", () => {
  const base = "https://static.diffotter.example/review";
  const malformed = [
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/charts/risk-9-dark.svg">\n<img src="${base}/charts/risk-9-light.svg" alt="Unknown" width="320">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/charts/coverage-6-dark.svg">\n<img src="${base}/charts/risk-5-light.svg" alt="Mismatched" width="320">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="https://evil.test/charts/risk-5-dark.svg">\n<img src="${base}/charts/risk-5-light.svg" alt="Base mismatch" width="320">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/charts/risk-5-dark.svg?x=1">\n<img src="${base}/charts/risk-5-light.svg?x=1" alt="Query" width="320">\n</picture>`,
  ];
  for (const source of malformed) {
    const blocks = parseMarkdown(source);
    assert.equal(blocks.some((block) => block.type === "reviewChart"), false);
    assert.equal(JSON.stringify(blocks).includes("/brand/charts/"), false);
    assert.ok(flattenText(blocks[0].children).includes("<picture>"));
  }
  const raw = [
    `<img src="${base}/charts/risk-9-light.svg" alt="Unknown" width="20">`,
    `<img src="${base}/charts/mark-error.svg" alt="Too wide" width="999">`,
    `<img src="${base}/charts/mark-error.svg" alt="No width">`,
    `<img src="https://evil.test/logo.svg" alt="Remote" width="20">`,
    `<a href="javascript:alert(1)"><img src="${base}/charts/mark-error.svg" alt="Bad link" width="20"></a>`,
    `<a href="https://example.com/x"><img src="${base}/charts/risk-9-light.svg" alt="Bad image" width="20"></a>`,
  ].join("\n");
  const blocks = parseMarkdown(raw);
  assert.equal(blocks.length, 1);
  assert.equal(blocks[0].type, "paragraph");
  const nodes = [];
  walkInline(blocks[0].children, (node) => nodes.push(node));
  assert.equal(nodes.some((node) => node.type === "image"), false);
  assert.equal(nodes.some((node) => node.type === "link"), false);
  const text = flattenText(blocks[0].children);
  assert.ok(text.includes("risk-9-light.svg"));
  assert.ok(text.includes("Too wide"));
  assert.ok(text.includes("javascript:alert(1)"));
  assert.ok(text.includes("evil.test/logo.svg"));
  const imageWithEntities = parseMarkdown(
    `<img src="${base}/charts/mark-gap.svg" alt="A &#34;quoted&#34; &amp; &lt;safe&gt;" title="T &#34;one&#34;" width="16">`,
  );
  assert.equal(imageWithEntities[0].type, "paragraph");
  const decoded = imageWithEntities[0].children[0];
  assert.equal(decoded.type, "image");
  assert.equal(decoded.alt, 'A "quoted" & <safe>');
  assert.equal(decoded.title, 'T "one"');
  const fenced = parseMarkdown("```html\n" + malformed[0] + "\n```");
  assert.equal(fenced[0].type, "code");
  assert.ok(fenced[0].value.includes("<picture>"));
});

test("exact theme-aware review hero picture goldens map to bundled state artwork", () => {
  const base = "https://static.diffotter.example/review";
  const cases = [
    { state: "clean", light: "review-hero-light.png", dark: "review-hero-dark.png" },
    { state: "attention", light: "review-hero-attention-light.png", dark: "review-hero-attention-dark.png" },
    { state: "incomplete", light: "review-hero-incomplete-light.png", dark: "review-hero-incomplete-dark.png" },
  ];
  for (const item of cases) {
    const picture = [
      "<picture>",
      `<source media="(prefers-color-scheme: dark)" srcset="${base}/${item.dark}">`,
      `<img src="${base}/${item.light}" alt="" width="360">`,
      "</picture>",
    ].join("\n");
    const blocks = parseMarkdown(`Intro\n\n${picture}\n\nOutro\n`);
    assert.equal(blocks.length, 3);
    assert.equal(blocks[1].type, "reviewHero");
    assert.equal(blocks[1].state, item.state);
    assert.equal(blocks[1].lightSrc, `/brand/${item.light}`);
    assert.equal(blocks[1].darkSrc, `/brand/${item.dark}`);
    assert.equal(blocks[1].width, 360);
    const serialized = JSON.stringify(blocks);
    assert.equal(serialized.includes("static.diffotter.example"), false);
    assert.equal(serialized.includes("https://"), false);
    assert.equal(serialized.includes("<picture>"), false);
  }
});

test("malformed or mismatched review hero picture blocks stay inert text", () => {
  const base = "https://static.diffotter.example/review";
  const malformed = [
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/review-hero-attention-dark.png">\n<img src="${base}/review-hero-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/review-hero-dark.png">\n<img src="${base}/review-hero-dark.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="https://evil.test/review-hero-attention-dark.png">\n<img src="${base}/review-hero-attention-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/review-hero-unknown-dark.png">\n<img src="${base}/review-hero-unknown-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<img src="${base}/review-hero-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/review-hero-dark.png?x=1">\n<img src="${base}/review-hero-light.png?x=1" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="https://static.diffotter.example/review/review-hero-dark.png">\n<img src="https://static.diffotter.example/review/review-hero-light.png" alt="x" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="https://static.diffotter.example/review/../review-hero-attention-dark.png">\n<img src="https://static.diffotter.example/review/../review-hero-attention-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="https://user:pass@static.diffotter.example/review/review-hero-attention-dark.png">\n<img src="https://user:pass@static.diffotter.example/review/review-hero-attention-light.png" alt="" width="360">\n</picture>`,
    `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="http://static.diffotter.example/review/review-hero-attention-dark.png">\n<img src="http://static.diffotter.example/review/review-hero-attention-light.png" alt="" width="360">\n</picture>`,
  ];
  for (const source of malformed) {
    const blocks = parseMarkdown(source);
    assert.equal(blocks.some((block) => block.type === "reviewHero"), false);
    assert.equal(JSON.stringify(blocks).includes("/brand/review-hero-"), false);
    assert.ok(flattenText(blocks[0].children).includes("<picture>"));
  }
  const fenced = parseMarkdown(
    "```html\n" +
      `<picture>\n<source media="(prefers-color-scheme: dark)" srcset="${base}/review-hero-attention-dark.png">\n<img src="${base}/review-hero-attention-light.png" alt="" width="360">\n</picture>` +
      "\n```",
  );
  assert.equal(fenced[0].type, "code");
  assert.ok(fenced[0].value.includes("<picture>"));
  const unknownPicture = parseMarkdown("<picture>\n<source srcset=\"https://evil.test/a.png\">\n<img src=\"https://evil.test/a.png\">\n</picture>");
  assert.equal(unknownPicture.every((block) => block.type === "paragraph"), true);
  assert.ok(flattenText(unknownPicture[0].children).includes("evil.test"));
});

test("exact theme-aware review hero pair maps to one bundled image block", () => {
  for (const pair of [
    [LEGACY_HERO_LINES.lightLine, LEGACY_HERO_LINES.darkLine],
    [
      '<img src="https://assets.example.org/diffotter/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="https://assets.example.org/diffotter/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
    [
      '<img src="http://127.0.0.1:8787/charts/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="http://127.0.0.1:8787/charts/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
  ]) {
    const blocks = parseMarkdown(`Intro\n\n${pair[0]}\n${pair[1]}\n\nOutro\n`);
    assert.equal(blocks.length, 3);
    assert.equal(blocks[1].type, "reviewHero");
    assert.equal(blocks[1].state, "clean");
    assert.equal(blocks[1].lightSrc, "/brand/review-hero-light.png");
    assert.equal(blocks[1].darkSrc, "/brand/review-hero-dark.png");
    assert.equal(blocks[1].width, 360);
    const serialized = JSON.stringify(blocks);
    assert.equal(serialized.includes("static.diffotter.example"), false);
    assert.equal(serialized.includes("https://"), false);
    assert.equal(serialized.includes("<img"), false);
  }
  for (const malformedPair of [
    [
      '<img src="https://static.diffotter.example/review/../review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="https://static.diffotter.example/review/../review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
    [
      '<img src="https://user:pass@static.diffotter.example/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="https://user:pass@static.diffotter.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
    [
      '<img src="http://static.diffotter.example/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="http://static.diffotter.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
    [
      '<img src="https://static.diffotter.example/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
      '<img src="https://other.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
    [
      '<img src="https://static.diffotter.example/review/review-hero-light.png?token=1#gh-light-mode-only" alt="" width="360">',
      '<img src="https://static.diffotter.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">',
    ],
  ]) {
    const blocks = parseMarkdown(`Intro\n\n${malformedPair[0]}\n${malformedPair[1]}\n\nOutro\n`);
    assert.equal(blocks.some((block) => block.type === "reviewHero"), false);
    assert.equal(JSON.stringify(blocks).includes("/brand/review-hero-"), false);
    assert.ok(flattenText(blocks[1].children).includes("<img"));
  }
});

test("single review hero lines and unknown HTML fall back to inert text", () => {
  for (const source of [
    LEGACY_HERO_LINES.lightLine,
    LEGACY_HERO_LINES.darkLine,
    `${LEGACY_HERO_LINES.darkLine}\n${LEGACY_HERO_LINES.lightLine}`,
    `${LEGACY_HERO_LINES.lightLine}\n\n${LEGACY_HERO_LINES.darkLine}`,
    '<img src="https://evil.test/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
    `${LEGACY_HERO_LINES.lightLine} extra`,
    '<img src="https://example.invalid/static/review-hero-light.png#gh-light-mode-only" alt="x" width="360">\n<img src="https://example.invalid/static/review-hero-dark.png#gh-dark-mode-only" alt="x" width="360">',
  ]) {
    const blocks = parseMarkdown(source);
    assert.equal(blocks.some((block) => block.type === "reviewHero"), false);
    assert.equal(JSON.stringify(blocks).includes("/brand/review-hero-"), false);
    assert.equal(blocks.some((block) => block.type === "paragraph"), true);
    assert.ok(flattenText(blocks[0].children).includes("<img"));
  }
  const fenced = parseMarkdown("```html\n" + LEGACY_HERO_LINES.lightLine + "\n" + LEGACY_HERO_LINES.darkLine + "\n```");
  assert.equal(fenced.length, 1);
  assert.equal(fenced[0].type, "code");
  assert.ok(fenced[0].value.includes("review-hero-light.png"));
  assert.equal(resolveTrustedImage("https://example.invalid/static/review-hero-light.png#gh-light-mode-only"), null);
  assert.equal(resolveTrustedImage("/brand/review-hero-light.png"), null);
  const unknown = parseMarkdown('<div onclick="alert(1)">hello</div>\n\n<script>alert(2)</script>');
  assert.equal(unknown.every((block) => block.type === "paragraph"), true);
  const text = unknown.map((block) => flattenText(block.children)).join("\n");
  assert.ok(text.includes('<div onclick="alert(1)">hello</div>'));
  assert.ok(text.includes("<script>alert(2)</script>"));
});

test("malformed and pathological Markdown stays parsed, bounded and readable", () => {
  const longPath = "a/".repeat(4000) + "file.ts";
  const blocks = parseMarkdown(
    [
      `- \`${longPath}\`: modified, +1/-1`,
      "",
      "```diff",
      "+" + "x".repeat(6000),
    ].join("\n"),
  );
  assert.equal(blocks[0].type, "list");
  assert.ok(flattenText(blocks[0].items[0].children[0].children).includes("file.ts"));
  const unclosed = blocks.find((block) => block.type === "code");
  assert.ok(unclosed);
  assert.equal(unclosed.lang, "diff");
  assert.ok(unclosed.value.length > 5000);
  assert.doesNotThrow(() => parseMarkdown(""));
  assert.deepEqual(parseMarkdown("   \n\t\n"), []);
  const bracketStorm = parseMarkdown("[".repeat(500) + "](".repeat(500) + ")".repeat(500));
  assert.equal(Array.isArray(bracketStorm), true);
  const table = parseMarkdown("| A | B |\n| --- | --- |\n| `" + longPath + "` | " + "z".repeat(4000) + " |");
  assert.equal(table[0].type, "table");
  walkBlocks(table, () => {});
});

test("commit context and preview freshness reflect real head facts", () => {
  const current = describeCommitContext({
    reviewedHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    previousHead: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    latestHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  assert.equal(current.hasPrevious, true);
  assert.equal(current.isHistorical, false);
  assert.ok(current.previousSummary.includes("bbbbbbbb to aaaaaaaa"));
  assert.ok(current.latestSummary.includes("latest stored head"));

  const historical = describeCommitContext({
    reviewedHead: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    previousHead: "",
    latestHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  assert.equal(historical.hasPrevious, false);
  assert.equal(historical.isHistorical, true);
  assert.ok(historical.latestSummary.includes("older commit"));
  assert.ok(historical.previousSummary.includes("No earlier commit"));

  const samePrevious = describeCommitContext({
    reviewedHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    previousHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  assert.equal(samePrevious.hasPrevious, false);
  assert.ok(samePrevious.previousSummary.includes("same commit"));

  const fresh = describeHeadFreshness({
    previewHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    reviewedHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  assert.equal(fresh.status, "current");
  assert.ok(fresh.detail.includes("aaaaaaaa"));

  const stalePrevious = describeHeadFreshness({
    previewHead: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    reviewedHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    previousHead: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  });
  assert.equal(stalePrevious.status, "stale");
  assert.ok(stalePrevious.detail.includes("previous head bbbbbbbb"));
  assert.ok(stalePrevious.detail.includes("Write a new preview"));

  const staleUnknown = describeHeadFreshness({
    previewHead: "cccccccccccccccccccccccccccccccccccccccc",
    reviewedHead: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  assert.equal(staleUnknown.status, "stale");
  assert.ok(staleUnknown.detail.includes("does not match"));

  assert.equal(describeHeadFreshness({ previewHead: "", reviewedHead: "a" }).status, "unknown");
  assert.equal(describeHeadFreshness({ previewHead: "a", reviewedHead: "" }).status, "unknown");
  assert.equal(describeHeadFreshness({}).status, "unknown");
  assert.equal(shortHead("1234567890"), "12345678");
  assert.equal(shortHead(null), "unknown");
});

test("publishing gates stay understandable and never imply success for missing reviews", () => {
  const base = {
    publishGloballyEnabled: false,
    repoPublishEnabled: false,
    autoPublishMode: "off",
    canWriteChecks: false,
    canWritePRs: false,
    canPreviewPublish: false,
    canReview: true,
    canOperate: true,
    previewLoading: false,
    publishingMode: null,
    snapshotComplete: false,
    activeRunState: "incomplete",
    runIncompleteReasons: ["patch unavailable"],
    snapshotIncompleteReasons: ["patch exceeds cap"],
  };
  const shadow = derivePublishGates(base);
  assert.equal(shadow.statusLabel, "Publishing blocked");
  assert.equal(shadow.statusTone, "blocked");
  assert.equal(shadow.canWritePreview, false);
  assert.equal(shadow.canPublishCheck, false);
  assert.equal(shadow.canPublishReview, false);
  assert.ok(shadow.blockers.some((line) => line.includes("Shadow mode")));
  assert.ok(shadow.blockers.some((line) => line.includes("Repository opt-in")));
  assert.ok(shadow.blockers.some((line) => line.includes("Snapshot capture is incomplete")));
  assert.ok(shadow.blockers.some((line) => line.includes("patch unavailable")));
  assert.equal(shadow.gates.find((gate) => gate.key === "record")?.value, "Incomplete");
  assert.equal(shadow.gates.find((gate) => gate.key === "record")?.tone, "blocked");
  assert.ok(shadow.gates.find((gate) => gate.key === "auto"));

  const complete = derivePublishGates({
    ...base,
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: true,
    canPreviewPublish: true,
    snapshotComplete: true,
    activeRunState: "completed",
    runIncompleteReasons: [],
    snapshotIncompleteReasons: [],
  });
  assert.equal(complete.statusLabel, "Live publishing gates open");
  assert.equal(complete.canWritePreview, true);
  assert.equal(complete.canPublishCheck, true);
  assert.equal(complete.canPublishReview, true);
  assert.deepEqual(complete.blockers, []);

  const oneScope = derivePublishGates({
    ...base,
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: false,
    canWritePRs: true,
    canPreviewPublish: true,
    snapshotComplete: true,
    activeRunState: "completed",
    runIncompleteReasons: [],
    snapshotIncompleteReasons: [],
  });
  assert.equal(oneScope.statusLabel, "One publish action available");
  assert.equal(oneScope.canPublishCheck, false);
  assert.equal(oneScope.canPublishReview, true);
  assert.deepEqual(oneScope.blockers, []);

  const readOnly = derivePublishGates({
    ...completeInput(base),
    canOperate: false,
  });
  assert.equal(readOnly.canPublishCheck, false);
  assert.ok(readOnly.blockers.some((line) => line.includes("Read-only principal")));

  const missingRun = derivePublishGates({
    ...base,
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: true,
    snapshotComplete: true,
    activeRunState: undefined,
    runIncompleteReasons: [],
    snapshotIncompleteReasons: [],
  });
  assert.equal(missingRun.canWritePreview, false);
  assert.equal(missingRun.gates.find((gate) => gate.key === "record")?.value, "Incomplete");
  assert.ok(missingRun.gates.find((gate) => gate.key === "record")?.detail?.includes("No review run"));
  assert.ok(missingRun.blockers.some((line) => line.includes("No review run")));

  const pendingPublication = derivePublishGates({
    ...completeInput(base),
    publishingMode: "advisory_check",
  });
  assert.equal(pendingPublication.canPublishCheck, false);
  assert.equal(pendingPublication.canPublishReview, false);
  assert.ok(pendingPublication.blockers.some((line) => line.includes("already in progress")));
});

function completeInput(base) {
  return {
    ...base,
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: true,
    canPreviewPublish: true,
    snapshotComplete: true,
    activeRunState: "completed",
    runIncompleteReasons: [],
    snapshotIncompleteReasons: [],
  };
}

test("exact renderer goldens parse into bundled local artwork without remote fetches", () => {
  const dir = new URL("../../internal/publish/testdata/goldens/", import.meta.url);
  const read = (name) => fs.readFileSync(new URL(name, dir), "utf8");
  const cases = [
    {
      name: "clean",
      state: "clean",
      hero: ["/brand/review-hero-light.png", "/brand/review-hero-dark.png"],
      charts: ["/brand/charts/risk-1-light.svg", "/brand/charts/risk-1-dark.svg", "/brand/charts/coverage-10-light.svg", "/brand/charts/coverage-10-dark.svg"],
      inline: ["/brand/charts/count-none.svg", "/brand/charts/score-0.svg", "/brand/charts/ring-100.svg", "/brand/charts/current-done-6.svg"],
    },
    {
      name: "actionable",
      state: "attention",
      scoreImage: false,
      hero: ["/brand/review-hero-attention-light.png", "/brand/review-hero-attention-dark.png"],
      charts: ["/brand/charts/coverage-6-light.svg", "/brand/charts/coverage-6-dark.svg"],
      inline: [
        "/brand/charts/count-error-1.svg",
        "/brand/charts/count-warning-1.svg",
        "/brand/charts/ring-60.svg",
        "/brand/charts/mark-error.svg",
        "/brand/charts/mark-warning.svg",
        "/brand/charts/current-done-3.svg",
        "/brand/charts/current-error-3.svg",
        "/brand/charts/current-gap-3.svg",
      ],
    },
    {
      name: "fixable",
      state: "attention",
      hero: ["/brand/review-hero-attention-light.png", "/brand/review-hero-attention-dark.png"],
      charts: [
        "/brand/charts/risk-5-light.svg",
        "/brand/charts/risk-5-dark.svg",
        "/brand/charts/coverage-10-light.svg",
        "/brand/charts/coverage-10-dark.svg",
      ],
      inline: [
        "/brand/charts/count-error-1.svg",
        "/brand/charts/count-warning-2.svg",
        "/brand/charts/score-11.svg",
        "/brand/charts/ring-100.svg",
        "/brand/charts/mark-error.svg",
        "/brand/charts/mark-warning.svg",
        "/brand/charts/current-warning-3.svg",
        "/brand/charts/current-error-6.svg",
        "/brand/charts/current-done-3.svg",
      ],
    },
    {
      name: "partial",
      state: "incomplete",
      hero: ["/brand/review-hero-incomplete-light.png", "/brand/review-hero-incomplete-dark.png"],
      charts: [
        "/brand/charts/risk-2-light.svg",
        "/brand/charts/risk-2-dark.svg",
        "/brand/charts/coverage-5-light.svg",
        "/brand/charts/coverage-5-dark.svg",
      ],
      inline: [
        "/brand/charts/count-none.svg",
        "/brand/charts/score-2.svg",
        "/brand/charts/ring-50.svg",
        "/brand/charts/current-done-4.svg",
        "/brand/charts/current-gap-4.svg",
      ],
    },
    {
      name: "large",
      state: "attention",
      hero: ["/brand/review-hero-attention-light.png", "/brand/review-hero-attention-dark.png"],
      charts: [
        "/brand/charts/risk-5-light.svg",
        "/brand/charts/risk-5-dark.svg",
        "/brand/charts/coverage-10-light.svg",
        "/brand/charts/coverage-10-dark.svg",
      ],
      inline: [
        "/brand/charts/count-error-6.svg",
        "/brand/charts/count-warning-6.svg",
        "/brand/charts/score-14.svg",
        "/brand/charts/ring-100.svg",
        "/brand/charts/ring-33.svg",
        "/brand/charts/mark-error.svg",
        "/brand/charts/mark-warning.svg",
        "/brand/charts/mark-gap.svg",
        "/brand/charts/mark-pass.svg",
        "/brand/charts/current-done-1.svg",
        "/brand/charts/current-error-2.svg",
        "/brand/charts/current-error-5.svg",
        "/brand/charts/current-done-2.svg",
      ],
    },
  ];

  const collectImages = (blocks) => {
    const images = [];
    const walkBlocks = (list) => {
      for (const block of list ?? []) {
        if (block.type === "reviewHero") images.push({ src: block.lightSrc, kind: "hero" }, { src: block.darkSrc, kind: "hero" });
        if (block.type === "reviewChart") images.push({ src: block.lightSrc, kind: "chart" }, { src: block.darkSrc, kind: "chart" });
        walkInline(block.header ?? [], (node) => {
          if (node.type === "image") images.push({ src: node.src, kind: node.chart ? "inline" : "brand", width: node.width });
        });
        for (const row of block.rows ?? []) {
          for (const cell of row) {
            walkInline(cell, (node) => {
              if (node.type === "image") images.push({ src: node.src, kind: node.chart ? "inline" : "brand", width: node.width });
            });
          }
        }
        walkInline(block.children ?? [], (node) => {
          if (node.type === "image") images.push({ src: node.src, kind: node.chart ? "inline" : "brand", width: node.width });
        });
        if (block.summary) walkInline(block.summary, (node) => {
          if (node.type === "image") images.push({ src: node.src, kind: node.chart ? "inline" : "brand", width: node.width });
        });
        if (block.items) {
          for (const item of block.items) walkBlocks(item.children);
        }
        if (block.type === "alert" || block.type === "blockquote" || block.type === "details") walkBlocks(block.children);
      }
    };
    walkBlocks(blocks);
    return images;
  };

  const renderedTextOutsideCode = (blocks) => {
    let out = "";
    for (const block of blocks) {
      if (block.type === "code") continue;
      if (block.type === "heading" || block.type === "paragraph") out += `${flattenText(block.children)}\n`;
      if (block.header) out += block.header.map((cell) => flattenText(cell)).join(" ") + "\n";
      if (block.rows) out += block.rows.map((row) => row.map((cell) => flattenText(cell)).join(" ")).join("\n") + "\n";
      if (block.summary) out += flattenText(block.summary) + "\n";
      if (block.type === "alert" || block.type === "blockquote" || block.type === "details") out += renderedTextOutsideCode(block.children);
      if (block.type === "list") out += block.items.map((item) => renderedTextOutsideCode(item.children)).join("") + "\n";
    }
    return out;
  };

  const linkedChartImages = (blocks) => {
    const found = [];
    const walk = (list) => {
      const visitInline = (nodes) => {
        for (const node of nodes ?? []) {
          if (node.type === "link") {
            for (const child of node.children ?? []) {
              if (child.type === "image" && child.chart) found.push({ href: node.href, src: child.src });
            }
          }
          if (node.children) visitInline(node.children);
        }
      };
      for (const block of list ?? []) {
        visitInline(block.children ?? []);
        for (const row of block.rows ?? []) for (const cell of row) visitInline(cell);
        if (block.summary) visitInline(block.summary);
        if (block.items) for (const item of block.items) walk(item.children);
        if (block.type === "alert" || block.type === "blockquote" || block.type === "details") walk(block.children);
      }
    };
    walk(blocks);
    return found;
  };

  for (const item of cases) {
    const source = read(`${item.name}.image-on.md`);
    const blocks = parseMarkdown(source);
    assert.equal(blocks[0].type, "reviewHero", `${item.name}: first block hero`);
    assert.equal(blocks[0].state, item.state, `${item.name}: hero state`);
    assert.equal(blocks[0].lightSrc, item.hero[0]);
    assert.equal(blocks[0].darkSrc, item.hero[1]);

    const chartBlocks = blocks.filter((block) => block.type === "reviewChart");
    assert.equal(chartBlocks.length, item.charts.length / 2, `${item.name}: chart panel count`);
    assert.deepEqual(
      chartBlocks.flatMap((block) => [block.lightSrc, block.darkSrc]),
      item.charts,
      `${item.name}: chart panel assets`,
    );

    const images = collectImages(blocks);
    assert.ok(images.every((image) => image.src.startsWith("/brand/")), `${item.name}: every image is local`);
    for (const wanted of item.inline) {
      assert.ok(images.some((image) => image.src === wanted), `${item.name}: missing local chart asset ${wanted}`);
    }
    const serialized = JSON.stringify(blocks);
    assert.equal(serialized.includes("static.diffotter.example"), false, `${item.name}: operator URL did not leak`);
    assert.equal(serialized.includes("https://static."), false, `${item.name}: remote asset URL did not leak`);
    const text = renderedTextOutsideCode(blocks);
    assert.equal(text.includes("<picture>"), false, `${item.name}: picture markup stayed inert-free`);
    assert.equal(text.includes("<img "), false, `${item.name}: img markup stayed inert-free`);
    assert.equal(text.includes(":-:"), false, `${item.name}: :-: separator row parsed as table alignment`);
    assert.equal(text.includes("diffotter:run="), false, `${item.name}: reconciliation marker hidden in reading view`);

    const scorecard = blocks.find(
      (block) => block.type === "table" && block.header.length >= 2 && flattenText(block.header[0]).includes("Open findings"),
    );
    assert.ok(scorecard, `${item.name}: scorecard table`);
    assert.ok(scorecard.align.length === scorecard.header.length && scorecard.align.every((align) => align === "center"), `${item.name}: :-: rows center columns`);
    const tableImages = scorecard.rows.flatMap((row) =>
      row.flatMap((cell) => {
        const found = [];
        walkInline(cell, (node) => {
          if (node.type === "image") found.push(node.src);
        });
        return found;
      }),
    );
    assert.ok(tableImages.length >= 3 && tableImages.every((src) => src.startsWith("/brand/charts/")), `${item.name}: scorecard images local`);
    if (item.scoreImage !== false) {
      assert.ok(tableImages.some((src) => src.includes("/score-")), `${item.name}: score image present`);
    }
    assert.ok(tableImages.some((src) => src.includes("/ring-")), `${item.name}: ring image present`);

    const changeTable = blocks.find(
      (block) => block.type === "table" && block.header.some((cell) => flattenText(cell).includes("Lines changed")),
    );
    assert.ok(changeTable, `${item.name}: change map table present`);

    assert.equal(countPublishMarkers(source), 1, `${item.name}: source keeps exactly one marker`);
    assert.ok(source.includes(`<!-- diffotter:run=run_1:head=`), `${item.name}: exact source unchanged`);
    if (item.name === "actionable" || item.name === "large") {
      const linked = linkedChartImages(blocks);
      assert.ok(linked.some((entry) => entry.href.startsWith("https://github.com/") && entry.src.startsWith("/brand/charts/current-")), `${item.name}: linked ribbon segment stays a safe local chart link`);
    }
    if (item.name === "large") {
      assert.ok(images.some((image) => image.src === "/brand/charts/mark-pass.svg"));
      assert.ok(images.some((image) => image.src === "/brand/charts/mark-gap.svg"));
      const checksHeading = blocks.findIndex((block) => block.type === "heading" && flattenText(block.children).includes("Pre-merge checks"));
      assert.ok(checksHeading >= 0);
      const checksText = renderedTextOutsideCode(blocks.slice(checksHeading));
      assert.ok(checksText.includes("Pass:") && checksText.includes("Skipped:") && checksText.includes("Error:"));
    }

    const offSource = read(`${item.name}.md`);
    const offBlocks = parseMarkdown(offSource);
    assert.equal(offBlocks.some((block) => block.type === "reviewHero" || block.type === "reviewChart"), false, `${item.name}: image-off has no artwork`);
    assert.equal(JSON.stringify(offBlocks).includes("static.diffotter.example"), false, `${item.name}: image-off has no remote URL`);
    assert.equal(countPublishMarkers(offSource), 1, `${item.name}: image-off source keeps marker`);
  }
});

test("intent state notices and body inspection state partial warnings plainly", () => {
  assert.match(describeIntentState("previewed").text, /never posts to GitHub/);
  assert.equal(describeIntentState("pending").tone, "warn");
  assert.equal(describeIntentState("unknown").tone, "warn");
  assert.equal(describeIntentState("failed").tone, "danger");
  assert.equal(describeIntentState("published").tone, "ok");
  assert.equal(describeIntentState("superseded").tone, "neutral");
  assert.match(describeIntentState("weird").text, /weird/);

  const good = inspectPreviewBody("Body\n\n<!-- diffotter:run=run_1:head=abc -->\n");
  assert.equal(good.canRender, true);
  assert.equal(good.markerCount, 1);
  assert.deepEqual(good.warnings, []);

  const missingMarker = inspectPreviewBody("Body only");
  assert.equal(missingMarker.canRender, true);
  assert.equal(missingMarker.markerCount, 0);
  assert.ok(missingMarker.warnings.some((line) => line.includes("No publish reconciliation marker")));

  const duplicateMarker = inspectPreviewBody("<!-- diffotter:run=a -->\n<!-- diffotter:run=b -->");
  assert.ok(duplicateMarker.warnings.some((line) => line.includes("found 2")));

  const empty = inspectPreviewBody("   \n");
  assert.equal(empty.canRender, false);
  assert.ok(empty.warnings.some((line) => line.includes("empty")));
  assert.ok(empty.warnings.some((line) => line.includes("No publish reconciliation marker")));
});
