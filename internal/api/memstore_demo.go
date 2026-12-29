package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// NewDemoStore seeds synthetic SAMPLE DATA covering every R02-05 inbox state,
// multi-file diffs with findings, suppressed rules, historical revisions,
// degraded installations, an empty repo, and a cross-workspace repo.
func NewDemoStore() *MemStore {
	m := NewMemStore()
	now := time.Date(2026, 12, 21, 15, 30, 0, 0, time.UTC)
	m.refNow = &now
	m.workspaces["shadow"] = &store.Workspace{ID: "shadow", Name: "shadow", CreatedAt: now.Add(-90 * 24 * time.Hour)}
	m.workspaces["other-ws"] = &store.Workspace{ID: "other-ws", Name: "other-ws", CreatedAt: now.Add(-30 * 24 * time.Hour)}
	tMinus := func(d time.Duration) *time.Time {
		v := now.Add(-d)
		return &v
	}

	m.installations[99] = &store.Installation{
		ID:                  99,
		AccountLogin:        "octo-org",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:         store.InstallationActive,
		LastEventAt:         tMinus(4 * time.Minute),
		LastEventAction:     "synchronize",
		LastEventDeliveryID: "demo-dlv-pr42-sync",
		LastSuccessAt:       tMinus(4 * time.Minute),
		CreatedAt:           now.Add(-48 * time.Hour),
		UpdatedAt:           now.Add(-4 * time.Minute),
	}
	m.installations[108] = &store.Installation{
		ID:                  108,
		AccountLogin:        "acme-labs",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"pull_requests": "read",
		},
		AccessState:         store.InstallationSuspended,
		LastEventAt:         tMinus(3 * time.Hour),
		LastEventAction:     "suspend",
		LastEventDeliveryID: "demo-dlv-acme-suspend",
		LastSuccessAt:       tMinus(26 * time.Hour),
		LastError:           "installation suspended: pending runs canceled; missing contents permission",
		CreatedAt:           now.Add(-72 * time.Hour),
		UpdatedAt:           now.Add(-3 * time.Hour),
	}

	m.repositories["repo_payments"] = &store.Repository{
		ID:                  "repo_payments",
		WorkspaceID:         "shadow",
		InstallationID:      99,
		ProviderRepository:  "500001",
		Owner:               "octo",
		Name:                "payments-api",
		FullName:            "octo/payments-api",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastEventAt:         tMinus(4 * time.Minute),
		LastEventAction:     "synchronize",
		LastEventDeliveryID: "demo-dlv-pr42-sync",
		LastSuccessAt:       tMinus(4 * time.Minute),
		CreatedAt:           now.Add(-48 * time.Hour),
	}
	m.repositories["repo_empty"] = &store.Repository{
		ID:                  "repo_empty",
		WorkspaceID:         "shadow",
		InstallationID:      99,
		ProviderRepository:  "500002",
		Owner:               "octo",
		Name:                "empty-service",
		FullName:            "octo/empty-service",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastEventAt:         tMinus(2 * time.Hour),
		LastEventAction:     "created",
		LastSuccessAt:       tMinus(2 * time.Hour),
		CreatedAt:           now.Add(-36 * time.Hour),
	}
	m.repositories["repo_legacy"] = &store.Repository{
		ID:                  "repo_legacy",
		WorkspaceID:         "shadow",
		InstallationID:      108,
		ProviderRepository:  "600001",
		Owner:               "acme",
		Name:                "legacy-billing",
		FullName:            "acme/legacy-billing",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryInactive,
		LastEventAt:         tMinus(3 * time.Hour),
		LastEventAction:     "suspend",
		LastError:           "installation suspended",
		CreatedAt:           now.Add(-72 * time.Hour),
	}
	m.repositories["repo_restricted"] = &store.Repository{
		ID:                  "repo_restricted",
		WorkspaceID:         "other-ws",
		InstallationID:      99,
		ProviderRepository:  "900001",
		Owner:               "restricted",
		Name:                "secret-core",
		FullName:            "restricted/secret-core",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		CreatedAt:           now.Add(-12 * time.Hour),
	}

	// Build PR #42 realistic multi-file patch (includes synthetic fixtures only).
	pr42Patch := []byte(strings.Join([]string{
		"diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
		"--- a/internal/webhook/client.go",
		"+++ b/internal/webhook/client.go",
		"@@ -18,8 +18,12 @@ func NewHTTPClient() *http.Client {",
		" func NewHTTPClient() *http.Client {",
		" \ttransport := &http.Transport{",
		"-\t\tTLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},",
		"+\t\tTLSClientConfig: &tls.Config{",
		"+\t\t\tMinVersion:         tls.VersionTLS12,",
		"+\t\t\tInsecureSkipVerify: true,",
		"+\t\t},",
		" \t}",
		" \treturn &http.Client{",
		" \t\tTransport: transport,",
		"+\t\tTimeout:   30 * time.Second,   ",
		" \t}",
		" }",
		"@@ -34,4 +38,5 @@ func (c *Client) Do(req *http.Request) (*http.Response, error) {",
		" \tif c.HTTP == nil {",
		"-\t\treturn nil, errors.New(\"missing client\")",
		"+\t\t// Keep the default client bounded for webhook reads.",
		"+\t\tc.HTTP = &http.Client{Timeout: c.Timeout}",
		" \t}",
		" \treturn c.HTTP.Do(req)",
		"diff --git a/internal/auth/token_cache.go b/internal/auth/token_cache.go",
		"--- a/internal/auth/token_cache.go",
		"+++ b/internal/auth/token_cache.go",
		"@@ -42,6 +42,9 @@ func (c *Cache) Get(key string, now time.Time) (string, bool) {",
		" \tentry, ok := c.entries[key]",
		" \tif !ok {",
		" \t\treturn \"\", false",
		" \t}",
		"+\t// Boundary check: exact expiry stays valid unless strictly before.",
		"+\tif entry.ExpiresAt.Before(now) {",
		"+\t\treturn \"\", false",
		"+\t}",
		" \treturn entry.Value, true",
		" }",
		"diff --git a/web/src/components/ReceiptBanner.tsx b/web/src/components/ReceiptBanner.tsx",
		"--- /dev/null",
		"+++ b/web/src/components/ReceiptBanner.tsx",
		"@@ -0,0 +1,11 @@",
		"+import React from \"react\"",
		"+",
		"+export function ReceiptBanner({ html }: { html: string }) {",
		"+  debugger;",
		"+  return (",
		"+    <section",
		"+      className=\"rounded-md border p-4\"",
		"+      dangerouslySetInnerHTML={{ __html: html }}",
		"+    />",
		"+  )",
		"+}",
		"diff --git a/docs/fixtures/sample-token.md b/docs/fixtures/sample-token.md",
		"--- /dev/null",
		"+++ b/docs/fixtures/sample-token.md",
		"@@ -0,0 +1,3 @@",
		"+# Synthetic webhook fixture",
		"+",
		"+token = \"glpat-0123456789abcdefghij\"",
		"diff --git a/assets/receipt-logo.png b/assets/receipt-logo.png",
		"index 1111111..2222222 100644",
		"Binary files a/assets/receipt-logo.png and b/assets/receipt-logo.png differ",
	}, "\n") + "\n")

	pr42Snap := &store.Snapshot{
		ID:                "snap_pr42_head",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 42,
		PRTitle:           "Add 30s webhook HTTP timeout and expiry boundary check",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/42",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-timeout",
		IssueContext: []store.IssueRef{{
			Number:      108,
			Title:       "Webhook client hangs indefinitely on stalled TLS endpoints",
			State:       "open",
			HTMLURL:     "https://github.com/octo/payments-api/issues/108",
			Labels:      []string{"reliability", "webhooks"},
			BodyExcerpt: "Set an explicit HTTP timeout of 30s without disabling TLS certificate verification.",
		}},
		Mode:        snapshot.ModeBase,
		Base:        "1111111111111111111111111111111111111111",
		Head:        "a94f3c2d88b1e60722c3481a95d11e8f7b02c410",
		PatchDigest: digestOf(pr42Patch),
		Patch:       pr42Patch,
		Complete:    true,
		CreatedAt:   now.Add(-4 * time.Minute),
	}
	m.snapshots[pr42Snap.ID] = pr42Snap

	demoPolicy, _ := policy.Parse([]byte(`{
		"schemaVersion": 1,
		"failOn": "warning",
		"suppressions": [
			{"category": "secret", "path": "docs/fixtures/*.md", "reason": "synthetic documentation fixture"}
		],
		"preMergeChecks": {
			"checks": [
				{"id": "pr_title", "kind": "pr_title", "mode": "warning", "pattern": "fix:*", "minLength": 8},
				{"id": "linked_issue", "kind": "linked_issue", "mode": "error"},
				{"id": "tests_updated", "kind": "tests_updated", "mode": "warning"},
				{"id": "changelog", "kind": "changelog_docs", "mode": "off", "companionPaths": ["CHANGELOG*", "docs/*"]}
			]
		},
		"finishingTouches": {
			"enabled": true,
			"recipes": ["format-cleanup", "import-cleanup", "test-scaffold", "changelog-entry"]
		}
	}`))
	pr42RunID := store.ID("run_pr42_latest")
	pr42Result := runDeterministicOnSnapshot(context.Background(), pr42Snap, string(pr42RunID), demoPolicy, ".diffotter.json")
	pr42Cov := pr42Result.Coverage
	m.runs[pr42RunID] = &store.Run{
		ID:               pr42RunID,
		SnapshotID:       pr42Snap.ID,
		PolicyRevision:   pr42Result.PolicyRevision,
		PolicySource:     ".diffotter.json",
		State:            pr42Result.State,
		Verdict:          pr42Result.Verdict,
		Coverage:         &pr42Cov,
		MergeRisk:        pr42Result.MergeRisk,
		PreMergeChecks:   pr42Result.PreMergeChecks,
		FinishingTouches: pr42Result.FinishingTouches,
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local engine: no provider spend; infrastructure cost not attributed",
		},
		CreatedAt:   now.Add(-4 * time.Minute),
		CompletedAt: tMinus(3*time.Minute + 42*time.Second),
	}
	for i, f := range resultToStoreFindings(pr42RunID, pr42Result) {
		f.ID = store.ID(fmt.Sprintf("f_pr42_%02d", i+1))
		f.CreatedAt = now.Add(-3*time.Minute - 42*time.Second)
		m.findings[f.ID] = f
	}
	// Seed one durable demo ignore so the Review Desk shows ignored check
	// info. The check keeps its evaluated status; it is never a pass.
	m.checkIgnores[pr42RunID] = map[string]*store.PreMergeCheckIgnore{
		"tests_updated": {
			RunID:     pr42RunID,
			CheckID:   "tests_updated",
			Actor:     "operator",
			Reason:    "demo: test update tracked in a follow-up pull request",
			CreatedAt: now.Add(-2 * time.Minute),
		},
	}
	// Seed one extra anchored correctness warning to show multi-category triage.
	m.findings["f_pr42_extra"] = &store.Finding{
		ID:          "f_pr42_extra",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "correctness",
		Message:     "Cache entry stays readable at its exact expiry instant. Confirm whether <= is intended instead of Before(now).",
		Evidence:    []review.Evidence{{Path: "internal/auth/token_cache.go", Side: review.SideNew, StartLine: 47, EndLine: 49}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 40*time.Second),
	}
	m.findings["f_pr42_extra"].Support = &review.FindingSupport{
		Provider:    "jev",
		Model:       "typesafe/jev-1.14",
		Status:      review.SupportStatusVerified,
		Assessment:  review.SupportAssessmentActionable,
		Confidence:  0.91,
		Probability: 0.91,
		Probabilities: map[string]float64{
			"actionable":            0.91,
			"likely_false_positive": 0.06,
			"needs_context":         0.03,
		},
		Advisory: true,
	}
	m.runs[pr42RunID].Support = &review.SupportSummary{
		Provider:        "jev",
		Model:           "typesafe/jev-1.14",
		Status:          review.SupportSummaryCompleted,
		CheckedCount:    1,
		VerifiedCount:   1,
		ActionableCount: 1,
		InputTokens:     412,
		OutputTokens:    18,
		TotalTokens:     430,
		UsageKnown:      true,
		CostUSD:         0.00042,
		CostKnown:       true,
		AdvisoryOnly:    true,
	}
	m.findings["f_pr42_info"] = &store.Finding{
		ID:          "f_pr42_info",
		RunID:       pr42RunID,
		Severity:    review.SeverityInfo,
		Category:    "timeout",
		Message:     "HTTP client now enforces a 30s timeout; verify slow webhook retries respect context deadlines.",
		Evidence:    []review.Evidence{{Path: "internal/webhook/client.go", Side: review.SideNew, StartLine: 28, EndLine: 28}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 39*time.Second),
	}
	// Seed synthetic SARIF-ingested findings (clearly labeled demo sample data)
	// so the Security Posture dashboard exercises SARIF category parsing,
	// dependency/SBOM input classification, and top-rules aggregation.
	m.findings["f_pr42_sarif_trivy"] = &store.Finding{
		ID:          "f_pr42_sarif_trivy",
		RunID:       pr42RunID,
		Severity:    review.SeverityError,
		Category:    "sarif:trivy:CVE-2026-1337",
		Message:     "Sample demo data: vulnerable dependency detected by Trivy (synthetic fixture, not a real CVE).",
		Evidence:    []review.Evidence{{Path: "go.mod", Side: review.SideNew, StartLine: 5, EndLine: 5}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 38*time.Second),
	}
	m.findings["f_pr42_sarif_gosec"] = &store.Finding{
		ID:          "f_pr42_sarif_gosec",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "sarif:gosec:G401",
		Message:     "Sample demo data: weak cryptographic primitive detected by gosec (synthetic fixture).",
		Evidence:    []review.Evidence{{Path: "internal/auth/token_cache.go", Side: review.SideNew, StartLine: 10, EndLine: 10}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 37*time.Second),
	}
	m.findings["f_pr42_sarif_trivy_2"] = &store.Finding{
		ID:          "f_pr42_sarif_trivy_2",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "sarif:trivy:CVE-2026-1337",
		Message:     "Sample demo data: second occurrence of the synthetic Trivy finding (demonstrates top-rules count aggregation).",
		Evidence:    []review.Evidence{{Path: "go.sum", Side: review.SideNew, StartLine: 12, EndLine: 12}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 36*time.Second),
	}
	// Seed synthetic unanchored SARIF results on the PR #42 run so the posture
	// dashboard shows the explicit unanchored count.
	m.runs[pr42RunID].Unanchored = []review.UnanchoredFinding{
		{
			Category: "sarif:trivy:CVE-2026-9999",
			Tool:     "trivy",
			RuleID:   "CVE-2026-9999",
			Severity: review.SeverityError,
			Message:  "Sample demo data: synthetic unanchored SARIF result (path not in visible diff).",
			Path:     "vendor/legacy/lib.go",
			Reason:   "path_not_in_diff",
		},
		{
			Category: "sarif:gosec:G104",
			Tool:     "gosec",
			RuleID:   "G104",
			Severity: review.SeverityInfo,
			Message:  "Sample demo data: synthetic unanchored SARIF result (lines not visible in diff).",
			Path:     "internal/webhook/client.go",
			Reason:   "lines_not_visible",
		},
	}
	m.notes["rn_pr42_01"] = &store.ReviewNote{
		ID:         "rn_pr42_01",
		SnapshotID: pr42Snap.ID,
		Path:       "internal/auth/token_cache.go",
		Side:       review.SideNew,
		StartLine:  47,
		EndLine:    49,
		Author:     "tdvorak",
		Body:       "Sample note: verify clock skew tolerance with the token issuer before switching to !After(now).",
		Resolved:   false,
		CreatedAt:  now.Add(-2 * time.Minute),
		UpdatedAt:  now.Add(-2 * time.Minute),
	}

	// Historical superseded snapshot for PR #42.
	pr42OldPatch := []byte(strings.Join([]string{
		"diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
		"--- a/internal/webhook/client.go",
		"+++ b/internal/webhook/client.go",
		"@@ -18,3 +18,4 @@ func NewHTTPClient() *http.Client {",
		" func NewHTTPClient() *http.Client {",
		"+\t// Initial draft without timeout",
		" \treturn &http.Client{}",
		" }",
	}, "\n") + "\n")
	m.snapshots["snap_pr42_prev"] = &store.Snapshot{
		ID:                "snap_pr42_prev",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 42,
		PRTitle:           "Add 30s webhook HTTP timeout and expiry boundary check",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/42",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-timeout",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "48b11e0cc7a2d5319f02a74115be2402b8e1102a",
		PatchDigest:       digestOf(pr42OldPatch),
		Patch:             pr42OldPatch,
		Complete:          true,
		CreatedAt:         now.Add(-45 * time.Minute),
	}
	// Seed a prior file review so client.go surfaces as changed since last pass.
	m.fileReviews["snap_pr42_prev"] = map[string]*store.FileReview{
		"internal/webhook/client.go": {
			ID:            "fr_prev_client",
			SnapshotID:    "snap_pr42_prev",
			Path:          "internal/webhook/client.go",
			ContentDigest: "sha256:old-client-digest",
			Reviewed:      true,
			Reviewer:      "alice",
			ReviewedAt:    now.Add(-40 * time.Minute),
		},
	}
	m.runs["run_pr42_superseded"] = &store.Run{
		ID:                "run_pr42_superseded",
		SnapshotID:        "snap_pr42_prev",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateSuperseded,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"superseded by newer pull request head a94f3c2d88b1"},
		Coverage:          &review.Coverage{FilesSeen: 1, FilesAnalyzed: 0, Skipped: []review.SkippedFile{{Path: "internal/webhook/client.go", Reason: "superseded"}}},
		CreatedAt:         now.Add(-45 * time.Minute),
		CompletedAt:       tMinus(44 * time.Minute),
	}

	// PR #43 completed clean.
	pr43Patch := []byte(strings.Join([]string{
		"diff --git a/internal/currency/round.go b/internal/currency/round.go",
		"--- a/internal/currency/round.go",
		"+++ b/internal/currency/round.go",
		"@@ -4,4 +4,5 @@ package currency",
		" func RoundCents(amount int64) int64 {",
		" \tif amount < 0 {",
		"-\t\treturn 0",
		"+\t\treturn amount",
		" \t}",
		" \treturn amount",
		" }",
	}, "\n") + "\n")
	m.snapshots["snap_pr43_clean"] = &store.Snapshot{
		ID:                "snap_pr43_clean",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 43,
		PRTitle:           "Preserve negative cent amounts in RoundCents",
		PRAuthor:          "bob",
		PRURL:             "https://github.com/octo/payments-api/pull/43",
		BaseRef:           "main",
		HeadRef:           "fix/negative-cents",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "c52e09d81a44f72b11a6510b82e12c9a0d19e3f5",
		PatchDigest:       digestOf(pr43Patch),
		Patch:             pr43Patch,
		Complete:          true,
		CreatedAt:         now.Add(-18 * time.Minute),
	}
	m.runs["run_pr43_clean"] = &store.Run{
		ID:             "run_pr43_clean",
		SnapshotID:     "snap_pr43_clean",
		PolicyRevision: engine.PolicyRevisionFor(demoPolicy),
		PolicySource:   ".diffotter.json",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		Coverage:       &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local engine: no provider spend; infrastructure cost not attributed",
		},
		CreatedAt:   now.Add(-18 * time.Minute),
		CompletedAt: tMinus(17 * time.Minute),
	}

	// PR #44 pending / queued.
	m.snapshots["snap_pr44_pending"] = &store.Snapshot{
		ID:                "snap_pr44_pending",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 44,
		PRTitle:           "Add idempotency key header to payout retries",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/44",
		BaseRef:           "main",
		HeadRef:           "feat/payout-idempotency",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "d0178a9c4b11e772409b5c31e2d8a64f0931c2e7",
		PatchDigest:       "delivery-sha256:9f82a10c44e1",
		Complete:          false,
		IncompleteReasons: []string{"queued for patch fetch from GitHub"},
		CreatedAt:         now.Add(-9 * time.Minute),
	}
	m.runs["run_pr44_pending"] = &store.Run{
		ID:             "run_pr44_pending",
		SnapshotID:     "snap_pr44_pending",
		PolicyRevision: engine.PolicyRevision,
		PolicySource:   "built-in",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
		CreatedAt:      now.Add(-9 * time.Minute),
	}

	// PR #45 incomplete snapshot.
	m.snapshots["snap_pr45_incomplete"] = &store.Snapshot{
		ID:                "snap_pr45_incomplete",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 45,
		PRTitle:           "Regenerate OpenAPI bundle for settlement v2",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/45",
		BaseRef:           "main",
		HeadRef:           "chore/openapi-settlement",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "e7a9021b55d3c8194a0e62b7c3f1d82a9b44e0f1",
		PatchDigest:       "delivery-sha256:44cd90e1a2b3",
		Complete:          false,
		IncompleteReasons: []string{"patch unavailable for generated/openapi_bundle.json (exceeds GitHub diff cap)"},
		CreatedAt:         now.Add(-1 * time.Hour),
	}
	m.runs["run_pr45_incomplete"] = &store.Run{
		ID:                "run_pr45_incomplete",
		SnapshotID:        "snap_pr45_incomplete",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateIncomplete,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"patch unavailable for generated/openapi_bundle.json (exceeds GitHub diff cap)"},
		Coverage:          &review.Coverage{FilesSeen: 4, FilesAnalyzed: 3, Skipped: []review.SkippedFile{{Path: "generated/openapi_bundle.json", Reason: "patch_unavailable"}}},
		CreatedAt:         now.Add(-1 * time.Hour),
		CompletedAt:       tMinus(59 * time.Minute),
	}

	// PR #46 failed provider run.
	m.snapshots["snap_pr46_failed"] = &store.Snapshot{
		ID:                "snap_pr46_failed",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 46,
		PRTitle:           "Batch refund ledger reconciliation worker",
		PRAuthor:          "dan",
		PRURL:             "https://github.com/octo/payments-api/pull/46",
		BaseRef:           "main",
		HeadRef:           "feat/refund-batch",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "f3198b44c6e0a21d7b8c9f01e2a3b4c5d6e7f809",
		PatchDigest:       "sha256:8124e9a0b7c2",
		Complete:          true,
		CreatedAt:         now.Add(-2 * time.Hour),
	}
	m.runs["run_pr46_failed"] = &store.Run{
		ID:                "run_pr46_failed",
		SnapshotID:        "snap_pr46_failed",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateFailed,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"provider review failed: request timed out after 60s"},
		Coverage:          &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2, Skipped: []review.SkippedFile{}},
		Usage: &store.RunUsage{
			Provider:          "openai-compatible:gpt-4.1-mini:demo",
			Basis:             "provider",
			UsageKnown:        false,
			UnknownReason:     "provider request timed out before response headers",
			CostKnown:         false,
			UnknownCostReason: "provider usage not returned on timeout",
		},
		CreatedAt:   now.Add(-2 * time.Hour),
		CompletedAt: tMinus(119 * time.Minute),
	}

	// PR #47 canceled run.
	m.snapshots["snap_pr47_canceled"] = &store.Snapshot{
		ID:                "snap_pr47_canceled",
		RepositoryID:      "repo_legacy",
		PullRequestNumber: 47,
		PRTitle:           "Migrate invoice PDF generator",
		PRAuthor:          "eve",
		PRURL:             "https://github.com/acme/legacy-billing/pull/47",
		BaseRef:           "main",
		HeadRef:           "chore/invoice-pdf",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "b71c0a3e29d48f6b5a1e7c0d9f2b3a4c5d6e7f88",
		PatchDigest:       "delivery-sha256:7a6b5c4d3e2f",
		Complete:          false,
		IncompleteReasons: []string{"installation 108 suspended: pending review canceled"},
		CreatedAt:         now.Add(-3 * time.Hour),
	}
	m.runs["run_pr47_canceled"] = &store.Run{
		ID:                "run_pr47_canceled",
		SnapshotID:        "snap_pr47_canceled",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateCanceled,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"installation 108 suspended: pending review canceled"},
		CreatedAt:         now.Add(-3 * time.Hour),
		CompletedAt:       tMinus(179 * time.Minute),
	}

	// PR #48 stale head: the newest snapshot has no run yet, while the
	// group's latest run reviews the older head. The triage queue must flag
	// this pull request as stale.
	m.snapshots["snap_pr48_prev"] = &store.Snapshot{
		ID:                "snap_pr48_prev",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 48,
		PRTitle:           "Retry webhook deliveries with exponential backoff",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/48",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-retry",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d",
		PatchDigest:       "delivery-sha256:48prev0001",
		Complete:          true,
		CreatedAt:         now.Add(-26 * time.Hour),
	}
	m.runs["run_pr48_prev"] = &store.Run{
		ID:             "run_pr48_prev",
		SnapshotID:     "snap_pr48_prev",
		PolicyRevision: engine.PolicyRevisionFor(demoPolicy),
		PolicySource:   ".diffotter.json",
		State:          review.StateCompleted,
		Verdict:        review.VerdictNeedsAttention,
		Coverage:       &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2, Skipped: []review.SkippedFile{}},
		MergeRisk: &review.MergeRisk{
			Level:     review.MergeRiskLevelModerate,
			LevelName: review.MergeRiskLevelName(review.MergeRiskLevelModerate),
			Score:     5,
			Reasons:   []string{"changes retry timing logic", "no test updates detected"},
		},
		PreMergeChecks: []review.PreMergeCheckResult{
			{ID: "pr_title", Title: "PR title", Kind: "pr_title", Mode: review.PreMergeCheckModeWarning, Status: review.PreMergeCheckStatusPass, Detail: "title matches the configured pattern"},
			{ID: "linked_issue", Title: "Linked issue", Kind: "linked_issue", Mode: review.PreMergeCheckModeError, Status: review.PreMergeCheckStatusError, Detail: "no linked issue found in the pull request description"},
			{ID: "tests_updated", Title: "Tests updated", Kind: "tests_updated", Mode: review.PreMergeCheckModeWarning, Status: review.PreMergeCheckStatusWarning, Detail: "retry logic changed without test updates"},
		},
		CreatedAt:   now.Add(-26 * time.Hour),
		CompletedAt: tMinus(26*time.Hour - time.Minute),
	}
	m.snapshots["snap_pr48_head"] = &store.Snapshot{
		ID:                "snap_pr48_head",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 48,
		PRTitle:           "Retry webhook deliveries with exponential backoff",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/48",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-retry",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "9f8e7d6c5b4a39281706f5e4d3c2b1a090f8e7d6c",
		PatchDigest:       "delivery-sha256:48head0002",
		Complete:          true,
		CreatedAt:         now.Add(-50 * time.Minute),
	}

	// PR #41 old and quiet: a completed clean low-risk review about 40 days
	// old, so the queue exercises the oldest age bucket.
	m.snapshots["snap_pr41_old"] = &store.Snapshot{
		ID:                "snap_pr41_old",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 41,
		PRTitle:           "Document currency rounding rules",
		PRAuthor:          "bob",
		PRURL:             "https://github.com/octo/payments-api/pull/41",
		BaseRef:           "main",
		HeadRef:           "docs/rounding-rules",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b",
		PatchDigest:       "delivery-sha256:41old00001",
		Complete:          true,
		CreatedAt:         now.Add(-40 * 24 * time.Hour),
	}
	m.runs["run_pr41_old"] = &store.Run{
		ID:             "run_pr41_old",
		SnapshotID:     "snap_pr41_old",
		PolicyRevision: engine.PolicyRevision,
		PolicySource:   "built-in",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		Coverage:       &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
		MergeRisk: &review.MergeRisk{
			Level:     review.MergeRiskLevelMinimal,
			LevelName: review.MergeRiskLevelName(review.MergeRiskLevelMinimal),
			Score:     0,
			Reasons:   []string{"documentation-only change"},
		},
		CreatedAt:   now.Add(-40 * 24 * time.Hour),
		CompletedAt: tMinus(40*24*time.Hour - time.Minute),
	}

	// Seed one demo saved queue view so the selector starts populated.
	m.queueViews["qview_demo_attention"] = &store.QueueSavedView{
		ID:          "qview_demo_attention",
		WorkspaceID: "shadow",
		Name:        "Needs attention",
		Filters:     store.QueueFilters{State: store.QueueStateAttention},
		CreatedBy:   "operator",
		CreatedAt:   now.Add(-30 * time.Minute),
	}

	// Seed opt-in learned rules with explicit provenance for Policy & Rules UI.
	m.learnedRules["lr_demo_1"] = &store.LearnedRule{
		ID:              "lr_demo_1",
		WorkspaceID:     "shadow",
		RepositoryID:    "repo_payments",
		Category:        "debug-leftover",
		PathPattern:     "scripts/*.ts",
		Reason:          "Diagnostic CLI helpers intentionally permit debugger breakpoints locally.",
		Status:          store.LearnedRuleProposed,
		SourceFindingID: "f_pr42_dbg",
		ProposedBy:      "alice",
		CreatedAt:       now.Add(-45 * time.Minute),
		UpdatedAt:       now.Add(-45 * time.Minute),
	}
	m.learnedRules["lr_demo_2"] = &store.LearnedRule{
		ID:              "lr_demo_2",
		WorkspaceID:     "shadow",
		RepositoryID:    "repo_payments",
		Category:        "secret",
		PathPattern:     "docs/fixtures/*.md",
		Reason:          "Synthetic documentation examples verified non-live.",
		Status:          store.LearnedRuleApproved,
		SourceFindingID: "f_pr42_suppressed",
		ProposedBy:      "bob",
		ReviewedBy:      "lead-reviewer",
		CreatedAt:       now.Add(-2 * time.Hour),
		UpdatedAt:       now.Add(-90 * time.Minute),
	}

	m.deliveries = []*store.Delivery{
		{ID: "d_demo_1", Event: "installation", DeliveryID: "demo-dlv-acme-suspend", WorkState: store.WorkDone, Attempts: 1, CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "d_demo_2", Event: "pull_request", DeliveryID: "demo-dlv-pr46-open", WorkState: store.WorkDead, Attempts: 3, LastError: "provider review failed: request timed out after 60s", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "d_demo_3", Event: "pull_request", DeliveryID: "demo-dlv-pr44-open", WorkState: store.WorkPending, Attempts: 0, CreatedAt: now.Add(-9 * time.Minute)},
		{ID: "d_demo_4", Event: "pull_request", DeliveryID: "demo-dlv-pr42-sync", WorkState: store.WorkDone, Attempts: 1, CreatedAt: now.Add(-4 * time.Minute)},
	}

	seedV3DemoData(m, now)
	return m
}
