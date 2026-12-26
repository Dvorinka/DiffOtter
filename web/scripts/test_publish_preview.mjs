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
import {
  derivePublishGates,
  describeCommitContext,
  describeHeadFreshness,
  describeIntentState,
  inspectPreviewBody,
  shortHead,
} from "../src/lib/publishPreview.ts";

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
  const source = `Intro\n\n${REVIEW_HERO.lightLine}\n${REVIEW_HERO.darkLine}\n\nOutro\n`;
  const blocks = parseMarkdown(source);
  assert.equal(blocks.length, 3);
  assert.equal(blocks[1].type, "reviewHero");
  assert.equal(blocks[1].lightSrc, "/brand/review-hero-light.png");
  assert.equal(blocks[1].darkSrc, "/brand/review-hero-dark.png");
  assert.equal(blocks[1].width, 360);
  const serialized = JSON.stringify(blocks);
  assert.equal(serialized.includes("example.invalid"), false);
  assert.equal(serialized.includes("https://"), false);
  assert.equal(serialized.includes("<img"), false);
});

test("single review hero lines and unknown HTML fall back to inert text", () => {
  for (const source of [
    REVIEW_HERO.lightLine,
    REVIEW_HERO.darkLine,
    `${REVIEW_HERO.darkLine}\n${REVIEW_HERO.lightLine}`,
    `${REVIEW_HERO.lightLine}\n\n${REVIEW_HERO.darkLine}`,
    '<img src="https://evil.test/review-hero-light.png#gh-light-mode-only" alt="" width="360">',
    `${REVIEW_HERO.lightLine} extra`,
    '<img src="https://example.invalid/static/review-hero-light.png#gh-light-mode-only" alt="x" width="360">\n<img src="https://example.invalid/static/review-hero-dark.png#gh-dark-mode-only" alt="x" width="360">',
  ]) {
    const blocks = parseMarkdown(source);
    assert.equal(blocks.some((block) => block.type === "reviewHero"), false);
    assert.equal(JSON.stringify(blocks).includes("/brand/review-hero-"), false);
    assert.equal(blocks.some((block) => block.type === "paragraph"), true);
    assert.ok(flattenText(blocks[0].children).includes("<img"));
  }
  const fenced = parseMarkdown("```html\n" + REVIEW_HERO.lightLine + "\n" + REVIEW_HERO.darkLine + "\n```");
  assert.equal(fenced.length, 1);
  assert.equal(fenced[0].type, "code");
  assert.ok(fenced[0].value.includes("example.invalid"));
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
