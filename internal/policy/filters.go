package policy

import (
	"path"
	"strings"
)

// ParseCategoryList splits comma- or newline-delimited category tokens into a
// normalized, deduplicated lowercase slice.
func ParseCategoryList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		t := strings.ToLower(strings.TrimSpace(p))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// CategoryAllowed reports whether findingCategory matches any allowed token or
// category group. An empty allowed slice permits every category.
func CategoryAllowed(findingCategory string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(findingCategory))
	for _, raw := range allowed {
		tok := strings.ToLower(strings.TrimSpace(raw))
		if tok == "" {
			continue
		}
		if tok == "all" || tok == "*" || tok == cat {
			return true
		}
		if categoryMatchesGroup(cat, tok) {
			return true
		}
	}
	return false
}

func categoryMatchesGroup(cat, group string) bool {
	switch group {
	case "bugs", "bug":
		switch cat {
		case "bugs", "bug", "correctness", "reliability", "concurrency", "database", "timeout", "debug-leftover", "merge-conflict", "logic", "error-handling":
			return true
		}
	case "security":
		if strings.HasPrefix(cat, "sarif:") {
			return true
		}
		switch cat {
		case "security", "secret", "supply-chain", "auth", "xss", "sqli", "ssrf":
			return true
		}
	case "performance", "perf":
		switch cat {
		case "performance", "perf", "latency", "memory":
			return true
		}
	case "maintainability", "style":
		switch cat {
		case "maintainability", "style", "readability", "complexity", "docs", "documentation":
			return true
		}
	case "testing", "test", "tests":
		switch cat {
		case "testing", "test", "tests", "ci":
			return true
		}
	case "api":
		switch cat {
		case "api", "contract", "schema":
			return true
		}
	}
	return false
}

// AuthorFilterConfig configures PR author filtering from runtime settings.
type AuthorFilterConfig struct {
	Mode string // all | exclude | include
	List string
}

// EvaluateAuthorFilter checks whether a PR authored by author should be
// reviewed under cfg.
func EvaluateAuthorFilter(author string, cfg AuthorFilterConfig) (bool, string) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" || mode == "all" {
		return true, ""
	}
	normAuthor := normalizeHandle(author)
	patterns := normalizeHandleList(cfg.List)
	matched := false
	for _, pat := range patterns {
		if normAuthor == "" {
			continue
		}
		if normAuthor == pat {
			matched = true
			break
		}
		if matchAuthorPattern(pat, normAuthor) {
			matched = true
			break
		}
	}
	switch mode {
	case "exclude":
		if matched {
			return false, "pr author excluded by prAuthorFilterMode=exclude"
		}
		return true, ""
	case "include":
		if len(patterns) == 0 {
			return false, "pr author filter allowlist is empty"
		}
		if matched {
			return true, ""
		}
		return false, "pr author not in prAuthorFilterList"
	default:
		return false, "unsupported prAuthorFilterMode"
	}
}

// matchAuthorPattern matches exact globs including literal "[bot]" suffixes
// without treating square brackets in GitHub bot handles as character classes.
func matchAuthorPattern(pat, handle string) bool {
	if strings.Contains(pat, "[bot]") {
		escaped := strings.ReplaceAll(pat, "[bot]", `\[bot\]`)
		if ok, err := path.Match(escaped, handle); err == nil && ok {
			return true
		}
	}
	ok, err := path.Match(pat, handle)
	return err == nil && ok
}

func normalizeHandle(raw string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "@")
}

func normalizeHandleList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		h := normalizeHandle(p)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

// RepoScopeInput holds facts for evaluating reviewEveryRepository.
type RepoScopeInput struct {
	RepositorySelection   string
	RepositoryActive      bool
	InstallationActive    bool
	ReviewEveryRepository bool
	ExplicitlySelected    bool
}

// EvaluateRepositoryScope decides whether an incoming repository event is in
// review scope. Inactive installations or repositories always fail closed.
func EvaluateRepositoryScope(in RepoScopeInput) (bool, string) {
	if !in.InstallationActive {
		return false, "installation_not_active"
	}
	if !in.RepositoryActive {
		return false, "repository_not_active"
	}
	if in.ReviewEveryRepository {
		return true, "review_every_repository"
	}
	if in.ExplicitlySelected || in.RepositorySelection == "all" {
		return true, "repository_selected"
	}
	return false, "repository_not_selected"
}

// MatchPathGlob matches a repository-relative POSIX path against a glob
// pattern supporting * and ** segments. Unsafe patterns (absolute paths, ..,
// backslashes) always return false.
func MatchPathGlob(pattern, relPath string) bool {
	pat := strings.TrimSpace(pattern)
	p := strings.TrimSpace(relPath)
	if pat == "" || p == "" {
		return false
	}
	if strings.HasPrefix(pat, "/") || strings.Contains(pat, "..") || strings.Contains(pat, "\\") {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	pat = path.Clean(pat)
	p = path.Clean(p)
	if strings.HasPrefix(p, "..") {
		return false
	}
	if !strings.Contains(pat, "**") {
		if ok, err := path.Match(pat, p); err == nil && ok {
			return true
		}
		// Match basename for simple patterns without slashes such as "*.sql".
		if !strings.Contains(pat, "/") {
			if ok, err := path.Match(pat, path.Base(p)); err == nil && ok {
				return true
			}
		}
		return false
	}
	return matchDoublestar(strings.Split(pat, "/"), strings.Split(p, "/"))
}

func matchDoublestar(patParts, pathParts []string) bool {
	if len(patParts) == 0 {
		return len(pathParts) == 0
	}
	if patParts[0] == "**" {
		// Match zero segments or consume one path segment and retry.
		if matchDoublestar(patParts[1:], pathParts) {
			return true
		}
		return len(pathParts) > 0 && matchDoublestar(patParts, pathParts[1:])
	}
	if len(pathParts) == 0 {
		return false
	}
	ok, err := path.Match(patParts[0], pathParts[0])
	if err != nil || !ok {
		return false
	}
	return matchDoublestar(patParts[1:], pathParts[1:])
}
