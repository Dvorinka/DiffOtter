# Contribution and release plan

## Open-source policy

DiffOtter is published under the [Apache License 2.0](LICENSE). Original application code, CLI, adapters, and deployment artifacts will use the same license. Review dependency and data licenses independently. Preserve third-party license notices, and record upstream URL, exact commit, paths, local modifications, and attribution for any imported code. The reuse decision and evidence live in the [competitive research](docs/COMPETITORS.md).

Publish the same core review engine, browser workflow, GitHub adapter, CLI, rule system, and self-hosted deployment used by the project. If managed hosting is offered, charge for the hosted service and support. Track operating costs and support load before setting prices or promising service levels. Keep model usage visible and support a user-selected provider. Usage telemetry should be opt-in and separate from review execution.

## Maintainer workflow

1. Open a focused issue with user impact, acceptance criteria, scope, and implementation dependencies. Put architectural decisions with lasting impact in the project documentation.
2. Keep changesets scoped. Include the exact tested outcome, any operational or data migration impact, and rollback or recovery where applicable. Keep user docs and CLI examples aligned with supported features.
3. Review access controls, disk and network behavior, output compatibility, and data retention when a PR touches them. Accept only fixtures with verified provenance or original synthetic inputs.
4. Maintain a private vulnerability reporting channel and a public supported-version policy. Handle suspected leaks or unsafe defaults on a dedicated security release path.
5. Link bugs and feature proposals to a milestone. Keep roadmap decisions, compatibility notes, and release criteria public.

## Planned CI and distribution

- Start with Go tests and vet, frontend typecheck and production build when the frontend lands, and browser tests around critical review flows. Use fixture-based integration tests for GitHub lifecycle, DB migrations and worker recovery. Require deterministic tests before live model probes.
- Validate examples, migration direction, OpenAPI/CLI schema compatibility, dependency provenance, and license notices before release. Put long-running model evals in an opt-in or scheduled workflow with a clear spend cap and independent credentials.
- Publish checksums, signed manifests, an SBOM, Go CLI binaries, and pinned OCI images with Compose examples when the corresponding artifacts exist. Test installs from release outputs, including no-provider and read-only setups.
- Use semantic versioning for the stable API and machine-readable outputs. Record support and deprecation windows in release notes. Document tested rollback and restore for releases with data changes.

The [roadmap](docs/ROADMAP.md) sets the gates before a new platform, artifact, or shared operational commitment is supported.
