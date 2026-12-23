# DiffOtter implementation handoff

This is the checkout's continuation checkpoint. The [roadmap](ROADMAP.md) owns milestone state and work order. The [project map](PROJECT_MAP.md) owns code navigation. Read [AGENTS.md](../AGENTS.md) before resuming.

## Current state

- **Resume here:** [R10-04](COMPLETION.md#r10-04-release-channel-correctness), first step `scripts/release_tag.sh`. Then follow the [queue](ROADMAP.md#remaining-execution-order) in order using the [working contract](COMPLETION.md#working-contract). Do not wait for live credentials to do local work.
- **Known defects, none fixed yet:** five are [reproduced with tests](REPRODUCTIONS.md) in the shipped v1.0.0 code. A stale worker can finish another worker's claim; crashing deliveries never reach `dead`; a GitHub outage and an early pull request event are recorded as done without a review; a review marker past the first 100 reviews causes a duplicate post. The last one is unreachable while publishing is off. Reading the code also shows a swallowed database error and no retry delay ([R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership), [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes)).
- **Reviewed baseline (2026-12-23):** clean `main` at `9b57474`, aligned with local `origin/main`. Both release tags peel to `aa37043`; `3855c17` is the `v1.0.0` tag object, not the application commit. Only this handoff had changed since the release's source commit. [CI at the reviewed SHA](https://github.com/Dvorinka/DiffOtter/actions/runs/51192405198) was green.
- **Released, not promoted:** [v1.0.0](https://github.com/Dvorinka/DiffOtter/releases/tag/v1.0.0) and [v1.0.0-signed](https://github.com/Dvorinka/DiffOtter/releases/tag/v1.0.0-signed) both published five archives, a checksum file and SBOM. GitHub's latest release and GHCR `:latest` pointed at the signed-suffix build during this review. Pin the intended explicit release revision; do not use latest. Prior deployment evidence for `v1.0.0` is historical, not proof of an authorized fresh sandbox or a live soak.
- **Operate in shadow:** local/demo and single-operator use are ready to exercise. Team identity, queue ownership and durable publishing have open work. Keep Mira as the only publisher; do not enable writes, request broad App access, or use a paid service. Local AI, Proxmox and CLIProxy stay excluded unless the operator changes that direction.

### Current verification

| Check | Result |
| --- | --- |
| `just check`; `go test -race -count=1 -json ./...` with explicit disposable PostgreSQL 17 socket DSN | Pass: 13 tested packages, 645 passing test/subtest records, 0 test skips or failures. Three packages contain no tests. |
| OpenAPI TypeScript generation comparison, `just web-lint`, `pnpm --dir web run build`, `diff -qr web/dist internal/webui/dist`, `actionlint` | Pass; generated files and embedded assets match. Build used Node 26 and pnpm 12 locally; reviewed CI used Node 22 and pnpm 10. |
| `just build`; `just backup-drill` | Pass; restored row counts match for 13 tables, migration ledger has 10 rows, and no test/drill DBs remained in the disposable cluster. This is not a production restore test. |
| [Documented signed shadow replay](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model) | Pass after correcting the fixture to send installation before PR ingress. Fresh DB applied 10 then 0 migrations; responses were `202`, `202`, `200 duplicate`; two done deliveries, one installation, one snapshot with one pending run. Repeating the worker left counts unchanged. |
| Browser scripts from isolated copies using a source-built binary, synthetic demo and local Git fixture | Pass: readiness/CSP/exports, shadow buttons, delete confirmation guard, keyboard/DOM/reflow and recapture at 320/390/1280/1440 px. No console errors in script output. Multi-hunk collapse skipped on the single-hunk fixture; this is not a WCAG conformance audit or a team identity test. |
| Public release assets, tags and OCI metadata | Both Linux amd64 archives matched their published checksums and started the demo with matching CLI/API versions. The stable Linux amd64 archive's provenance verified against the release workflow. `git verify-tag v1.0.0-signed` passed with the locally trusted signer; `v1.0.0` is unsigned. GHCR `latest` matched `v1.0.0-signed` (`sha256:49c0c944f9b95d446ceb8bca038c6e75526fe51579ae4997f16ad19e15d076fa`), not `v1.0.0` (`sha256:46420cba992c96fe52530528f85a54de6d19c25e9e1b29aa9bdabdc10ccd9d82`). |
| `just vuln`, documented synthetic ledger smoke and `docker compose --profile shadow config -q` | Pass: no known vulnerabilities reported, one clean unpaired case, and Compose validation with synthetic settings. |
| Five defect reproductions in a scratch copy | All five fail as documented in [Reproductions](REPRODUCTIONS.md). The code is unchanged, so they still fail. |
| `docsync check` and repository Markdown link/anchor check | Pass. Exceptions in `.docsync.yml` are build arguments, generated local files and files the queue has yet to create. |
| Live GitHub App, deployed instance, other release platforms, OCI startup, model/Mira, physical device | Not re-verified in this review. See the roadmap for each gate and the historical evidence below. No live writes or account changes. |

## Operator actions

The [external gates](ROADMAP.md#external-gates) list what only the operator can provide. Nothing in rows 1 to 22 of the queue waits for them. Add newly discovered needs there, not here.

## Slice record template

Replace **Resume here**, then add one entry per finished slice, newest first:

```text
### <ID> <title> - <date>
Base SHA / result SHA or "uncommitted":
Changed:
Commands and results:
Skipped or not run, and why:
Remaining risk:
Next eligible ID:
```

## Historical evidence

The [release-day handoff at the reviewed baseline](https://github.com/Dvorinka/DiffOtter/blob/9b57474edc0532950cc9b3044239862d838dbf7f/docs/HANDOFF.md) preserves v0.7-v1.0 test logs, physical Android smoke, a previous hosted deployment readiness check and the original blockers. These are not current environment or pilot evidence. Do not reuse its old deployment or signing instructions.
