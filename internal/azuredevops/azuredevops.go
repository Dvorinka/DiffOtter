// Package azuredevops implements the Azure DevOps Repositories shadow adapter
// for DiffOtter behind the internal/forge boundary. It verifies Azure DevOps
// service hook webhook deliveries with constant-time Basic authentication
// and/or HMAC-SHA256 signatures, parses git.pullrequest.* events, and fetches
// pull request state and unified diffs read-only from the Azure DevOps REST
// API. Publishing stays gated off through the shared publish coordinator.
//
// Azure DevOps documentation:
//   - Service hooks webhook payloads: https://learn.microsoft.com/azure/devops/service-hooks/events
//   - Webhooks with service hooks: https://learn.microsoft.com/azure/devops/service-hooks/services/webhooks
//   - Pull requests API: https://learn.microsoft.com/rest/api/azure/devops/git/pull-requests
//   - Items API: https://learn.microsoft.com/rest/api/azure/devops/git/items
//   - Diffs API: https://learn.microsoft.com/rest/api/azure/devops/git/diffs
package azuredevops

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// Forge is the forge identifier for Azure DevOps Repositories records.
const Forge = forge.AzureDevOps

// API version this adapter targets and tests against fixtures.
const APIVersion = "7.1"

// DefaultAPIBaseURL is the Azure DevOps Services host; the configured
// DIFFOTTER_AZUREDEVOPS_API_URL must include the organization or collection
// path (for example https://dev.azure.com/org or https://server/tfs/Collection).
const DefaultAPIBaseURL = "https://dev.azure.com"

// DefaultMaxWebhookBytes bounds a webhook body read when no limit is given.
const DefaultMaxWebhookBytes = 10 * 1024 * 1024

// InstallationIDFromRepositoryID derives a deterministic positive int64 from
// an Azure DevOps repository GUID. Azure DevOps webhooks carry no
// installation lifecycle events and no numeric repository id in the subset
// DiffOtter consumes, so the repository GUID is the stable identity.
func InstallationIDFromRepositoryID(repoID string) int64 {
	sum := sha256.Sum256([]byte(strings.TrimSpace(repoID)))
	n := binary.BigEndian.Uint64(sum[:8])
	n &= 0x7FFFFFFFFFFFFFFF
	if n == 0 {
		n = 1
	}
	return int64(n)
}
