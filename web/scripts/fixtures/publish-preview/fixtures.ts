import { REVIEW_HERO } from "../../../src/lib/publishMarkdown.ts";

const HEAD = "11111111222233334444555566667777888899990000";
const OLD_HEAD = "aaaaaaaa111111112222222233333333444444444";
const NEW_HEAD = "cccccccc555555556666666677777777888888888";

const CLEAN_BODY = [
  REVIEW_HERO.lightLine,
  REVIEW_HERO.darkLine,
  "",
  "## Review summary",
  "",
  "The update keeps the webhook client bounded and adds an expiry boundary test. No findings remain in the five reviewed files.",
  "",
  "> [!NOTE]",
  "> Shadow mode stays on for this repository. Nothing posts until the operator opts in.",
  "",
  "| Area | What changed | Files |",
  "| :--- | :--- | ---: |",
  "| CI | Runs browser checks in two shards | 1 |",
  "| Tests | Covers token expiry and request timeouts | 3 |",
  "| API | Narrows the client boundary | 1 |",
  "",
  "<details open>",
  "<summary>File list and review scope</summary>",
  "",
  "- [x] `.github/workflows/web.yml`",
  "- [x] `internal/webhook/client.go`",
  "- [x] `internal/auth/token_cache_test.go`",
  "- [ ] `internal/auth/token_cache.go`",
  "",
  "  ```diff",
  "  diff --git a/internal/auth/token_cache.go b/internal/auth/token_cache.go",
  "  --- a/internal/auth/token_cache.go",
  "  +++ b/internal/auth/token_cache.go",
  "  @@ -42,3 +42,6 @@ func (c *Cache) Get(key string, now time.Time) (string, bool) {",
  "  \tentry, ok := c.entries[key]",
  "  \tif !ok {",
  "  \t\treturn \"\", false",
  "  \t}",
  "  +\tif entry.ExpiresAt.Before(now) {",
  "  +\t\treturn \"\", false",
  "  +\t}",
  "  ```",
  "",
  "</details>",
  "",
  "<details>",
  "<summary>Verification steps</summary>",
  "",
  "Check the empty page, page through each cursor once, and confirm the bounded client timeout still returns a structured error.",
  "",
  "</details>",
  "",
  "<!-- diffotter:run=run_fixture_clean:head=" + HEAD + " -->",
].join("\n");

const ACTIONABLE_BODY = [
  "## Findings",
  "",
  "- **Warning** `correctness` at `internal/auth/token_cache.go:47`: Cache entry stays readable at its exact expiry instant. See the [synthetic reference](https://example.com/synthetic-reference).",
  "  Suggested change:",
  "  ```diff",
  "  @@ -47,1 +47,2 @@",
  "  - if entry.ExpiresAt.Before(now) {",
  "  + if !entry.ExpiresAt.After(now) {",
  "  ```",
  "- **Note** `timeout`: Verify slow retries honor context deadlines.",
  "",
  "> [!WARNING]",
  "> One generated file was not analysed; this run cannot read as fully clean.",
  "",
  "<details>",
  "<summary>Reproduction notes</summary>",
  "",
  "1. Use a fixed clock at the expiry boundary.",
  "2. Compare `Before(now)` with `!After(now)`.",
  "",
  "3. Rerun the focused token cache tests.",
  "",
  "</details>",
  "",
  "<!-- diffotter:run=run_fixture_actionable:head=" + HEAD + " -->",
].join("\n");

const STALE_BODY = [
  "## Earlier commit review",
  "",
  "This preview was written for the previous head. Review the rendered findings and diff before writing a new preview for the current commit.",
  "",
  "- Head: `" + OLD_HEAD + "`",
  "- Current: `" + HEAD + "`",
  "",
  "<!-- diffotter:run=run_fixture_stale:head=" + OLD_HEAD + " -->",
].join("\n");

const LONG_SEGMENT = "very-long-directory-segment/";
const LONG_PATH = "src/" + LONG_SEGMENT.repeat(10) + "deeply-nested-file-with-a-long-name.ts";
const LONG_TOKEN = "token".repeat(90);
const LONG_URL = "https://example.com/reference/" + "path-segment/".repeat(18) + "end";
const LONG_BODY = [
  "## Long and pathological wrapping",
  "",
  `A long path: \`${LONG_PATH}\``,
  "",
  `A long token without spaces: ${LONG_TOKEN}`,
  "",
  `A long link: [${LONG_URL}](${LONG_URL})`,
  "",
  "| Field | Value | Count |",
  "| --- | --- | ---: |",
  `| Path | \`${LONG_PATH}\` | 1 |`,
  `| Token | ${LONG_TOKEN} | 2 |`,
  "",
  "- Nested list item with a long path `" + LONG_PATH + "`",
  "  - Nested child with an unbroken value " + LONG_TOKEN,
  "",
  "```diff",
  "diff --git a/" + LONG_PATH + " b/" + LONG_PATH,
  "--- a/" + LONG_PATH,
  "+++ b/" + LONG_PATH,
  "@@ -1,1 +1,1 @@",
  "- " + LONG_TOKEN,
  "+ " + LONG_TOKEN + "suffix",
  "```",
  "",
  "<!-- diffotter:run=run_fixture_long:head=" + HEAD + " -->",
].join("\n");

const HERO_EDGE_BODY = [
  "Exact generated pair below",
  "",
  REVIEW_HERO.lightLine,
  REVIEW_HERO.darkLine,
  "",
  "Single line fallback:",
  REVIEW_HERO.lightLine,
  "",
  "Reversed pair fallback:",
  REVIEW_HERO.darkLine,
  REVIEW_HERO.lightLine,
  "",
  "Unknown HTML fallback:",
  '<img src="https://example.invalid/static/review-hero-light.png#gh-light-mode-only" alt="untrusted" width="360">',
  '<script>alert("never")</script>',
  "",
  "<!-- diffotter:run=run_fixture_hero:head=" + HEAD + " -->",
].join("\n");

function intent(id, body, overrides = {}) {
  return {
    id,
    runId: "run_fixture",
    snapshotId: "snap_fixture",
    headSha: HEAD,
    mode: "preview",
    state: "previewed",
    summaryBody: body,
    inlineCount: 0,
    actor: "fixture-reviewer",
    verified: true,
    createdAt: "2026-12-26T00:00:00Z",
    updatedAt: "2026-12-26T00:00:00Z",
    ...overrides,
  };
}

function baseProps(overrides = {}) {
  return {
    previewOpen: true,
    onPreviewOpenChange: () => {},
    diffHead: HEAD,
    publishGloballyEnabled: false,
    repoPublishEnabled: false,
    autoPublishMode: undefined,
    canWriteChecks: false,
    canWritePRs: false,
    canPreviewPublish: true,
    previewPolicyJSON: "",
    onPreviewPolicyJSONChange: () => {},
    canReview: true,
    canOperate: true,
    previewLoading: false,
    publishingMode: null,
    publishIntents: [],
    copiedKey: null,
    onCopyText: () => {},
    onGeneratePreview: () => {},
    onPublishLive: () => {},
    previousHead: OLD_HEAD,
    latestHead: HEAD,
    snapshotComplete: true,
    activeRunState: "completed",
    runIncompleteReasons: [],
    snapshotIncompleteReasons: [],
    ...overrides,
  };
}

const FIXTURES = {
  clean: baseProps({
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: true,
    autoPublishMode: "off",
    publishIntents: [intent("pi_clean", CLEAN_BODY, { inlineCount: 0 })],
  }),
  actionable: baseProps({
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: false,
    publishIntents: [intent("pi_actionable", ACTIONABLE_BODY, { inlineCount: 1 })],
  }),
  incomplete: baseProps({
    canPreviewPublish: false,
    snapshotComplete: false,
    activeRunState: "incomplete",
    runIncompleteReasons: ["synthetic provider request timed out"],
    snapshotIncompleteReasons: ["synthetic patch unavailable for generated/openapi_bundle.json"],
    previousHead: undefined,
    latestHead: undefined,
  }),
  previous: baseProps({
    diffHead: "b2b2b2b211111111222222223333333344444444",
    previousHead: OLD_HEAD,
    latestHead: NEW_HEAD,
    publishGloballyEnabled: true,
    repoPublishEnabled: true,
    canWriteChecks: true,
    canWritePRs: true,
    publishIntents: [
      intent("pi_previous", STALE_BODY, {
        headSha: OLD_HEAD,
        state: "unknown",
        lastError: "Synthetic outcome remains unknown until the marker is reconciled.",
      }),
    ],
  }),
  long: baseProps({
    publishIntents: [intent("pi_long", LONG_BODY)],
  }),
  "hero-edge": baseProps({
    publishIntents: [intent("pi_hero_edge", HERO_EDGE_BODY)],
  }),
};

export function fixtureFor(name) {
  return FIXTURES[name] ?? FIXTURES.clean;
}

export const FIXTURE_NAMES = Object.keys(FIXTURES);
