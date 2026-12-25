package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// TestEffectivePolicyWithStoredOverridesPrecedence verifies that stored
// workspace and repository overrides (R30-18 studio) layer on top of the
// operator policy through the shared hierarchy semantics, before learned
// rules, so saved studio settings affect future reviews.
func TestEffectivePolicyWithStoredOverridesPrecedence(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()

	ws := &store.Workspace{Name: "ov-ws"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 1, ProviderRepository: "p1",
		Owner: "acme", Name: "api", FullName: "acme/api",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("create repository: %v", err)
	}
	otherRepo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 1, ProviderRepository: "p2",
		Owner: "acme", Name: "other", FullName: "acme/other",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, otherRepo); err != nil {
		t.Fatalf("create other repository: %v", err)
	}

	base, err := policy.Parse([]byte(`{"schemaVersion":1,"profile":"chill","failOn":"warning","suggestions":{"enabled":true}}`))
	if err != nil {
		t.Fatal(err)
	}

	// Without overrides the operator policy passes through unchanged.
	eff, src := effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, repo.ID, base, "policy")
	if eff != base || src != "policy" {
		t.Fatalf("no overrides: eff=%p src=%q, want base %p and policy", eff, src, base)
	}

	// Workspace override layers on top through ResolveHierarchy semantics.
	if _, err := pgStore.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID: ws.ID,
		Policy:      []byte(`{"schemaVersion":1,"profile":"quiet"}`),
		UpdatedBy:   "alice",
	}); err != nil {
		t.Fatalf("set workspace override: %v", err)
	}
	eff, src = effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, repo.ID, base, "policy")
	if src != "policy+override" {
		t.Fatalf("src = %q, want policy+override", src)
	}
	if eff.Profile != "quiet" {
		t.Fatalf("profile = %q, want workspace override quiet", eff.Profile)
	}
	// The workspace profile names its own thresholds per hierarchy semantics.
	if eff.EffectiveFailOn() != "error" {
		t.Fatalf("failOn = %q, want quiet profile default error", eff.EffectiveFailOn())
	}
	// Whole-block fields not set by the override still come from the operator layer.
	if eff.Suggestions == nil || !eff.Suggestions.Enabled {
		t.Fatalf("suggestions = %+v, want operator layer block preserved", eff.Suggestions)
	}

	// Repository override wins above the workspace override for its repository.
	if _, err := pgStore.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID:  ws.ID,
		RepositoryID: repo.ID,
		Policy:       []byte(`{"schemaVersion":1,"minSeverity":"error","output":{"tone":"terse"}}`),
		UpdatedBy:    "bob",
	}); err != nil {
		t.Fatalf("set repository override: %v", err)
	}
	eff, _ = effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, repo.ID, base, "policy")
	if eff.MinSeverity != "error" {
		t.Fatalf("minSeverity = %q, want repository override error", eff.MinSeverity)
	}
	if eff.Output == nil || eff.Output.Tone != "terse" {
		t.Fatalf("output = %+v, want repository override block", eff.Output)
	}
	if eff.Profile != "quiet" {
		t.Fatalf("profile = %q, want workspace layer value quiet", eff.Profile)
	}

	// The repository override does not leak into another repository.
	effOther, _ := effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, otherRepo.ID, base, "policy")
	if effOther.MinSeverity == "error" && effOther.Output != nil && effOther.Output.Tone == "terse" {
		t.Fatalf("repository override leaked into another repository: %+v", effOther)
	}
	if effOther.Profile != "quiet" {
		t.Fatalf("other repo profile = %q, want workspace layer quiet", effOther.Profile)
	}

	// Learned rules still apply after the stored overrides.
	if _, err := pgStore.CreateLearnedRule(ctx, &store.LearnedRule{
		WorkspaceID: ws.ID, Category: "debug-leftover", PathPattern: "*.gen.go",
		Reason: "generated file", Status: store.LearnedRuleApproved, ProposedBy: "alice",
	}); err != nil {
		t.Fatalf("create learned rule: %v", err)
	}
	// Approve it (CreateLearnedRule stores the given status; ensure approved).
	rules, err := pgStore.ListLearnedRules(ctx, ws.ID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("learned rules = %+v err=%v", rules, err)
	}
	if rules[0].Status != store.LearnedRuleApproved {
		if _, err := pgStore.UpdateLearnedRuleStatus(ctx, rules[0].ID, store.LearnedRuleApproved, "alice"); err != nil {
			t.Fatalf("approve learned rule: %v", err)
		}
	}
	eff, src = effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, repo.ID, base, "policy")
	if !strings.HasSuffix(src, "+learned") {
		t.Fatalf("src = %q, want learned suffix", src)
	}
	found := false
	for _, s := range eff.Suppressions {
		if s.Category == "debug-leftover" && strings.Contains(s.Reason, "learned rule") {
			found = true
		}
	}
	if !found {
		t.Fatalf("learned suppression missing after overrides: %+v", eff.Suppressions)
	}
	// Override settings survive the learned-rules merge.
	if eff.Profile != "quiet" || eff.MinSeverity != "error" {
		t.Fatalf("override settings lost after learned merge: %+v", eff)
	}

	// A stored row that fails strict policy parsing is skipped defensively
	// (studio writes are validated, so this only guards corrupt rows).
	if _, err := pgStore.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID:  ws.ID,
		RepositoryID: otherRepo.ID,
		Policy:       []byte(`{"schemaVersion":99}`),
		UpdatedBy:    "mallory",
	}); err != nil {
		t.Fatalf("set corrupt override: %v", err)
	}
	effCorrupt, srcCorrupt := effectivePolicyWithLearnedRules(ctx, pgStore, ws.ID, otherRepo.ID, base, "policy")
	if srcCorrupt != "policy+override+learned" && srcCorrupt != "policy+override" {
		// The workspace override still applies; the corrupt repository row is skipped.
		if !strings.HasPrefix(srcCorrupt, "policy+override") {
			t.Fatalf("src = %q, want override prefix with corrupt row skipped", srcCorrupt)
		}
	}
	if effCorrupt.Profile != "quiet" {
		t.Fatalf("profile = %q, want workspace layer quiet with corrupt repo row skipped", effCorrupt.Profile)
	}
	if effCorrupt.SchemaVersion == 99 {
		t.Fatalf("corrupt override was applied: %+v", effCorrupt)
	}
}
