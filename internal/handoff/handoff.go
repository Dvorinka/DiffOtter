// Package handoff builds and verifies supervised handoff bundles for coding
// agents. A bundle carries only accepted findings, exact head/base SHAs,
// repository identity, snapshot/run/policy identity, evidence anchors, and
// the existing remediation brief from review.RenderAgentPrompt. An integrity
// digest over the canonical payload detects tampering. DiffOtter never runs an
// agent and never applies a patch; the bundle is data for a human-supervised
// coding agent.
package handoff

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// SchemaVersion is the handoff bundle schema emitted and accepted by this build.
const SchemaVersion = 1

// MaxBundleBytes bounds the serialized bundle so a handoff stays a small,
// reviewable artifact rather than a raw source dump.
const MaxBundleBytes = 256 * 1024

// MaxAcceptedFindings bounds how many accepted findings one bundle carries.
const MaxAcceptedFindings = 100

// DigestAlgorithm names the integrity digest over the canonical payload.
const DigestAlgorithm = "sha256"

var (
	// ErrNoAcceptedFindings means the run has no accepted findings to hand off.
	ErrNoAcceptedFindings = errors.New("handoff: run has no accepted findings")
	// ErrRunNotCurrent means the run is not in a state that can be handed off.
	ErrRunNotCurrent = errors.New("handoff: run is not completed")
	// ErrSnapshotIncomplete means the snapshot has incomplete reasons.
	ErrSnapshotIncomplete = errors.New("handoff: snapshot is incomplete")
	// ErrMissingHead means the snapshot has no exact head SHA.
	ErrMissingHead = errors.New("handoff: snapshot has no exact head SHA")
	// ErrBundleTooLarge means the serialized bundle exceeds MaxBundleBytes.
	ErrBundleTooLarge = errors.New("handoff: bundle exceeds size bound")
	// ErrTooManyFindings means accepted findings exceed MaxAcceptedFindings.
	ErrTooManyFindings = errors.New("handoff: too many accepted findings")
	// ErrInvalidBundle means the bundle failed format or checksum validation.
	ErrInvalidBundle = errors.New("handoff: invalid bundle")
	// ErrChecksumMismatch means the payload digest does not match.
	ErrChecksumMismatch = errors.New("handoff: integrity digest mismatch")
	// ErrStaleHead means the current head has moved past the bundle head.
	ErrStaleHead = errors.New("handoff: head has moved")
	// ErrRepositoryMismatch means the bundle names a different repository.
	ErrRepositoryMismatch = errors.New("handoff: repository mismatch")
	// ErrNoCurrentHead means no current head source could be established.
	ErrNoCurrentHead = errors.New("handoff: cannot establish current head")
)

// RepositoryIdentity names the forge repository the bundle belongs to.
type RepositoryIdentity struct {
	Forge    string `json:"forge"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	FullName string `json:"fullName"`
}

// SnapshotIdentity pins the exact reviewed commit pair and capture state.
type SnapshotIdentity struct {
	ID                string   `json:"id"`
	PullRequestNumber int64    `json:"pullRequestNumber,omitempty"`
	Base              string   `json:"base"`
	Head              string   `json:"head"`
	Mode              string   `json:"mode"`
	PatchDigest       string   `json:"patchDigest"`
	Complete          bool     `json:"complete"`
	IncompleteReasons []string `json:"incompleteReasons,omitempty"`
}

// RunIdentity pins the review run and effective policy.
type RunIdentity struct {
	ID             string `json:"id"`
	PolicyRevision string `json:"policyRevision"`
	PolicySource   string `json:"policySource,omitempty"`
	State          string `json:"state"`
	Verdict        string `json:"verdict"`
}

// AcceptedFinding is one human-accepted finding with its evidence anchors.
type AcceptedFinding struct {
	ID              string            `json:"id"`
	Severity        string            `json:"severity"`
	Category        string            `json:"category"`
	Message         string            `json:"message"`
	Evidence        []review.Evidence `json:"evidence"`
	DispositionNote string            `json:"dispositionNote,omitempty"`
	DispositionBy   string            `json:"dispositionBy,omitempty"`
	DispositionAt   string            `json:"dispositionAt,omitempty"`
}

// Bundle is the supervised handoff export for a coding agent. Field order is
// deterministic: encoding/json emits struct fields in declaration order, and
// all slices are sorted before encoding.
type Bundle struct {
	SchemaVersion    int                           `json:"schemaVersion"`
	GeneratedAt      string                        `json:"generatedAt"`
	Repository       RepositoryIdentity            `json:"repository"`
	Snapshot         SnapshotIdentity              `json:"snapshot"`
	Run              RunIdentity                   `json:"run"`
	Findings         []AcceptedFinding             `json:"findings"`
	FinishingTouches []review.FinishingTouchRecipe `json:"finishingTouches,omitempty"`
	Remediation      string                        `json:"remediationBrief"`
	Digest           string                        `json:"integrityDigest"`
}

// payload is the canonical content covered by the integrity digest. The
// digest field itself is excluded so the bundle can carry it.
type payload struct {
	SchemaVersion    int                           `json:"schemaVersion"`
	GeneratedAt      string                        `json:"generatedAt"`
	Repository       RepositoryIdentity            `json:"repository"`
	Snapshot         SnapshotIdentity              `json:"snapshot"`
	Run              RunIdentity                   `json:"run"`
	Findings         []AcceptedFinding             `json:"findings"`
	FinishingTouches []review.FinishingTouchRecipe `json:"finishingTouches,omitempty"`
	Remediation      string                        `json:"remediationBrief"`
}

// BuildInput carries everything needed to assemble one bundle.
type BuildInput struct {
	Repository *store.Repository
	Snapshot   *store.Snapshot
	Run        *store.Run
	Findings   []*store.Finding // all findings for the run; only accepted ones are bundled
	Patch      []byte           // raw patch bytes for the remediation brief snippets
	Version    string           // DiffOtter binary version
	Now        time.Time        // generation timestamp (injectable for tests)
}

// Build assembles a deterministic handoff bundle from stored run data. It
// refuses runs that are not completed, snapshots that are incomplete or lack
// an exact head, and runs with no accepted findings, so an incomplete or
// non-current review never silently exports a clean-looking handoff.
func Build(in BuildInput) (*Bundle, error) {
	if in.Run == nil || in.Snapshot == nil || in.Repository == nil {
		return nil, fmt.Errorf("%w: missing run, snapshot or repository", ErrInvalidBundle)
	}
	if in.Run.State != review.StateCompleted {
		return nil, fmt.Errorf("%w: state=%s", ErrRunNotCurrent, in.Run.State)
	}
	if !in.Snapshot.Complete || len(in.Snapshot.IncompleteReasons) > 0 {
		return nil, fmt.Errorf("%w: %v", ErrSnapshotIncomplete, in.Snapshot.IncompleteReasons)
	}
	head := strings.TrimSpace(in.Snapshot.Head)
	if head == "" {
		return nil, ErrMissingHead
	}
	base := strings.TrimSpace(in.Snapshot.Base)
	if base == "" {
		return nil, fmt.Errorf("%w: snapshot has no base SHA", ErrInvalidBundle)
	}

	accepted := make([]*store.Finding, 0, len(in.Findings))
	for _, f := range in.Findings {
		if f.Disposition == store.DispositionAccepted {
			accepted = append(accepted, f)
		}
	}
	if len(accepted) == 0 {
		return nil, ErrNoAcceptedFindings
	}
	if len(accepted) > MaxAcceptedFindings {
		return nil, fmt.Errorf("%w: %d > %d", ErrTooManyFindings, len(accepted), MaxAcceptedFindings)
	}
	sort.Slice(accepted, func(i, j int) bool {
		a, b := accepted[i], accepted[j]
		if a.Severity != b.Severity {
			return severityRank(a.Severity) > severityRank(b.Severity)
		}
		pa := firstEvidencePath(a)
		pb := firstEvidencePath(b)
		if pa != pb {
			return pa < pb
		}
		return string(a.ID) < string(b.ID)
	})

	forge := in.Repository.Forge
	if forge == "" {
		forge = store.ForgeGitHub
	}

	findings := make([]AcceptedFinding, 0, len(accepted))
	resultFindings := make([]review.Finding, 0, len(accepted))
	for _, f := range accepted {
		ev := make([]review.Evidence, len(f.Evidence))
		copy(ev, f.Evidence)
		af := AcceptedFinding{
			ID:       string(f.ID),
			Severity: string(f.Severity),
			Category: f.Category,
			Message:  f.Message,
			Evidence: ev,
		}
		if f.DispositionNote != "" {
			af.DispositionNote = f.DispositionNote
		}
		if f.DispositionBy != "" {
			af.DispositionBy = f.DispositionBy
		}
		if f.DispositionAt != nil {
			af.DispositionAt = f.DispositionAt.UTC().Format(time.RFC3339)
		}
		findings = append(findings, af)
		resultFindings = append(resultFindings, review.Finding{
			ID:       string(f.ID),
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
			Evidence: ev,
		})
	}

	// Build the remediation brief from only the accepted findings so the
	// coding agent never sees dismissed, suppressed or open findings.
	briefResult := review.Result{
		SchemaVersion: review.SchemaVersion,
		RunID:         string(in.Run.ID),
		Snapshot: snapshot.Ref{
			Source:      "diffotter",
			Mode:        in.Snapshot.Mode,
			Base:        in.Snapshot.Base,
			Head:        in.Snapshot.Head,
			PatchDigest: in.Snapshot.PatchDigest,
		},
		State:          in.Run.State,
		Verdict:        in.Run.Verdict,
		PolicyRevision: in.Run.PolicyRevision,
		PolicySource:   in.Run.PolicySource,
		Findings:       resultFindings,
		Publication:    review.Publication{State: review.PublicationNotRequested},
	}
	if in.Run.Coverage != nil {
		briefResult.Coverage = *in.Run.Coverage
	}
	if len(in.Run.FinishingTouches) > 0 {
		briefResult.FinishingTouches = append([]review.FinishingTouchRecipe(nil), in.Run.FinishingTouches...)
	}
	brief := review.RenderAgentPrompt(briefResult, in.Patch)

	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	mode := string(in.Snapshot.Mode)
	if mode == "" {
		mode = string(snapshot.ModeBase)
	}

	// Validate and bound any stored finishing-touch recipes before they are
	// bundled. Recipes are additive: when the run has none, the field is
	// omitted and the bundle is byte-identical to the previous schema.
	var finishingTouches []review.FinishingTouchRecipe
	if len(in.Run.FinishingTouches) > 0 {
		if err := review.ValidateFinishingTouches(in.Run.FinishingTouches); err != nil {
			return nil, fmt.Errorf("%w: finishing touches: %v", ErrInvalidBundle, err)
		}
		finishingTouches = append([]review.FinishingTouchRecipe(nil), in.Run.FinishingTouches...)
	}

	b := &Bundle{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		Repository: RepositoryIdentity{
			Forge:    forge,
			Owner:    in.Repository.Owner,
			Name:     in.Repository.Name,
			FullName: in.Repository.FullName,
		},
		Snapshot: SnapshotIdentity{
			ID:                string(in.Snapshot.ID),
			PullRequestNumber: in.Snapshot.PullRequestNumber,
			Base:              in.Snapshot.Base,
			Head:              in.Snapshot.Head,
			Mode:              mode,
			PatchDigest:       in.Snapshot.PatchDigest,
			Complete:          in.Snapshot.Complete,
		},
		Run: RunIdentity{
			ID:             string(in.Run.ID),
			PolicyRevision: in.Run.PolicyRevision,
			PolicySource:   in.Run.PolicySource,
			State:          string(in.Run.State),
			Verdict:        string(in.Run.Verdict),
		},
		Findings:         findings,
		FinishingTouches: finishingTouches,
		Remediation:      brief,
	}
	digest, err := computeDigest(b)
	if err != nil {
		return nil, err
	}
	b.Digest = digest

	raw, err := Encode(b)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxBundleBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrBundleTooLarge, len(raw), MaxBundleBytes)
	}
	return b, nil
}

// Encode serializes a bundle deterministically (struct field order, sorted
// slices, two-space indent, trailing newline).
func Encode(b *Bundle) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(b); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

// Decode parses and validates a bundle from raw bytes, including the
// integrity digest over the canonical payload.
func Decode(raw []byte) (*Bundle, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrInvalidBundle)
	}
	if len(raw) > MaxBundleBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrBundleTooLarge, len(raw), MaxBundleBytes)
	}
	var b Bundle
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
	}
	if b.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: schemaVersion %d (want %d)", ErrInvalidBundle, b.SchemaVersion, SchemaVersion)
	}
	if strings.TrimSpace(b.Digest) == "" {
		return nil, fmt.Errorf("%w: missing integrityDigest", ErrInvalidBundle)
	}
	if strings.TrimSpace(b.Snapshot.Head) == "" {
		return nil, fmt.Errorf("%w: missing snapshot.head", ErrInvalidBundle)
	}
	if strings.TrimSpace(b.Repository.FullName) == "" {
		return nil, fmt.Errorf("%w: missing repository.fullName", ErrInvalidBundle)
	}
	if len(b.FinishingTouches) > 0 {
		if err := review.ValidateFinishingTouches(b.FinishingTouches); err != nil {
			return nil, fmt.Errorf("%w: finishing touches: %v", ErrInvalidBundle, err)
		}
	}
	expected, err := computeDigest(&b)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(expected, b.Digest) {
		return nil, fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expected, b.Digest)
	}
	return &b, nil
}

// VerifyResult is the outcome of checking a bundle against a current head.
type VerifyResult struct {
	OK               bool   `json:"ok"`
	Status           string `json:"status"` // verified, stale, tampered, invalid, repository_mismatch, no_current_head
	Detail           string `json:"detail"`
	BundleHead       string `json:"bundleHead,omitempty"`
	CurrentHead      string `json:"currentHead,omitempty"`
	BundleRepository string `json:"bundleRepository,omitempty"`
}

// Verify checks a decoded bundle against an explicitly established current
// head and repository. When currentHead is empty the verification fails closed
// rather than claiming freshness.
func Verify(b *Bundle, currentHead, currentRepoFullName string) VerifyResult {
	res := VerifyResult{
		BundleHead:       b.Snapshot.Head,
		BundleRepository: b.Repository.FullName,
	}
	if strings.TrimSpace(currentHead) == "" {
		res.Status = "no_current_head"
		res.Detail = "no current head source established; refusing to claim freshness"
		return res
	}
	res.CurrentHead = currentHead
	if currentRepoFullName != "" && !strings.EqualFold(currentRepoFullName, b.Repository.FullName) {
		res.Status = "repository_mismatch"
		res.Detail = fmt.Sprintf("bundle is for %s but current repository is %s", b.Repository.FullName, currentRepoFullName)
		return res
	}
	if !strings.EqualFold(strings.TrimSpace(currentHead), strings.TrimSpace(b.Snapshot.Head)) {
		res.Status = "stale"
		res.Detail = fmt.Sprintf("head has moved: bundle pins %s, current is %s", shortSHA(b.Snapshot.Head), shortSHA(currentHead))
		return res
	}
	res.OK = true
	res.Status = "verified"
	res.Detail = fmt.Sprintf("bundle head %s matches current head", shortSHA(b.Snapshot.Head))
	return res
}

// computeDigest returns the hex SHA-256 over the canonical payload encoding.
func computeDigest(b *Bundle) (string, error) {
	p := payload{
		SchemaVersion:    b.SchemaVersion,
		GeneratedAt:      b.GeneratedAt,
		Repository:       b.Repository,
		Snapshot:         b.Snapshot,
		Run:              b.Run,
		Findings:         b.Findings,
		FinishingTouches: b.FinishingTouches,
		Remediation:      b.Remediation,
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return DigestAlgorithm + ":" + hex.EncodeToString(sum[:]), nil
}

func severityRank(s review.Severity) int {
	switch s {
	case review.SeverityError:
		return 3
	case review.SeverityWarning:
		return 2
	case review.SeverityInfo:
		return 1
	default:
		return 0
	}
}

func firstEvidencePath(f *store.Finding) string {
	if len(f.Evidence) == 0 {
		return ""
	}
	return f.Evidence[0].Path
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
