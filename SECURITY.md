# Security Policy

## Supported Versions

Security fixes are developed on `main` and released on the supported stable line. Use the explicit version or image digest, not the mutable `latest` aliases.

| Version | Supported |
| --- | --- |
| `main` (latest) | Yes |
| Latest stable release (`v1.0.0`) | Yes |
| Older releases and release-trial tags | No |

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
- **API authentication & redaction:** When `DIFFOTTER_API_TOKEN` is set, the API uses a shared instance-operator token except on `/v1/health`, `/v1/readyz`, and `/v1/meta`. It does not enforce per-user membership or authenticate individual audit authors. Do not share the token with independent reviewers or tenants until [team access](docs/COMPLETION.md#r05-06-team-access-and-actor-identity) is implemented. `GET /v1/deliveries` exposes redacted status, not raw webhook bodies.
- **Untrusted inputs:** Repository patches, webhook payloads, policy files, and model provider responses are treated as untrusted inputs. GitHub webhooks require HMAC signature verification before persistence. `review.RenderAgentPrompt` frames repository snippets as untrusted data.
- **Secrets & supply chain:** Do not commit credentials, tokens, private keys, or live webhook secrets. `.gitleaks.toml` configures secret scanning with narrow allowlists restricted to synthetic test fixtures. Generate a CycloneDX 1.5 dependency SBOM with `just sbom`.
- **Container & local serving:** Direct local mode binds to loopback by default. Compose publishes host ports; restrict them and keep the API/UI on a private operator network behind TLS. Expose only the signed webhook route as required for GitHub. See [Operations](docs/OPERATIONS.md).
