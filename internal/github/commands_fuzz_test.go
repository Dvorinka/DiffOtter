package github

import (
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func FuzzParseDiffOtterCommand(f *testing.F) {
	f.Add("/diffotter review")
	f.Add("@diffotter rerun")
	f.Add("/diffotter explain f20261224120000_0123456789abcdef")
	f.Add("/diffotter why abc_def-123")
	f.Add("/diffotter summarize")
	f.Add("```\n/diffotter review\n```")
	f.Add("/diffotter explain https://evil.example/x")
	f.Add("/diffotter explain $(rm -rf /)")
	f.Add("/diffotter summarize extra garbage")
	f.Add("/diffotter explain a b c")
	f.Add("\x00\x01\x02/diffotter review")
	f.Fuzz(func(t *testing.T, body string) {
		name, arg := ParseDiffOtterCommand(body)
		switch name {
		case "", forge.CommandReview, forge.CommandRerun, forge.CommandExplain, forge.CommandWhy, forge.CommandSummarize:
		default:
			t.Fatalf("unrecognized command name %q returned", name)
		}
		if arg != "" && !findingIDPattern.MatchString(arg) {
			t.Fatalf("argument %q escaped the bounded finding ID pattern", arg)
		}
		if (name == forge.CommandExplain || name == forge.CommandWhy) && arg == "" {
			t.Fatalf("command %q returned without a validated argument", name)
		}
		if (name == forge.CommandReview || name == forge.CommandRerun || name == forge.CommandSummarize) && arg != "" {
			t.Fatalf("command %q returned an unexpected argument %q", name, arg)
		}
		// The parsed event must stay consistent with the standalone parser.
		// Invalid UTF-8 is normalized by JSON encoding, so only compare
		// when the body round-trips exactly.
		if !utf8.ValidString(body) {
			return
		}
		payload, err := json.Marshal(map[string]any{
			"action":       "created",
			"installation": map[string]any{"id": 7},
			"repository":   map[string]any{"id": 99, "full_name": "octo/api"},
			"issue": map[string]any{
				"number": 12, "state": "open",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/o/r/pulls/12"},
			},
			"comment": map[string]any{"id": 55, "body": body, "author_association": "MEMBER"},
			"sender":  map[string]any{"login": "alice", "type": "User"},
		})
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		event, err := ParseIssueCommentEvent(payload)
		if err != nil {
			t.Fatalf("ParseIssueCommentEvent: %v", err)
		}
		if event.Command != name || event.CommandArg != arg {
			t.Fatalf("event command (%q, %q) != parser (%q, %q)", event.Command, event.CommandArg, name, arg)
		}
	})
}
