# Security Policy

## Supported Versions

DiffOtter is currently in pre-1.0 development on the `main` branch. Security fixes are applied to `main` and to the latest tagged pre-release.

| Version | Supported |
| --- | --- |
| `main` (latest) | Yes |
| Latest `v0.x` release | Yes |
| Older snapshots | No |

## Reporting a Vulnerability

Do not open a public GitHub issue for suspected security vulnerabilities, credential leaks, or unsafe defaults.

Report vulnerabilities privately through GitHub Security Advisories on this repository ("Report a vulnerability" in the Security tab). Include:

- A clear description of the impact and affected command, endpoint, or package.
- Minimal reproduction steps using synthetic inputs (no private source or live secrets).
- Any suggested fix or mitigation.

You should expect an initial acknowledgment within 3 business days, followed by triage and a coordinated fix or advisory timeline.

## Security Architecture and Boundaries

- **Offline by default:** Local commands (`diff`, `review`, `init`, `ui --local`, `ui --demo`) and the Patch Workbench (`POST /v1/review/patch`) perform zero outbound network egress unless a local/self-hosted OpenAI-compatible provider is explicitly configured (100% open source, never paid APIs required).
- **Shadow-mode safety:** GitHub publishing is disabled by default (`DIFFOTTER_PUBLISH_ENABLED=false` globally and `repositories.publish_enabled = false` per repository). The 4-gate publisher (`POST /v1/runs/{runId}/publish`) fails closed with `409` when shadow mode is active or publishing is not explicitly enabled with matching write scopes and a complete matched snapshot.
- **API authentication & redaction:** When `DIFFOTTER_API_TOKEN` is set, `/v1/*` routes (except `/v1/health` and `/v1/meta`) enforce constant-time bearer token verification. `GET /v1/deliveries` returns metadata and status only and never exposes raw webhook payload bodies.
- **Untrusted inputs:** Repository patches, webhook payloads, policy files, and model provider responses are treated as untrusted inputs. GitHub webhooks require HMAC signature verification before persistence. `review.RenderAgentPrompt` frames repository snippets as untrusted data.
- **Secrets & supply chain:** Do not commit credentials, tokens, private keys, or live webhook secrets. `.gitleaks.toml` configures secret scanning with narrow allowlists restricted to synthetic test fixtures. Generate a CycloneDX 1.5 dependency SBOM with `just sbom`.
- **Container & local serving:** The API and web UI bind to `127.0.0.1` by default when started for local use. Deploy behind TLS and explicit workspace authorization tokens when exposing to a network.
