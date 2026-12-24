// Package bitbucket implements the Bitbucket Cloud shadow adapter for
// DiffOtter behind the internal/forge boundary. It verifies Bitbucket Cloud
// webhook deliveries with HMAC-SHA256 signatures (X-Hub-Signature,
// "sha256="-prefixed hex digest), parses pull request events (X-Event-Key
// header, pullrequest:* event keys), and fetches pull request state and diffs
// from the Bitbucket Cloud REST API v2 (https://api.bitbucket.org/2.0).
// Bitbucket Data Center is out of scope. Publishing stays gated off through
// the shared publish coordinator; this adapter is read-only in shadow mode.
//
// Bitbucket Cloud documentation:
//   - Webhook event payloads: https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/
//   - Manage webhooks: https://support.atlassian.com/bitbucket-cloud/docs/manage-webhooks/
//   - REST API v2 pull requests: https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/
//   - REST API v2 root: https://developer.atlassian.com/cloud/bitbucket/rest/
package bitbucket

import "github.com/Dvorinka/DiffOtter/internal/forge"

// Forge is the forge identifier for Bitbucket Cloud records.
const Forge = forge.Bitbucket

// DefaultAPIBaseURL is the Bitbucket Cloud REST API v2 base.
const DefaultAPIBaseURL = "https://api.bitbucket.org/2.0"

// APIVersion is the Bitbucket Cloud REST API version this adapter targets.
const APIVersion = "2.0"
