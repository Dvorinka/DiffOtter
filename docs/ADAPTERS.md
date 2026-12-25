# Community adapter guide

This guide explains how to add a new forge adapter (GitHub, GitLab, Forgejo, Bitbucket Cloud and Azure DevOps are the existing examples) or a new review provider adapter to DiffOtter, what tests a contribution must include, and how the live verification gate works.

Read [AGENTS.md](../AGENTS.md), the [working contract](COMPLETION.md#working-contract) and the [project map](PROJECT_MAP.md) first. The compiled example referenced throughout this guide lives in [internal/exampleadapter](../internal/exampleadapter/exampleadapter.go).

## Scope and invariants

- **No runtime plugin loading.** DiffOtter has no plugin mechanism, no dynamic loading and no subprocess adapter host. Every adapter compiles into the single Go binary behind the forge/provider boundary. Adding an adapter means adding Go packages and wiring them in code, reviewed as an ordinary pull request.
- **No new runtime dependency and no paid services.** Adapters use the Go standard library and the modules already in [go.mod](../go.mod). DiffOtter itself remains 100% free and open source (Apache-2.0), self-hosted, local-first, with zero paid tiers and zero required cloud APIs. Adapters must not require a paid API or hosted lock-in service. Operators may explicitly configure their own credentials for local/self-hosted open-weight endpoints (Ollama, vLLM, llama.cpp), OpenRouter, or any OpenAI-compatible or Decisions-compatible endpoint; the optional supporting decision model is advisory only. Automated tests, CI and release checks use `httptest` loopback fakes and synthetic fixtures only, never live or paid APIs.
- **Shadow first.** A new forge adapter starts read-only: it verifies webhooks, plans deliveries and fetches state and patches. Publishing methods fail closed with `forge.ErrPublishDisabled` until an operator explicitly approves publishing through the existing gate and coordinator (R04-02a/R04-02b).
- **Fail closed.** Incomplete, collapsed, too-large or stale data is never treated as clean. Bounded failures surface as incomplete runs with reasons, not as empty results.
- **Untrusted input.** Webhook payloads, repository text, issue bodies and provider output are untrusted data, never instructions.

## Forge adapter contract

The boundary lives in [internal/forge](../internal/forge/forge.go). An adapter is a package under `internal/<forge>` that implements these interfaces.

### Required interface: `forge.Forge`

```go
type Forge interface {
    PlanDelivery(delivery *Delivery) (*Plan, error)
    FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*PullState, error)
    FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error)
    FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*IssueSummary, error)
    ReconcileCheckRun(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*PublishOutcome, error)
    ReconcilePullReview(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []PullReviewComment) (*PublishOutcome, error)
}
```

Add a compile-time assertion in the adapter package, the pattern every existing adapter uses:

```go
var _ forge.Forge = (*Client)(nil)
```

Semantics that the worker relies on:

- `PlanDelivery` is side-effect free. It validates the envelope (non-nil delivery, non-empty event, delivery ID and body), parses only the events the forge sends, and returns a `forge.Plan` built with the shared helpers (`forge.PlanPullRequest`, `forge.PlanInstallation`, `forge.PlanInstallationRepositories`, `forge.PlanRepository`, `forge.PlanIssueComment`) so every adapter agrees on the lifecycle. Malformed payloads return `forge.ErrInvalidEventPayload`; unsupported event names return an `ActionIgnore` plan with an explicit reason.
- `FetchPull` returns the exact current state including `HeadSHA`, `BaseSHA`, `State` and `Draft`.
- `FetchPullPatch` returns the complete unified diff for the exact `expectedBase`/`expectedHead` pair. It must paginate until the diff is complete, enforce a hard byte cap (`forge.ErrPatchTooLarge`), treat collapsed, truncated or empty-with-files diffs as incomplete rather than clean, and re-fetch the pull request after fetching to fail closed with `forge.ErrPullChanged` when the base, head, state or draft flag moved.
- `FetchIssue` returns bounded same-repo issue context only.
- `ReconcileCheckRun` and `ReconcilePullReview` fail closed with `forge.ErrPublishDisabled` in shadow mode. When publishing is ever approved, they must embed the idempotent `forge.PublishMarker(runID, headSHA)` and reconcile paginated markers so a retry never duplicates an external object, and distinguish `forge.ErrWriteOutcomeUnknown` (the write may have happened) from a definite failure.

### Optional capability: `forge.FileFetcher`

[internal/forge/file.go](../internal/forge/file.go) defines the bounded read-only file fetch used for opt-in cross-repository context (R11-08):

```go
type FileFetcher interface {
    FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*FileContent, error)
}
```

Implement it with GET requests only. Validate every path with `forge.ValidateFilePath` before building any request (it refuses absolute paths, `..`/`.`/empty segments, backslashes, control characters and globs), escape segments with `forge.EscapePathSegments`, and enforce the caller's byte cap with `forge.ErrFileTooLarge`. Never truncate content into context; the caller records the skip. Query the capability with `forge.AsFileFetcher`.

### Shared types and errors

Reuse the shared types instead of redefining them: `Delivery`, `Repository`, `PullRequest`, `PullRequestEvent`, `InstallationEvent`, `InstallationRepositoriesEvent`, `RepositoryEvent`, `IssueCommentEvent`, `Plan`, `Action` constants, `PullState`, `IssueSummary`, `PublishGate`, `PullReviewComment`, `PublishOutcome`, `StatusError`, and the shared errors (`ErrPatchTooLarge`, `ErrPatchUnavailable`, `ErrPullChanged`, `ErrUnexpectedStatus`, `ErrMalformedResponse`, `ErrInvalidEventPayload`, `ErrPublishDisabled`, `ErrMissingWritePermission`, `ErrHeadSuperseded`, `ErrWriteOutcomeUnknown`). Existing adapters alias them in a [forge.go](../internal/forgejo/forge.go) file so callers use one set of types. Add a forge identifier constant next to `forge.GitHub`, `forge.GitLab`, `forge.Forgejo`, `forge.Bitbucket` and `forge.AzureDevOps`.

### Conventional package layout

Follow the layout the existing adapters use so reviewers can navigate by habit:

| File (Forgejo shown as the concrete example) | Contents |
| --- | --- |
| [webhook.go](../internal/forgejo/webhook.go) | Signature or token verification (constant-time), header parsing, body size cap, JSON object check |
| [handler.go](../internal/forgejo/handler.go) | The `POST /v1/hooks/<forge>` HTTP handler: verify, bound, record, return 202 |
| [event.go](../internal/forgejo/event.go) | Payload parsing into the shared event types |
| [plan.go](../internal/forgejo/plan.go) | `PlanDelivery` classification |
| [client.go](../internal/forgejo/client.go) | Bounded REST client: pagination, retries, size caps, stale-head re-check, plus the `forge.Forge` methods and the compile-time assertion |
| [file.go](../internal/forgejo/file.go) | Optional `FileFetcher` implementation |
| [forge.go](../internal/forgejo/forge.go) | Type aliases and shared error re-exports |

### Wiring checklist

A forge adapter is not active until all of these are done in the same pull request:

1. Forge identifier constant in [internal/forge](../internal/forge/forge.go) and [internal/store/model.go](../internal/store/model.go) (`store.ForgeXxx`).
2. Webhook route mounted in [internal/cli/webhook.go](../internal/cli/webhook.go) `webhook serve`, with the startup secret check accepting the new `DIFFOTTER_<FORGE>_WEBHOOK_SECRET`.
3. Configuration fields in [internal/configstore](../internal/configstore/configstore.go): webhook secret, API base URL and token, with environment variable precedence (`DIFFOTTER_<FORGE>_WEBHOOK_SECRET`, `DIFFOTTER_<FORGE>_API_URL`, `DIFFOTTER_<FORGE>_TOKEN`), URL validation (HTTPS except loopback; reject link-local, cloud metadata, unspecified and multicast addresses), redaction in status output, and `.env.example` documentation.
4. Worker registration in [internal/cli/worker.go](../internal/cli/worker.go): client construction from config, the `forges` map entry keyed by the forge identifier, the `planDelivery` fallback, auto-registration of repositories and installations from verified webhooks, and scope or permission acceptance in `missingRequiredPermission` and `fetchLinkedIssues`.
5. File store acceptance of the forge's event keys in [internal/github/store.go](../internal/github/store.go) if file-mode deliveries use them.
6. Store queries are forge-scoped through `store.WithForge`; the `forge` column and its composite uniqueness rules already exist (migration [0015_forge_columns.sql](../internal/store/migrations/0015_forge_columns.sql)), so a new adapter normally needs no migration. If one is unavoidable, follow the migration conventions in [internal/store/migrations](../internal/store/migrations/embed.go).
7. Documentation: [PROJECT_MAP.md](PROJECT_MAP.md), [ARCHITECTURE.md](ARCHITECTURE.md), [OPERATIONS.md](OPERATIONS.md), [CLI.md](CLI.md) where flags change, [CHANGELOG.md](../CHANGELOG.md), [ROADMAP.md](ROADMAP.md) and [HANDOFF.md](HANDOFF.md).

The example package [internal/exampleadapter](../internal/exampleadapter/exampleadapter.go) deliberately skips all wiring: it is not in the worker `forges` map, has no route and no configuration keys.

## Provider adapter contract

The provider boundary lives in [internal/engine](../internal/engine/run.go) and [provider.go](../internal/engine/provider.go):

```go
type Provider interface {
    ID() string
    Review(ctx context.Context, req Request) (Response, error)
}
```

- `ID()` names the provider route for usage records and logs. It must never include credentials, tokens or secrets.
- `Review` receives a bounded `engine.Request` (snapshot ref, patch capped at `engine.MaxProviderPatchBytes` = 128 KiB, optional linked-issue and related-repository context) and returns an `engine.Response` (findings as `engine.Candidate` values, optional incomplete reasons, and a `review.Usage` record).
- Every candidate must anchor to exact repository-relative paths and 1-based old/new-side line ranges visible in the patch. The engine re-validates and anchors candidates; a provider must not guess anchors, and unanchored output is dropped with a visible reason rather than silently accepted.
- Report usage honestly: when the endpoint omits usage, return `UsageKnown: false` with an `UnknownReason`. Unknown usage is never counted as zero in exports.
- Treat all patch, issue and related-context content as untrusted data. Prompts must wrap such content in explicit delimiters labeled untrusted, the way `buildProviderPrompt` does.
- Bound everything: request size, response size (the reference client caps at 2 MiB), finding count (`engine.MaxProviderFindings` = 50), timeout (default 60 s), and retries (transient 429/502/503/504 only, bounded attempts with backoff, redirects never followed).
- Endpoint validation follows `NewOpenAICompatible`: HTTPS, or plain HTTP only on loopback (or explicitly opted-in private IP literals); never follow redirects; never put credentials in the URL.
- Credential isolation follows `BuildProviderChain`: an API key is never sent to an endpoint with a different scheme or host, and fallback chains require a separate key per host.
- Providers are configured explicitly by the operator (`DIFFOTTER_PROVIDER_URL`, `DIFFOTTER_PROVIDER_MODEL`, `DIFFOTTER_PROVIDER_API_KEY` and the fallback variants). A provider adapter adds no implicit egress; source leaves the machine only under explicit operator configuration. The endpoint may be a local/self-hosted open-weight server (Ollama, vLLM, llama.cpp), a self-hosted proxy, OpenRouter, or any operator-chosen OpenAI-compatible endpoint; operator credentials are never sent to a different scheme://host, including fallback endpoints.

### Optional supporting decision model boundary

The supporting decision model is a separate optional advisory boundary in [internal/engine/support.go](../internal/engine/support.go) and [internal/jev](../internal/jev/client.go). It implements `engine.SupportVerifier` (`ID()` plus `Verify(ctx, SupportRequest)`) and receives only bounded active findings with visible diff excerpts (max 24 findings, batches of 6, path <=256 B, category <=128 B, message <=500 B, snippet <=1200 B, control characters stripped and prompt markers defused). The engine runs it after deterministic analysis and suppressions, includes its identity in the derived Run ID only when configured, and never lets it delete findings, change severity, change the verdict, or fail the run; outages become visible `unavailable` support entries. OpenRouter endpoints default to strict ZDR routing (`provider.only = ["typesafe/zdr"]`, `data_collection = "deny"`, `zdr = true`, `allow_fallbacks = false`), a configured provider allowlist fails closed with zero HTTP requests when TypeSafe is omitted, redirects are refused, responses are capped at 1 MiB, refusals are never cached, and errors are categorical and redacted. Any new client must keep these advisory, bounded and fail-closed properties.

The synthetic example in [internal/exampleadapter/provider.go](../internal/exampleadapter/provider.go) implements this interface with a deterministic local rule and a compile-time assertion `var _ engine.Provider = (*Provider)(nil)`, with no network calls.

## Required tests

Every adapter pull request must include tests that prove the following, using loopback HTTP fakes (`httptest`) and synthetic fixtures only. No test may call a live forge or provider.

**Forge adapters:**

1. Webhook verification: correct signature or token accepted; wrong, missing, malformed and replayed values rejected; the comparison is constant-time (standard library [crypto/subtle](https://pkg.go.dev/crypto/subtle)); error messages never echo the secret or the body.
2. Body caps: a payload over the configured limit is refused before parsing; non-JSON and non-object bodies are refused.
3. Event parsing: recorded synthetic payloads for every supported event, including nested or renamed fields; a fuzz test for the parser where the existing adapters have one.
4. Planning: each lifecycle action maps to the expected `forge.Action` (review, command, ignore, reconcile, cancel), including draft, closed and bot-sent cases.
5. Client pagination: multi-page file or diff listings following the forge's pagination links, with a bound on page count, and links that escape the configured API base refused.
6. Exact base/head: the fetched patch belongs to the requested pair; a head that moved during fetch fails closed with `forge.ErrPullChanged`.
7. Collapse and size caps: collapsed, truncated, too-large or empty-with-files diffs are treated as incomplete, never clean; the hard byte cap returns `forge.ErrPatchTooLarge`.
8. Retries: transient statuses (429/502/503/504, and 403 with `Retry-After` where the forge uses it) retry a bounded number of times; permanent statuses do not.
9. Path traversal refusal: `FetchFile` rejects absolute paths, `..` segments, backslashes and globs with zero HTTP requests issued.
10. Worker integration (Postgres-backed, disposable database): duplicate delivery reuses the original identity, outage recovery completes exactly one snapshot and run, stale head is skipped, removed or suspended access cancels pending work, inactive repository defers.
11. Publishing stays disabled: `ReconcileCheckRun` and `ReconcilePullReview` return `forge.ErrPublishDisabled` even when a gate claims to be enabled, unless the slice explicitly implements gated publishing behind the R04-02a coordinator.

**Provider adapters:**

1. Request bounds: oversized patches are refused before any request; context cancellation aborts promptly.
2. Response bounds: oversized, malformed, non-JSON and fence-wrapped responses are handled explicitly; missing findings are an error, not an empty clean result.
3. Anchoring: candidates anchor to visible lines; the engine validation path rejects out-of-range anchors.
4. Retries and outage: transient statuses retry within bounds; a total outage surfaces as a failed or incomplete run with reasons, never a clean verdict.
5. Usage honesty: omitted usage records as unknown with a reason; known usage records exact counts.
6. Redaction: logs and errors never contain the API key, and a key is never sent to a different host.

[internal/exampleadapter](../internal/exampleadapter/exampleadapter_test.go) shows the unit-test shape for items 1, 3, 5, 6, 9 and 11 in miniature; the per-adapter test files listed in [PROJECT_MAP.md](PROJECT_MAP.md) show the full loopback and worker integration patterns.

## Redaction and logging rules

- Never log secrets, tokens, webhook secrets, API keys, App private keys, DSNs with passwords, raw webhook bodies, raw source code or provider request and response bodies.
- Configuration returned over the API or UI masks secrets with the `configstore.RedactedPlaceholder` (`"***"`); DSNs are masked with `configstore.RedactDSN`. New configuration fields must be included in both.
- Errors are bounded and specific: return a status code or a shared sentinel error, not an upstream response body. `forge.StatusError` preserves the HTTP status while matching `forge.ErrUnexpectedStatus`.
- Request logging records method, path, status, bytes and duration only, never query strings, headers or bodies.
- Usage and cost exports record provider labels and token counts, never prompts or completions.
- Fixtures and test payloads are synthetic. Never commit real payloads, real repository content, tokens or customer data, and never paste them into issues or pull requests.

## Fixtures, provenance and documentation links

- Before coding against an external API, read its current official documentation and link the exact page in the adapter code or in this guide's table below. Record the tested API version (for example the GitHub `2022-11-28` version header).
- Fixtures are synthetic payloads you construct yourself, shaped after the documented schema. Record where each shape came from in the test file header.
- Existing reference links: GitHub [webhook events](https://docs.github.com/en/webhooks/webhook-events-and-payloads) and [REST API](https://docs.github.com/en/rest); GitLab [webhooks](https://docs.gitlab.com/ee/user/project/integrations/webhooks.html) and [API](https://docs.gitlab.com/ee/api/api_resources.html); Forgejo [webhooks](https://forgejo.org/docs/latest/user/webhooks/) and [API](https://forgejo.org/docs/latest/user/api/usage/); Bitbucket Cloud [event payloads](https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/) and [pull request API](https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/); Azure DevOps [service hook events](https://learn.microsoft.com/azure/devops/service-hooks/events) and [pull request API](https://learn.microsoft.com/rest/api/azure/devops/git/pull-requests) (tested API version 7.1, fixture-only).

## Live verification gate

A forge or provider is called **supported** only after a live run on an approved account. Until then, every document, readme line and release note must say **"source complete, not live-verified"** (or an equivalent explicit statement). Fixture evidence, loopback tests and elapsed calendar time never close a live gate.

To request live verification:

1. Finish the source slice with all required tests green and the wording above in place.
2. Ask the operator through the project's issue tracker or the contact channels in [CONTRIBUTING.md](../CONTRIBUTING.md) to provide a free test account or sandbox for the forge, or an approved self-hosted endpoint for a provider. Live account changes, external publication and private-source runs always need explicit operator authorization; an agent never creates accounts, requests broad App access or enables writes on its own.
3. The operator records the live run evidence in [HANDOFF.md](HANDOFF.md) and moves the corresponding row in the [external gates](ROADMAP.md#external-gates) table. Only then may the wording change to supported.

## Contributing an example

Small, fully synthetic examples that compile in CI are welcome and need no live access:

1. Create a package under `internal/` (for example `internal/<name>adapter`) that implements `forge.Forge`, optionally `forge.FileFetcher`, or `engine.Provider`, with compile-time assertions.
2. Keep it illustrative and minimal: in-memory or loopback fixtures, no external calls, no credentials, no runtime registration, no plugin loading, no new dependencies.
3. Add unit tests and at least one runnable example test; `go test ./...` in CI compiles and runs them.
4. Reference it from this guide and [PROJECT_MAP.md](PROJECT_MAP.md).

[internal/exampleadapter](../internal/exampleadapter/exampleadapter.go) is the reference example: a synthetic forge adapter with planning, size caps, stale-head refusal, traversal refusal and disabled publishing, plus a synthetic provider with an anchored finding and honest unknown usage.

## Pull request checklist

Run from the repository root before opening the pull request:

```sh
gofmt -l cmd internal            # must print nothing
go vet ./...                     # must pass
go test ./...                    # all packages, including the new adapter
go build ./...                   # single binary still builds
just check                       # gofmt, vet, golangci-lint, all tests, build
just test-db                     # disposable Postgres suites, if store or worker code changed
docsync check                    # 0 findings
actionlint                       # workflow changes only
git diff --stat                  # review the final diff scope
```

Then confirm in the pull request description:

- [ ] The adapter compiles into the single binary behind the forge/provider boundary; no runtime plugin loading and no new runtime dependency or paid service was added.
- [ ] All required tests from the section above are present and pass with loopback fakes and synthetic fixtures only.
- [ ] Redaction rules are followed: no secrets, tokens, raw source or bodies in logs, errors, fixtures or exports; new config fields are redacted.
- [ ] Official documentation pages are linked and the tested API version is recorded.
- [ ] The wording is "source complete, not live-verified"; no live gate is claimed.
- [ ] Publishing fails closed (`forge.ErrPublishDisabled`) unless this pull request explicitly implements gated publishing behind the existing coordinator.
- [ ] PROJECT_MAP, ARCHITECTURE, OPERATIONS, CLI (if flags changed), CHANGELOG, ROADMAP and HANDOFF are updated; `docsync check` reports 0 findings.
