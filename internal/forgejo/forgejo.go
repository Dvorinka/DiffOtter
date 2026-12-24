// Package forgejo implements the Forgejo shadow adapter for DiffOtter behind
// the internal/forge boundary. It verifies Forgejo webhook deliveries with
// HMAC-SHA256 signatures (X-Forgejo-Signature, with X-Gitea-Signature and
// X-Hub-Signature-256 compatibility), parses pull request events, and fetches
// pull request state and diffs from the Forgejo API (self-managed instances,
// API path /api/v1). Publishing stays gated off through the shared publish
// coordinator; this adapter is read-only in shadow mode.
//
// Forgejo documentation:
//   - Webhooks: https://forgejo.org/docs/latest/user/webhooks/
//   - API usage: https://forgejo.org/docs/latest/user/api/usage/
//   - API reference: https://forgejo.org/docs/latest/developer/api/
package forgejo

import "github.com/Dvorinka/DiffOtter/internal/forge"

// Forge is the forge identifier for Forgejo records.
const Forge = forge.Forgejo

// APIVersion is the Forgejo API version this adapter targets (v1, inherited
// from the Gitea API).
const APIVersion = "v1"

// DefaultAPIPath is the URL path prefix for the Forgejo API on a self-managed
// instance. Forgejo has no shared cloud endpoint; the operator always
// configures the scheme and host via DIFFOTTER_FORGEJO_API_URL.
const DefaultAPIPath = "/api/v1"
