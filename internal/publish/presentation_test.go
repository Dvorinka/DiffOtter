package publish

import "testing"

func TestNaturalizeCountsAndEscapeLinks(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1 error finding(s)", "1 error finding"},
		{"2 sensitive path(s) touched", "2 sensitive paths touched"},
		{"1 security-sensitive path(s)", "1 security-sensitive path"},
		{"3 code file(s) changed", "3 code files changed"},
		{"0 test file(s)", "0 test files"},
		{"1 database/SQL file(s)", "1 database/SQL file"},
		{"2 CI workflow file(s)", "2 CI workflow files"},
		{"no counts here", "no counts here"},
	}
	for _, tc := range cases {
		if got := naturalizeCounts(tc.in); got != tc.want {
			t.Errorf("naturalizeCounts(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"https://evil.example/a", "https&#58;//evil.example/a"},
		{"http://x", "http&#58;//x"},
		{"www.evil.example", "www&#46;evil.example"},
		{"@octocat", "&#64;octocat"},
		{"| table | pipe", "\\| table \\| pipe"},
		{"[x](https://evil.example)", "\\[x\\](https&#58;//evil.example)"},
	} {
		if got := escapeMarkdownText(tc.in); got != tc.want {
			t.Errorf("escapeMarkdownText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
