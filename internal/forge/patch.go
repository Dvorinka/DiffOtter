package forge

import "context"

// Missing-patch classification reasons for a changed file whose textual patch
// is absent. Every reason is derived from observed evidence (GitHub file
// status, bounded content inspection at the exact reviewed SHAs, or an
// explicit API refusal), never guessed from a filename alone.
const (
	PatchReasonBinary      = "binary"
	PatchReasonRename      = "rename"
	PatchReasonGenerated   = "generated"
	PatchReasonTooLarge    = "too_large"
	PatchReasonUnavailable = "unavailable"
	PatchReasonUnknown     = "unknown"
)

// PatchFileOutcome records what happened to one changed file in a partial
// patch fetch. Reason is empty when the file's textual patch is present
// (either supplied by the forge or recovered at the exact SHAs); otherwise
// Reason is one of the PatchReason* constants and Detail is a short bounded
// explanation without source content.
type PatchFileOutcome struct {
	Path      string
	OldPath   string
	Status    string
	Reason    string
	Detail    string
	Recovered bool
}

// PatchResult is the bounded result of a partial patch fetch. Patch holds all
// available normalized textual chunks in original file order. Complete is
// true when every changed file has textual evidence (including pure renames
// and files supplied with empty patch text); Missing lists explicit gaps.
type PatchResult struct {
	Patch    []byte
	Files    []PatchFileOutcome
	Missing  []PatchFileOutcome
	Complete bool
	Reason   string // set when Patch cannot be used at all (for example cap/refusal)
}

// PartialPatchForge is the optional capability behind bounded partial patch
// ingestion. Implementations preserve available file chunks when one file has
// no patch text and classify the missing files explicitly. FetchPullPatch
// remains the strict all-or-nothing compatibility method.
type PartialPatchForge interface {
	FetchPullPatchDetailed(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) (*PatchResult, error)
}

// AsPartialPatchForge returns the PartialPatchForge capability of f, or nil
// when the adapter only implements the strict all-or-nothing patch fetch.
func AsPartialPatchForge(f Forge) PartialPatchForge {
	if f == nil {
		return nil
	}
	pf, _ := f.(PartialPatchForge)
	return pf
}
