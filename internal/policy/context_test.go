package policy

import (
	"strings"
	"testing"
)

func TestParseContextPolicyValid(t *testing.T) {
	p, err := Parse([]byte(`{
		"schemaVersion": 1,
		"failOn": "warning",
		"context": {
			"repositories": [
				{"repository": "octo/shared-lib", "files": ["README.md", "docs/usage.md"]},
				{"repository": "octo/nested/group/project", "files": ["go.mod"]}
			]
		}
	}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Context == nil || len(p.Context.Repositories) != 2 {
		t.Fatalf("Parse() context = %+v", p.Context)
	}
	if p.Context.Repositories[0].Repository != "octo/shared-lib" {
		t.Fatalf("repository = %q", p.Context.Repositories[0].Repository)
	}
	if len(p.Context.Repositories[0].Files) != 2 {
		t.Fatalf("files = %v", p.Context.Repositories[0].Files)
	}
}

func TestParseWithoutContextUnchanged(t *testing.T) {
	p, err := Parse([]byte(`{"schemaVersion":1,"failOn":"warning"}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Context != nil {
		t.Fatalf("context = %+v, want nil for existing configs", p.Context)
	}
}

func TestParseRejectsInvalidContext(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"too many repositories", `{"schemaVersion":1,"context":{"repositories":[
			{"repository":"a/b","files":["x"]},
			{"repository":"a/c","files":["x"]},
			{"repository":"a/d","files":["x"]},
			{"repository":"a/e","files":["x"]}]}}`, "limit 3"},
		{"missing repository", `{"schemaVersion":1,"context":{"repositories":[{"files":["x"]}]}}`, "is required"},
		{"absolute repository", `{"schemaVersion":1,"context":{"repositories":[{"repository":"/a/b","files":["x"]}]}}`, "must not start or end with /"},
		{"trailing slash repository", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b/","files":["x"]}]}}`, "must not start or end with /"},
		{"parent segment repository", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/../b","files":["x"]}]}}`, "segments"},
		{"empty segment repository", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a//b","files":["x"]}]}}`, "segments"},
		{"whitespace repository", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a b/c","files":["x"]}]}}`, "whitespace"},
		{"duplicate repository", `{"schemaVersion":1,"context":{"repositories":[
			{"repository":"a/b","files":["x"]},
			{"repository":"a/b","files":["y"]}]}}`, "duplicated"},
		{"missing files", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b"}]}}`, "files is required"},
		{"too many files", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":[
			"f1","f2","f3","f4","f5","f6","f7","f8","f9"]}]}}`, "limit 8"},
		{"absolute file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["/etc/passwd"]}]}}`, "repository-relative"},
		{"parent segment file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["../secret"]}]}}`, "segments"},
		{"dot segment file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["./x"]}]}}`, "segments"},
		{"glob file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["docs/*.md"]}]}}`, "not a glob pattern"},
		{"backslash file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["a\\b"]}]}}`, "backslashes"},
		{"directory file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["docs/"]}]}}`, "not a directory"},
		{"duplicate file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["x","x"]}]}}`, "duplicated"},
		{"control character file", `{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["a\b"]}]}}`, "control characters"},
		{"unknown context key", `{"schemaVersion":1,"context":{"repositories":[],"secret":"x"}}`, "unknown field"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestContextRepositoryNameProblem(t *testing.T) {
	valid := []string{"octo/repo", "group/subgroup/project", "a/b/c/d"}
	for _, name := range valid {
		if problem := contextRepositoryNameProblem(name); problem != "" {
			t.Errorf("contextRepositoryNameProblem(%q) = %q, want empty", name, problem)
		}
	}
	invalid := []string{"", "/a/b", "a/b/", "a//b", "a/./b", "a/../b", "a b/c", "a\\b/c", strings.Repeat("a", MaxContextNameBytes+1)}
	for _, name := range invalid {
		if problem := contextRepositoryNameProblem(name); problem == "" {
			t.Errorf("contextRepositoryNameProblem(%q) = empty, want problem", name)
		}
	}
}

func TestContextFilePathProblem(t *testing.T) {
	valid := []string{"README.md", "docs/usage.md", "src/deep/nested/file.go", "go.mod"}
	for _, file := range valid {
		if problem := contextFilePathProblem(file); problem != "" {
			t.Errorf("contextFilePathProblem(%q) = %q, want empty", file, problem)
		}
	}
	invalid := []string{"", "/abs", "a/../b", "a/./b", "a//b", "docs/", "a\\b", "docs/*.md", "a?b", "a[b", strings.Repeat("a", MaxContextNameBytes+1), "a\x00b", "a\x7fb"}
	for _, file := range invalid {
		if problem := contextFilePathProblem(file); problem == "" {
			t.Errorf("contextFilePathProblem(%q) = empty, want problem", file)
		}
	}
}

func TestContextRevisionChanges(t *testing.T) {
	withCtx, err := Parse([]byte(`{"schemaVersion":1,"context":{"repositories":[{"repository":"a/b","files":["x"]}]}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	withoutCtx, err := Parse([]byte(`{"schemaVersion":1}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if withCtx.Revision() == withoutCtx.Revision() {
		t.Fatalf("context must change the policy revision")
	}
}
