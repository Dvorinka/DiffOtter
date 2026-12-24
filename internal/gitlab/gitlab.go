// Package gitlab implements the GitLab shadow adapter for DiffOtter behind
// the internal/forge boundary. It verifies GitLab webhook deliveries with the
// X-Gitlab-Token secret header, parses merge request events, and fetches merge
// request state and diffs from the GitLab REST API (gitlab.com and
// self-managed instances). Publishing stays gated off through the shared
// publish coordinator; this adapter is read-only in shadow mode.
package gitlab

import "github.com/Dvorinka/DiffOtter/internal/forge"

// Forge is the forge identifier for GitLab records.
const Forge = forge.GitLab

// DefaultAPIBaseURL is the gitlab.com REST API base.
const DefaultAPIBaseURL = "https://gitlab.com/api/v4"

// APIVersion is the GitLab REST API version this adapter targets (v4).
const APIVersion = "v4"
