// Package engine runs DiffOtter's local review contract over a captured
// snapshot using deterministic checks and an optional explicit provider.
package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/docstrings"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/recipes"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/sarifingest"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/suggest"
)

const (
	// PolicyRevision identifies the built-in local review rules.
	PolicyRevision = "local-review-v1"

	// MaxProviderPatchBytes bounds the patch text sent to a provider.
	MaxProviderPatchBytes = 128 * 1024
	// MaxProviderFindings bounds accepted provider findings per run.
	MaxProviderFindings = 50
)

// IssueContextItem is bounded, untrusted same-repo issue metadata passed as
// optional review context alongside the diff.
type IssueContextItem struct {
	Number      int
	Title       string
	State       string
	Labels      []string
	BodyExcerpt string
}

// RelatedContextItem is one bounded file fetched from a related repository
// in the same workspace and installation under an opt-in policy. It is
// untrusted data: the provider prompt wraps it in explicit delimiters and it
// is never persisted as raw source.
type RelatedContextItem struct {
	Repository string
	Path       string
	Content    []byte
	Digest     string
}

// Request is the bounded input passed to an explicit review provider.
type Request struct {
	Snapshot          snapshot.Ref
	Patch             []byte
	IssueContext      []IssueContextItem
	RelatedContext    []RelatedContextItem
	AgentInstructions []AgentInstruction
}

// Candidate is one provider finding before DiffOtter validates and anchors it.
type Candidate struct {
	Severity string
	Category string
	Message  string
	Evidence []review.Evidence
}

// Response is a provider's structured contribution to a review run.
type Response struct {
	Findings          []Candidate
	IncompleteReasons []string
	Usage             *review.Usage
}

// Provider is an explicit external review backend. The local deterministic
// engine always runs; a provider only adds candidates that pass validation.
type Provider interface {
	ID() string
	Review(ctx context.Context, req Request) (Response, error)
}

// Options controls one local review run.
type Options struct {
	RunID    string
	Provider Provider
	Policy   *policy.Policy
	// PolicySource identifies the effective policy: a path for a loaded
	// policy file, "policy" when a policy object was supplied without a
	// path, or "built-in" for the default rules.
	PolicySource string
	Budgets      Budgets
	// IssueContext optionally attaches bounded same-repo issue metadata for
	// provider runs. It is excluded from RunID derivation when empty.
	IssueContext []IssueContextItem
	// RelatedContext optionally attaches bounded files fetched from related
	// repositories under an opt-in policy. Like IssueContext it is excluded
	// from RunID derivation and only reaches a provider prompt under
	// explicit untrusted delimiters.
	RelatedContext []RelatedContextItem
	// SARIFInput is optional untrusted external SARIF 2.1.0 data to parse and
	// anchor to visible diff lines. DiffOtter never executes tools named in it.
	SARIFInput []byte
	// SARIFInputs is the additive multi-source form of SARIFInput (for
	// example a configured Parcelot bridge combined with --sarif-in). Each
	// document is ingested in order under the same deterministic merge rule;
	// all of them contribute to RunID derivation.
	SARIFInputs [][]byte
	// PRTitle, PRBody and LinkedIssueCount optionally attach bounded pull
	// request metadata for deterministic merge-risk and pre-merge check
	// evaluation. HasPRMetadata distinguishes a fetched pull request from a
	// local run without PR metadata. Like IssueContext these fields are
	// excluded from RunID derivation when empty.
	PRTitle          string
	PRBody           string
	LinkedIssueCount int
	HasPRMetadata    bool
	// SupportVerifier is an optional advisory-only supporting decision model.
	// It runs after deterministic analysis and suppressions, never removes
	// findings, never changes severity or the verdict, and its failures stay
	// visible in the result support summary without failing the run.
	SupportVerifier SupportVerifier
	// UseAgentInstructions opts in to discovering AGENTS.md, CLAUDE.md,
	// .cursor/rules/*, .cursorrules, and .github/copilot-instructions.md as
	// bounded untrusted provider context. Off by default.
	UseAgentInstructions bool
	// AgentInstructions allows callers to pass pre-discovered instructions.
	AgentInstructions []AgentInstruction
	// ReviewCategories optionally filters active findings to the specified
	// category tokens/groups (filtered items move to Suppressed with reason).
	// Empty leaves all findings unfiltered.
	ReviewCategories []string
}

// Budgets bounds provider work for one run. Zero values use the built-in limits.
type Budgets struct {
	MaxPatchBytes int
	MaxFindings   int
}

func (b Budgets) normalized() Budgets {
	if b.MaxPatchBytes <= 0 {
		b.MaxPatchBytes = MaxProviderPatchBytes
	}
	if b.MaxFindings <= 0 {
		b.MaxFindings = MaxProviderFindings
	}
	return b
}

// PatchIssue explains why a patch cannot be sent to a provider under these
// budgets, or returns an empty string when it is within the input contract.
func (b Budgets) PatchIssue(patchBytes []byte) string {
	b = b.normalized()
	if len(patchBytes) > b.MaxPatchBytes {
		return fmt.Sprintf(
			"provider input limit exceeded: patch is %d bytes (limit %d)",
			len(patchBytes), b.MaxPatchBytes,
		)
	}
	if !utf8.Valid(patchBytes) {
		return "provider input requires UTF-8 patch text"
	}
	return ""
}

// effectivePolicySource returns the effective policy source label. A
// supplied policy object without a path is reported as "policy"; no policy
// means the built-in rules.
func effectivePolicySource(p *policy.Policy, source string) string {
	if source != "" {
		return source
	}
	if p != nil {
		return "policy"
	}
	return "built-in"
}

// PolicyRevisionFor returns the effective policy revision for an optional policy.
func PolicyRevisionFor(p *policy.Policy) string {
	if p == nil {
		return PolicyRevision
	}
	return PolicyRevision + "+" + p.Revision()
}

// ProviderPatchIssue explains why a patch cannot be sent to a provider, or
// returns an empty string when it is within the explicit input contract.
func ProviderPatchIssue(patchBytes []byte) string {
	return Budgets{}.PatchIssue(patchBytes)
}

// Run analyzes a snapshot and always returns a contract-valid result.
// A non-completed state carries verdict unknown and explicit reasons.
// The result carries the additive deterministic merge-risk rating and any
// configured pre-merge check results; an incomplete snapshot or run never
// reports low risk or clean checks.
func Run(ctx context.Context, snap *snapshot.Snapshot, opts Options) review.Result {
	var parsed []patch.File
	if len(snap.Patch) > 0 {
		parsed = patch.Parse(snap.Patch)
	}
	cache := changestack.NewGoParseCache()
	r := runReviewWithParsed(ctx, snap, parsed, opts, cache)
	facts := prereview.FactsFromParsed(parsed, snap.Complete, snap.IncompleteReasons, r.State, r.Coverage, r.Findings, r.IncompleteReasons, opts.PRTitle, opts.PRBody, opts.LinkedIssueCount, opts.HasPRMetadata)
	risk := prereview.EvaluateRisk(facts)
	r.MergeRisk = &risk
	if opts.Policy != nil && opts.Policy.PreMergeChecks != nil {
		r.PreMergeChecks = prereview.EvaluateChecks(opts.Policy.PreMergeChecks, facts)
	}
	stack := changestack.Compute(ctx, changestack.Input{
		Parsed:            parsed,
		FindingCounts:     findingCountsByPath(r.Findings),
		Complete:          snap.Complete && r.State == review.StateCompleted,
		IncompleteReasons: append(append([]string(nil), snap.IncompleteReasons...), r.IncompleteReasons...),
		RepoRoot:          snap.RepoRoot,
		GoParseCache:      cache,
	})
	r.ChangeStack = &stack
	if opts.Policy != nil && opts.Policy.FinishingTouches != nil && opts.Policy.FinishingTouches.Enabled {
		r.FinishingTouches = recipes.Generate(recipes.Input{
			Parsed:            parsed,
			Findings:          r.Findings,
			Docstrings:        r.Docstrings,
			Complete:          snap.Complete && r.State == review.StateCompleted,
			IncompleteReasons: append(append([]string(nil), snap.IncompleteReasons...), r.IncompleteReasons...),
			HeadSHA:           snap.Head,
			BaseSHA:           snap.Base,
			PRTitle:           opts.PRTitle,
			Policy:            opts.Policy.FinishingTouches,
		})
	}
	return r
}

// findingCountsByPath counts active findings per first-evidence path for the
// change-stack layer aggregates.
func findingCountsByPath(findings []review.Finding) map[string]int {
	counts := make(map[string]int, len(findings))
	for _, f := range findings {
		if len(f.Evidence) == 0 || f.Evidence[0].Path == "" {
			continue
		}
		counts[f.Evidence[0].Path]++
	}
	return counts
}

// runReviewWithParsed is the deterministic review engine proper. Run wraps it
// with the additive merge-risk and pre-merge check evaluation while reusing the
// single parsed patch slice.
func runReviewWithParsed(ctx context.Context, snap *snapshot.Snapshot, parsed []patch.File, opts Options, cache *changestack.GoParseCache) review.Result {
	providerID := ""
	if opts.Provider != nil {
		providerID = opts.Provider.ID()
	}
	budgets := opts.Budgets.normalized()
	policyRevision := PolicyRevisionFor(opts.Policy)
	policySource := effectivePolicySource(opts.Policy, opts.PolicySource)
	runID := strings.TrimSpace(opts.RunID)
	sarifInputs := make([][]byte, 0, 1+len(opts.SARIFInputs))
	if len(opts.SARIFInput) > 0 {
		sarifInputs = append(sarifInputs, opts.SARIFInput)
	}
	for _, input := range opts.SARIFInputs {
		if len(input) > 0 {
			sarifInputs = append(sarifInputs, input)
		}
	}
	supportID := ""
	if opts.SupportVerifier != nil {
		supportID = "support:" + opts.SupportVerifier.ID()
	}
	if runID == "" {
		runID = deriveRunID(snap, providerID, policyRevision, budgets, sarifInputs, supportID)
	}

	r := review.Result{
		SchemaVersion:  review.SchemaVersion,
		RunID:          runID,
		Snapshot:       snap.Ref(),
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		PolicyRevision: policyRevision,
		PolicySource:   policySource,
		Findings:       []review.Finding{},
		Publication:    review.Publication{State: review.PublicationNotRequested},
	}

	r.Coverage = snapshotCoverage(snap)
	validator := newAnchorValidator(snap, parsed)

	// An incomplete snapshot with available patch text and file metadata still
	// runs the local deterministic analysis over its eligible files and returns
	// incomplete/unknown with the explicit missing reasons. No provider call,
	// support verifier, publication or auto-fix path runs on an incomplete
	// snapshot. An incomplete capture with no usable patch metadata keeps the
	// existing snapshot_incomplete coverage.
	if !snap.Complete {
		hasExplicitSkipped := false
		for _, file := range snap.Files {
			if file.Skipped || file.Binary {
				hasExplicitSkipped = true
				break
			}
		}
		if len(snap.Files) == 0 || (len(snap.Patch) == 0 && !hasExplicitSkipped) {
			r.State = review.StateIncomplete
			r.Verdict = review.VerdictUnknown
			r.Coverage = incompleteSnapshotCoverage(snap)
			r.IncompleteReasons = snapshotReasons(snap)
			return r
		}
		detFindings, detIssues := deterministicFindings(parsed, validator, cache)
		r.Findings = append(r.Findings, detFindings...)
		reasons := append([]string(nil), snapshotReasons(snap)...)
		reasons = append(reasons, detIssues...)
		sortFindings(r.Findings)
		if opts.Policy != nil && opts.Policy.Suggestions != nil && opts.Policy.Suggestions.Enabled {
			r.Findings = suggest.Generate(r.Findings, parsed)
		}
		r.Findings, r.Suppressed = applySuppressions(r.Findings, opts.Policy)
		r.Findings, r.Suppressed = applyCategoryFilter(r.Findings, r.Suppressed, opts.ReviewCategories)
		r.State = review.StateIncomplete
		r.Verdict = review.VerdictUnknown
		r.IncompleteReasons = reasons
		return r
	}

	detFindings, detIssues := deterministicFindings(parsed, validator, cache)
	r.Findings = append(r.Findings, detFindings...)
	reasons := append([]string(nil), detIssues...)

	var providerDropped int
	droppedPaths := map[string]struct{}{}
	if opts.Provider != nil {
		agentInstructions := opts.AgentInstructions
		if len(agentInstructions) == 0 && opts.UseAgentInstructions && snap.RepoRoot != "" {
			changedPaths := make([]string, 0, len(snap.Files))
			for _, f := range snap.Files {
				if f.Path != "" {
					changedPaths = append(changedPaths, f.Path)
				}
			}
			agentInstructions = DiscoverAgentInstructions(snap.RepoRoot, changedPaths, true)
		}
		batches, batchSkipped := buildProviderBatches(snap, budgets.MaxPatchBytes)
		for _, skippedReason := range batchSkipped {
			reasons = appendReason(reasons, skippedReason)
		}
		multiBatch := len(batches) > 1
		seenSignatures := map[string]struct{}{}
		for _, existing := range r.Findings {
			seenSignatures[findingSignature(existing)] = struct{}{}
		}
		providerReturned := 0
		var usageAgg *review.Usage
		usageBatches := 0
		usageKnownAll := true
		costKnownAll := true
		var usageReasons []string
		addUsageReason := func(reason string) {
			reason = strings.TrimSpace(reason)
			if reason == "" || slices.Contains(usageReasons, reason) {
				return
			}
			usageReasons = append(usageReasons, reason)
		}
		for batchIdx, batch := range batches {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return failedResult(r, fmt.Sprintf("provider review canceled after %d/%d batches: %s", batchIdx, len(batches), ctxErr))
			}
			response, err := opts.Provider.Review(ctx, Request{
				Snapshot:          snap.Ref(),
				Patch:             batch,
				IssueContext:      opts.IssueContext,
				RelatedContext:    opts.RelatedContext,
				AgentInstructions: agentInstructions,
			})
			if err != nil {
				reason := fmt.Sprintf("provider review failed: %s", err)
				if multiBatch {
					reason = fmt.Sprintf("provider review failed on batch %d/%d: %s", batchIdx+1, len(batches), err)
				}
				return failedResult(r, reason)
			}
			if response.Usage != nil {
				usageBatches++
				if usageAgg == nil {
					copied := *response.Usage
					if copied.Provider == "" {
						copied.Provider = providerID
					}
					usageAgg = &copied
				} else {
					u := *response.Usage
					if u.Provider == "" {
						u.Provider = providerID
					}
					if usageAgg.Provider != u.Provider {
						usageAgg.Provider = providerID
					}
					usageAgg.InputTokens += u.InputTokens
					usageAgg.OutputTokens += u.OutputTokens
					usageAgg.TotalTokens += u.TotalTokens
					usageAgg.CostUSD += u.CostUSD
				}
				if !response.Usage.UsageKnown {
					usageKnownAll = false
					if response.Usage.UnknownReason != "" {
						addUsageReason(response.Usage.UnknownReason)
					}
				}
				if !response.Usage.CostKnown {
					costKnownAll = false
				}
			}
			returnedBefore := providerReturned
			providerReturned += len(response.Findings)
			if returnedBefore+len(response.Findings) > budgets.MaxFindings {
				allowed := budgets.MaxFindings - returnedBefore
				if allowed < 0 {
					allowed = 0
				}
				if !multiBatch {
					reasons = appendReason(reasons, fmt.Sprintf(
						"provider returned %d findings, limit %d; extra findings ignored",
						len(response.Findings), budgets.MaxFindings,
					))
				}
				response.Findings = response.Findings[:allowed]
			}
			for _, reason := range response.IncompleteReasons {
				trimmed := strings.TrimSpace(reason)
				if trimmed == "" {
					return failedResult(r, "provider returned an empty incomplete reason")
				}
				reasons = appendReason(reasons, trimmed)
			}
			batchValidator := validator
			if multiBatch || len(batches) != 1 {
				batchValidator = newAnchorValidator(snap, patch.Parse(batch))
			} else if len(batch) > 0 && len(batch) != len(snap.Patch) {
				batchValidator = newAnchorValidator(snap, patch.Parse(batch))
			}
			for _, candidate := range response.Findings {
				if isNonFindingMessage(candidate.Message) {
					continue
				}
				finding, structuralReason, resolved := validateCandidate(candidate, batchValidator)
				if structuralReason != "" {
					return failedResult(r, structuralReason)
				}
				if !resolved {
					providerDropped++
					for _, anchor := range candidate.Evidence {
						path := anchor.Path
						if strings.TrimSpace(path) == "" {
							path = "<missing>"
						}
						droppedPaths[path] = struct{}{}
					}
					continue
				}
				if _, duplicate := seenSignatures[findingSignature(finding)]; duplicate {
					continue
				}
				seenSignatures[findingSignature(finding)] = struct{}{}
				r.Findings = append(r.Findings, finding)
			}
		}
		if multiBatch && providerReturned > budgets.MaxFindings {
			reasons = appendReason(reasons, fmt.Sprintf(
				"provider returned %d findings across batches, limit %d; extra findings ignored",
				providerReturned, budgets.MaxFindings,
			))
		}
		if usageAgg != nil {
			if usageBatches < len(batches) {
				usageKnownAll = false
				costKnownAll = false
				addUsageReason("usage missing for one or more batches")
			}
			usage := *usageAgg
			usage.UsageKnown = usageKnownAll
			usage.CostKnown = costKnownAll
			if !costKnownAll {
				usage.CostUSD = 0
			}
			if usage.TotalTokens == 0 {
				usage.TotalTokens = usage.InputTokens + usage.OutputTokens
			}
			if !usageKnownAll {
				if len(usageReasons) == 0 {
					usageReasons = append(usageReasons, "provider omitted usage object for one or more batches")
				}
				usage.UnknownReason = strings.Join(usageReasons, "; ")
			} else if len(usageReasons) > 0 {
				usage.UnknownReason = strings.Join(usageReasons, "; ")
			}
			r.Usage = &usage
		}
	}
	for _, sarifInput := range sarifInputs {
		ingested, ingestErr := sarifingest.Ingest(sarifInput, snap, parsed)
		if ingestErr != nil {
			return failedResult(r, fmt.Sprintf("external SARIF ingestion failed: %v", ingestErr))
		}
		r.Unanchored = append(r.Unanchored, ingested.Unanchored...)
		mergedIdx := make(map[string]int, len(r.Findings)+len(ingested.Findings))
		for i, existing := range r.Findings {
			key := sarifingest.MergeKey(existing)
			if _, seen := mergedIdx[key]; !seen {
				mergedIdx[key] = i
			}
		}
		for _, external := range ingested.Findings {
			key := sarifingest.MergeKey(external)
			if idx, duplicate := mergedIdx[key]; duplicate {
				// Deterministic duplicate collapse: keep the existing finding
				// but never hide a stricter severity reported by a duplicate.
				if severityRank(external.Severity) < severityRank(r.Findings[idx].Severity) {
					r.Findings[idx].Severity = external.Severity
				}
				continue
			}
			mergedIdx[key] = len(r.Findings)
			r.Findings = append(r.Findings, external)
		}
	}
	if providerDropped > 0 {
		paths := make([]string, 0, len(droppedPaths))
		for path := range droppedPaths {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		reasons = appendReason(reasons, fmt.Sprintf(
			"provider returned %d finding(s) with unresolved evidence (paths: %s)",
			providerDropped, strings.Join(paths, ", "),
		))
	}

	sortFindings(r.Findings)
	if opts.Policy != nil && opts.Policy.Suggestions != nil && opts.Policy.Suggestions.Enabled {
		r.Findings = suggest.Generate(r.Findings, parsed)
	}
	r.Findings, r.Suppressed = applySuppressions(r.Findings, opts.Policy)
	r.Findings, r.Suppressed = applyCategoryFilter(r.Findings, r.Suppressed, opts.ReviewCategories)
	if opts.Policy != nil && opts.Policy.Docstrings != nil && opts.Policy.Docstrings.Enabled {
		r.Docstrings = docstrings.Generate(parsed)
	}
	if len(reasons) > 0 {
		r.State = review.StateIncomplete
		r.Verdict = review.VerdictUnknown
		r.IncompleteReasons = reasons
		return r
	}

	r.Verdict = review.VerdictClean
	for _, finding := range r.Findings {
		if finding.Severity == review.SeverityWarning || finding.Severity == review.SeverityError {
			r.Verdict = review.VerdictNeedsAttention
			break
		}
	}
	if opts.SupportVerifier != nil && len(reasons) == 0 {
		attachSupport(ctx, opts.SupportVerifier, &r, parsed)
	}
	return r
}

func failedResult(r review.Result, reason string) review.Result {
	r.State = review.StateFailed
	r.Verdict = review.VerdictUnknown
	r.IncompleteReasons = appendReason(r.IncompleteReasons, reason)
	if r.Findings == nil {
		r.Findings = []review.Finding{}
	}
	sortFindings(r.Findings)
	return r
}

func snapshotCoverage(snap *snapshot.Snapshot) review.Coverage {
	skipped := make([]review.SkippedFile, 0)
	for _, file := range snap.Files {
		if file.Skipped || file.Binary {
			reason := file.SkipReason
			if strings.TrimSpace(reason) == "" {
				if file.Binary {
					reason = "binary"
				} else {
					reason = "skipped"
				}
			}
			skipped = append(skipped, review.SkippedFile{Path: file.Path, Reason: reason})
		}
	}
	return review.Coverage{
		FilesSeen:     len(snap.Files),
		FilesAnalyzed: len(snap.Files) - len(skipped),
		Skipped:       skipped,
	}
}

func incompleteSnapshotCoverage(snap *snapshot.Snapshot) review.Coverage {
	skipped := make([]review.SkippedFile, 0, len(snap.Files))
	for _, file := range snap.Files {
		skipped = append(skipped, review.SkippedFile{
			Path:   file.Path,
			Reason: "snapshot_incomplete",
		})
	}
	return review.Coverage{FilesSeen: len(snap.Files), FilesAnalyzed: 0, Skipped: skipped}
}

func snapshotReasons(snap *snapshot.Snapshot) []string {
	reasons := make([]string, 0, len(snap.IncompleteReasons))
	for _, reason := range snap.IncompleteReasons {
		reasons = appendReason(reasons, reason)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "snapshot marked incomplete")
	}
	return reasons
}

func appendReason(reasons []string, reason string) []string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return reasons
	}
	if slices.Contains(reasons, reason) {
		return reasons
	}
	return append(reasons, reason)
}

func deriveRunID(snap *snapshot.Snapshot, providerID, policyRevision string, budgets Budgets, sarifInputs [][]byte, supportID string) string {
	h := sha256.New()
	ref := snap.Ref()
	parts := []string{
		"diffotter-run-v1", policyRevision, providerID,
		fmt.Sprintf("%d", budgets.MaxPatchBytes), fmt.Sprintf("%d", budgets.MaxFindings),
		ref.Source, string(ref.Mode), ref.Base, ref.Head,
		fmt.Sprintf("%t", ref.Unborn), ref.PatchDigest,
	}
	for _, sarifInput := range sarifInputs {
		if len(sarifInput) == 0 {
			continue
		}
		sum := sha256.Sum256(sarifInput)
		parts = append(parts, "sarif:"+hex.EncodeToString(sum[:]))
	}
	if supportID != "" {
		parts = append(parts, supportID)
	}
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(part), part)
	}
	return "run_" + hex.EncodeToString(h.Sum(nil)[:8])
}

// applySuppressions withholds findings matched by policy and findings below
// the effective profile/minSeverity threshold, recording why. Below-threshold
// findings move to suppressed rather than disappearing silently. Order is
// preserved so results stay deterministic.
func applySuppressions(findings []review.Finding, p *policy.Policy) ([]review.Finding, []review.SuppressedFinding) {
	threshold := "info"
	profileName := ""
	explicitMin := false
	if p != nil {
		threshold = p.EffectiveMinSeverity()
		profileName = p.Profile
		explicitMin = p.MinSeverity != ""
	}
	thresholdRank := severityRank(review.Severity(threshold))
	if p == nil || (len(p.Suppressions) == 0 && thresholdRank >= severityRank(review.SeverityInfo)) {
		return findings, nil
	}
	active := make([]review.Finding, 0, len(findings))
	var suppressed []review.SuppressedFinding
	for _, finding := range findings {
		filePath := ""
		if len(finding.Evidence) > 0 {
			filePath = finding.Evidence[0].Path
		}
		if rule, ok := p.Match(finding.Category, filePath); ok {
			suppressed = append(suppressed, review.SuppressedFinding{Finding: finding, Reason: rule.Reason})
			continue
		}
		if thresholdRank >= 0 && severityRank(finding.Severity) > thresholdRank {
			reason := fmt.Sprintf("below minimum severity (%s)", threshold)
			if profileName != "" && !explicitMin {
				reason = fmt.Sprintf("below %s profile minimum severity (%s)", profileName, threshold)
			}
			suppressed = append(suppressed, review.SuppressedFinding{Finding: finding, Reason: reason})
			continue
		}
		active = append(active, finding)
	}
	return active, suppressed
}

func applyCategoryFilter(findings []review.Finding, suppressed []review.SuppressedFinding, allowed []string) ([]review.Finding, []review.SuppressedFinding) {
	if len(allowed) == 0 {
		return findings, suppressed
	}
	active := make([]review.Finding, 0, len(findings))
	for _, f := range findings {
		if policy.CategoryAllowed(f.Category, allowed) {
			active = append(active, f)
			continue
		}
		suppressed = append(suppressed, review.SuppressedFinding{
			Finding: f,
			Reason:  fmt.Sprintf("filtered by reviewCategories setting (%s)", f.Category),
		})
	}
	return active, suppressed
}

// isNonFindingMessage recognizes unambiguous LLM zero-defect chatter such as
// "No violations" or "Earlier finding is now resolved" so it never pollutes
// review findings or triggers incomplete-coverage drops. Real defects starting
// with "No " (for example "No validation on user input") are never dropped.
func isNonFindingMessage(msg string) bool {
	norm := strings.ToLower(strings.Join(strings.Fields(msg), " "))
	norm = strings.TrimRight(norm, ".!;:")
	if norm == "" {
		return false
	}
	switch norm {
	case "no violation", "no violations", "no issue", "no issues",
		"no issues found", "no issue found", "no defects found",
		"no bugs found", "no problems found", "no actionable findings",
		"no actionable issues", "no changes needed", "no action needed",
		"no action required", "looks good", "looks good to me", "lgtm",
		"nothing to report", "all clear":
		return true
	}
	if len(norm) > 140 {
		return false
	}
	prefixes := []string{
		"no violation", "no violations",
		"no issue found", "no issues found",
		"no defect found", "no defects found",
		"no bug found", "no bugs found",
		"no problem found", "no problems found",
		"no security issues found", "no actionable finding",
		"earlier finding is now resolved", "previous finding is now resolved",
		"previously reported issue is resolved", "this finding is resolved",
		"this issue is already resolved",
	}
	for _, p := range prefixes {
		if !strings.HasPrefix(norm, p) {
			continue
		}
		rest := norm[len(p):]
		if rest == "" {
			return true
		}
		switch rest[0] {
		case ' ', ',', ':', '-', '(':
		default:
			continue
		}
		rest = strings.TrimSpace(rest)
		if rest == "" || restQualifiesAsChatter(rest) {
			return true
		}
	}
	return false
}

// restQualifiesAsChatter reports whether the text following a zero-defect
// prefix reads as filler ("found", "in this diff", "- handled above") rather
// than the head of a real defect ("check is bypassed when admin is true").
func restQualifiesAsChatter(rest string) bool {
	if rest == "" {
		return true
	}
	if rest[0] == ',' || rest[0] == ':' || rest[0] == '-' || rest[0] == '(' {
		return true
	}
	words := strings.Fields(rest)
	if len(words) == 0 {
		return true
	}
	switch strings.TrimRight(words[0], ",.:;!") {
	case "found", "detected", "reported", "identified", "observed",
		"in", "on", "for", "to", "here", "needed", "required",
		"were", "was", "are", "is", "have", "has", "remain", "remains",
		"remaining", "handled", "resolved":
		return true
	default:
		return false
	}
}

func validateCandidate(c Candidate, validator *anchorValidator) (review.Finding, string, bool) {
	severity := strings.TrimSpace(c.Severity)
	switch review.Severity(severity) {
	case review.SeverityInfo, review.SeverityWarning, review.SeverityError:
	default:
		return review.Finding{}, fmt.Sprintf("provider returned unsupported severity %q", severity), false
	}
	category := strings.TrimSpace(c.Category)
	if category == "" {
		return review.Finding{}, "provider finding is missing category", false
	}
	message := strings.TrimSpace(c.Message)
	if message == "" {
		return review.Finding{}, "provider finding is missing message", false
	}

	if len(c.Evidence) == 0 {
		return review.Finding{}, "", false
	}
	evidence := make([]review.Evidence, len(c.Evidence))
	for i, anchor := range c.Evidence {
		if !validator.valid(anchor) {
			return review.Finding{}, "", false
		}
		evidence[i] = anchor
	}
	finding := review.Finding{
		Severity: review.Severity(severity),
		Category: category,
		Message:  message,
		Evidence: evidence,
	}
	finding.ID = findingID("provider_", finding)
	return finding, "", true
}

func findingID(prefix string, finding review.Finding) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", finding.Severity, finding.Category, finding.Message, evidenceSignature(finding.Evidence))
	return prefix + hex.EncodeToString(h.Sum(nil)[:8])
}

func findingSignature(f review.Finding) string {
	payload := struct {
		Severity review.Severity
		Category string
		Message  string
		Evidence []review.Evidence
	}{
		Severity: f.Severity,
		Category: f.Category,
		Message:  f.Message,
		Evidence: f.Evidence,
	}
	encoded, _ := json.Marshal(payload)
	return string(encoded)
}

func evidenceSignature(evidence []review.Evidence) string {
	var b strings.Builder
	for _, anchor := range evidence {
		fmt.Fprintf(
			&b, "%d:%s|%s|%d|%d\x00",
			len(anchor.Path), anchor.Path, anchor.Side, anchor.StartLine, anchor.EndLine,
		)
	}
	return b.String()
}

func sortFindings(findings []review.Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := severityRank(findings[i].Severity), severityRank(findings[j].Severity)
		if ri != rj {
			return ri < rj
		}
		ai, aj := firstAnchor(findings[i]), firstAnchor(findings[j])
		if ai.Path != aj.Path {
			return ai.Path < aj.Path
		}
		if ai.Side != aj.Side {
			return ai.Side < aj.Side
		}
		if ai.StartLine != aj.StartLine {
			return ai.StartLine < aj.StartLine
		}
		if ai.EndLine != aj.EndLine {
			return ai.EndLine < aj.EndLine
		}
		return findings[i].ID < findings[j].ID
	})
}

func firstAnchor(f review.Finding) review.Evidence {
	if len(f.Evidence) == 0 {
		return review.Evidence{}
	}
	return f.Evidence[0]
}

func severityRank(severity review.Severity) int {
	switch severity {
	case review.SeverityError:
		return 0
	case review.SeverityWarning:
		return 1
	case review.SeverityInfo:
		return 2
	default:
		return 3
	}
}
