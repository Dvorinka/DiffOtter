# Contribution and release plan

## Open-source policy

DiffOtter is published under the [Apache License 2.0](LICENSE). By submitting a contribution you agree that it is licensed under the same license (inbound = outbound), unless you state otherwise in writing. Original application code, CLI, adapters, and deployment artifacts will use the same license. Review dependency and data licenses independently. Preserve third-party license notices, and record upstream URL, exact commit, paths, local modifications, and attribution for any imported code. The reuse decision and evidence live in the [competitive research](docs/COMPETITORS.md).

Publish the same core review engine, browser workflow, GitHub adapter, CLI, rule system, and self-hosted deployment used by the project. DiffOtter is permanently 100% free and open source under Apache-2.0 - no paid hosted service, no paid or enterprise tier, and no paid API requirements. Keep model usage visible and support a user-selected local or self-hosted open-weight provider (e.g., Ollama, vLLM, llama.cpp). Usage telemetry is not enabled by default.

## Maintainer workflow

1. Open a focused issue with user impact, acceptance criteria, scope, and implementation dependencies. Put architectural decisions with lasting impact in the project documentation.
2. Keep changesets scoped. Include the exact tested outcome, any operational or data migration impact, and rollback or recovery where applicable. Keep user docs and CLI examples aligned with supported features.
3. Review access controls, disk and network behavior, output compatibility, and data retention when a PR touches them. Accept only fixtures with verified provenance or original synthetic inputs.
4. Maintain a private vulnerability reporting channel and a public supported-version policy. Handle suspected leaks or unsafe defaults on a dedicated security release path.
5. Link bugs and feature proposals to a milestone. Keep roadmap decisions, compatibility notes, and release criteria public.

## Development and verification

Read [the project map](docs/PROJECT_MAP.md) to find the runtime path and its tests. For milestone work, use [the remaining queue](docs/ROADMAP.md#remaining-execution-order), then the selected item's [completion brief](docs/COMPLETION.md). Record results and the next ready ID in [the handoff](docs/HANDOFF.md).

```sh
mkdir -p "$HOME/.cache/gotmp"
just check
# For DB changes, export DIFFOTTER_TEST_DSN for an isolated cluster first:
just test-db
# For API/web changes (CI uses Node 22 and pnpm 10):
pnpm --dir web install --frozen-lockfile
just web-gen
just web-lint
just build-all
diff -qr web/dist internal/webui/dist
```

Local `just check` runs Go formatting, vet, lint, tests and build. [GitHub CI](.github/workflows/ci.yml) runs the race suite against PostgreSQL 17, a vulnerability scan, and web schema/typecheck/lint/build checks. Use `just test-race` with an explicit scratch DSN for the full DB-backed race suite. `just build-all` regenerates the tracked embedded assets; inspect generated changes and do not overwrite someone else's work. Browser scripts use `agent-browser`, an available browser and the freshly built binary. Run `just qa-browser` and `just qa-local` in an isolated checkout if existing screenshots or browser sessions must be preserved. Use `just sbom` and `just backup-drill` for release/operations work. See [DB preparation and focused tests](docs/OPERATIONS.md#integration-tests).

| Change | Evidence to collect |
| --- | --- |
| Local CLI or Git capture | Focused package tests, selector/exit behavior and a source-built command smoke |
| Finding schema, provider or policy | Validated JSON/renderer fixtures, evidence-loss and failure cases, repeatable offline run |
| GitHub lifecycle, worker or SQL | Local signed replay, loopback GitHub/provider fakes, disposable DB migration and uncached integration results including skipped cases |
| Browser or API when available | Authenticated and unauthorized fixtures, exact evidence on the reviewed SHA, keyboard and small/large viewport flows |
| Deployment or release | Versioned built artifacts, fresh install/upgrade, restoration, scoped provider tests and rollback evidence |

Keep live-provider probes restricted to local or self-hosted open-weight endpoints (never paid APIs). Update the CLI or operations reference with changed commands, the architecture with changed contracts, and the roadmap with measured gate evidence. Use the existing publication authorization and attribution conventions for external PRs and releases.

## Release distribution

- Only stable tags matching `vX.Y.Z` (no leading zeros or suffix) publish. Releases sign the stable tag itself with `git tag -s`; there is no separate signing tag. `latest` moves only to the highest stable tag, so a patch to an older line does not take it over. Each release (current `v3.2.0`, prior `v3.1.0` / `v3.0.0` / `v2.0.0`, and historical `v1.0.0`) includes five platform archives (Linux/macOS amd64 and arm64, Windows amd64), `SHA256SUMS`, CycloneDX SBOM and build provenance. GHCR has Linux amd64/arm64 images. The historical `v1.0.0-signed` sibling predates the stable tag policy; the signed `v3.2.0` tag is the current stable release channel and can be verified with `git verify-tag v3.2.0` ([R10-04](docs/COMPLETION.md#r10-04-release-channel-correctness)).
- For a downloaded archive, place the matching `SHA256SUMS` from the same release beside it. On Linux run `sha256sum --ignore-missing --check SHA256SUMS` and verify that the intended archive was checked. Verify its provenance with `gh attestation verify <archive> --repo Dvorinka/DiffOtter --signer-workflow Dvorinka/DiffOtter/.github/workflows/release.yml`. Inspect and pin the published OCI manifest digest separately; archive attestations do not cover the image. Verify a signed release tag against a trusted maintainer key with `git verify-tag <tag>` when the tag is signed.
- Before authorized publication, validate migration and rollback, generated contracts, build inputs and licenses. Smoke the actual release outputs (`version --format json`, no-provider review, read-only startup), not just the source build. Record tested platform, commit, image digest, artifacts, verification outcomes and unsupported platforms. Do not change existing release tags to correct a default-channel problem.
- Use semantic versioning for the stable API and machine-readable outputs. Record deprecations and support in release notes. Long-running model evals remain opt-in with explicit compute/token limits and free, local or self-hosted open-weight endpoints only.

The [roadmap](docs/ROADMAP.md) sets the gates before a new platform, artifact, or shared operational commitment is supported.
