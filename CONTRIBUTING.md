# Contribution and release plan

## Open-source policy

DiffOtter is published under the [Apache License 2.0](LICENSE). Original application code, CLI, adapters, and deployment artifacts will use the same license. Review dependency and data licenses independently. Preserve third-party license notices, and record upstream URL, exact commit, paths, local modifications, and attribution for any imported code. The reuse decision and evidence live in the [competitive research](docs/COMPETITORS.md).

Publish the same core review engine, browser workflow, GitHub adapter, CLI, rule system, and self-hosted deployment used by the project. DiffOtter is permanently 100% free and open source under Apache-2.0 - no paid hosted service, no paid or enterprise tier, and no paid API requirements. Keep model usage visible and support a user-selected local or self-hosted open-weight provider (e.g., Ollama, vLLM, llama.cpp). Usage telemetry is not enabled by default.

## Maintainer workflow

1. Open a focused issue with user impact, acceptance criteria, scope, and implementation dependencies. Put architectural decisions with lasting impact in the project documentation.
2. Keep changesets scoped. Include the exact tested outcome, any operational or data migration impact, and rollback or recovery where applicable. Keep user docs and CLI examples aligned with supported features.
3. Review access controls, disk and network behavior, output compatibility, and data retention when a PR touches them. Accept only fixtures with verified provenance or original synthetic inputs.
4. Maintain a private vulnerability reporting channel and a public supported-version policy. Handle suspected leaks or unsafe defaults on a dedicated security release path.
5. Link bugs and feature proposals to a milestone. Keep roadmap decisions, compatibility notes, and release criteria public.

## Development and verification

Read [the project map](docs/PROJECT_MAP.md) to find the runtime path and its tests. For milestone work, use [the roadmap](docs/ROADMAP.md) and record resumption state in [the handoff](docs/HANDOFF.md).

```sh
just check
go test ./... -count=1
just test-race
```

Local `just check` runs the formatting gate, vet, lint, tests and build. [GitHub CI](.github/workflows/ci.yml) runs a separate race suite against `postgres:17-alpine`, a vulnerability scan, and web schema/typecheck/lint/build checks. Browser and operational verification use `web/scripts/qa_browser.sh`, `web/scripts/qa_local_mode.sh`, `just sbom`, and `scripts/backup_restore_drill.sh`. [DB preparation and focused tests](docs/OPERATIONS.md#integration-tests)

| Change | Evidence to collect |
| --- | --- |
| Local CLI or Git capture | Focused package tests, selector/exit behavior and a source-built command smoke |
| Finding schema, provider or policy | Validated JSON/renderer fixtures, evidence-loss and failure cases, repeatable offline run |
| GitHub lifecycle, worker or SQL | Local signed replay, loopback GitHub/provider fakes, disposable DB migration and uncached integration results including skipped cases |
| Browser or API when available | Authenticated and unauthorized fixtures, exact evidence on the reviewed SHA, keyboard and small/large viewport flows |
| Deployment or release | Versioned built artifacts, fresh install/upgrade, restoration, scoped provider tests and rollback evidence |

Keep live-provider probes restricted to local or self-hosted open-weight endpoints (never paid APIs). Update the CLI or operations reference with changed commands, the architecture with changed contracts, and the roadmap with measured gate evidence. Use the existing publication authorization and attribution conventions for external PRs and releases.

## Planned release distribution

- Validate examples, migration direction, OpenAPI/CLI schema compatibility, dependency provenance, and license notices before release. Put long-running model evals in an opt-in or scheduled workflow with explicit compute/token limits and local/self-hosted open-weight endpoints (never paid runs).
- Publish checksums, signed manifests, an SBOM, Go CLI binaries, and pinned OCI images with Compose examples when the corresponding artifacts exist. Test installs from release outputs, including no-provider and read-only setups.
- Use semantic versioning for the stable API and machine-readable outputs. Record support and deprecation windows in release notes. Document tested rollback and restore for releases with data changes.

The [roadmap](docs/ROADMAP.md) sets the gates before a new platform, artifact, or shared operational commitment is supported.
