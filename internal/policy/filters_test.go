package policy

import (
	"reflect"
	"testing"
)

func TestCategoryAllowed(t *testing.T) {
	if !CategoryAllowed("correctness", nil) {
		t.Fatal("empty filter should allow all categories")
	}
	if !CategoryAllowed("sarif:trivy:CVE-1", []string{"security"}) {
		t.Fatal("sarif category should map to security")
	}
	if !CategoryAllowed("correctness", []string{"bugs", "security"}) {
		t.Fatal("correctness should map to bugs")
	}
	if CategoryAllowed("maintainability", []string{"bugs", "security", "performance"}) {
		t.Fatal("maintainability should be filtered out")
	}
	if !CategoryAllowed("maintainability", []string{"all"}) {
		t.Fatal("all wildcard should permit every category")
	}
	parsed := ParseCategoryList("Bugs, security\nbugs, Performance")
	if !reflect.DeepEqual(parsed, []string{"bugs", "security", "performance"}) {
		t.Fatalf("ParseCategoryList = %v", parsed)
	}
}

func TestEvaluateAuthorFilter(t *testing.T) {
	if ok, _ := EvaluateAuthorFilter("alice", AuthorFilterConfig{Mode: "all"}); !ok {
		t.Fatal("all mode should permit")
	}
	if ok, reason := EvaluateAuthorFilter("dependabot[bot]", AuthorFilterConfig{Mode: "exclude", List: "*[bot],renovate"}); ok || reason == "" {
		t.Fatalf("expected bot excluded, got ok=%v reason=%q", ok, reason)
	}
	if ok, _ := EvaluateAuthorFilter("alice", AuthorFilterConfig{Mode: "exclude", List: "*[bot]"}); !ok {
		t.Fatal("non-matching author should pass exclude mode")
	}
	if ok, reason := EvaluateAuthorFilter("alice", AuthorFilterConfig{Mode: "include", List: ""}); ok || reason == "" {
		t.Fatalf("empty include list must fail closed, got ok=%v reason=%q", ok, reason)
	}
	if ok, _ := EvaluateAuthorFilter("@Alice", AuthorFilterConfig{Mode: "include", List: "alice,bob"}); !ok {
		t.Fatal("case-insensitive handle with @ should match include")
	}
	if ok, _ := EvaluateAuthorFilter("carol", AuthorFilterConfig{Mode: "include", List: "alice,bob"}); ok {
		t.Fatal("unlisted author must be rejected in include mode")
	}
	if ok, _ := EvaluateAuthorFilter("alice", AuthorFilterConfig{Mode: "invalid"}); ok {
		t.Fatal("invalid mode must fail closed")
	}
}

func TestEvaluateRepositoryScope(t *testing.T) {
	if ok, reason := EvaluateRepositoryScope(RepoScopeInput{InstallationActive: false, RepositoryActive: true, ReviewEveryRepository: true}); ok || reason != "installation_not_active" {
		t.Fatalf("inactive installation must fail closed: %v %q", ok, reason)
	}
	if ok, reason := EvaluateRepositoryScope(RepoScopeInput{InstallationActive: true, RepositoryActive: false, ReviewEveryRepository: true}); ok || reason != "repository_not_active" {
		t.Fatalf("inactive repo must fail closed: %v %q", ok, reason)
	}
	if ok, reason := EvaluateRepositoryScope(RepoScopeInput{InstallationActive: true, RepositoryActive: true, ReviewEveryRepository: true}); !ok || reason != "review_every_repository" {
		t.Fatalf("reviewEveryRepository should allow active repo: %v %q", ok, reason)
	}
	if ok, reason := EvaluateRepositoryScope(RepoScopeInput{InstallationActive: true, RepositoryActive: true, RepositorySelection: "selected"}); ok || reason != "repository_not_selected" {
		t.Fatalf("unselected repo must be skipped: %v %q", ok, reason)
	}
	if ok, _ := EvaluateRepositoryScope(RepoScopeInput{InstallationActive: true, RepositoryActive: true, RepositorySelection: "all"}); !ok {
		t.Fatal("all selection should be allowed")
	}
}

func TestMatchPathGlob(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"auth/**", "auth/oauth/login.go", true},
		{"auth/**", "internal/auth/login.go", false},
		{"*.sql", "db/migrations/001.sql", true},
		{"db/migrations/*.sql", "db/migrations/001.sql", true},
		{"**/migrations/*.sql", "services/a/migrations/001.sql", true},
		{"../etc/passwd", "etc/passwd", false},
		{"/abs/path.go", "abs/path.go", false},
		{"a\\b.go", "a/b.go", false},
	}
	for _, tc := range cases {
		if got := MatchPathGlob(tc.pattern, tc.path); got != tc.want {
			t.Errorf("MatchPathGlob(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}
