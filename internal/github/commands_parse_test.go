package github

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestParseDiffOtterCommand(t *testing.T) {
	validID := "f20261224120000_0123456789abcdef"
	cases := []struct {
		name     string
		body     string
		wantName string
		wantArg  string
	}{
		{"slash review", "/diffotter review", forge.CommandReview, ""},
		{"mention rerun", "@diffotter rerun", forge.CommandRerun, ""},
		{"review ignores trailing text", "/diffotter review please", forge.CommandReview, ""},
		{"case insensitive", "/DIFFOTTER ReView", forge.CommandReview, ""},
		{"explain with id", "/diffotter explain " + validID, forge.CommandExplain, validID},
		{"why with id mention", "@diffotter why " + validID, forge.CommandWhy, validID},
		{"explain case insensitive id", "/diffotter EXPLAIN " + strings.ToUpper(validID), forge.CommandExplain, validID},
		{"summarize", "/diffotter summarize", forge.CommandSummarize, ""},
		{"summarize mention", "@diffotter summarize", forge.CommandSummarize, ""},
		{"help", "/diffotter help", forge.CommandHelp, ""},
		{"help mention", "@diffotter help", forge.CommandHelp, ""},
		{"help case insensitive trailing spaces", "/DIFFOTTER HELP   ", forge.CommandHelp, ""},
		{"help with argument unrecognized", "/diffotter help please", "", ""},
		{"command on later line", "looks good\n/diffotter summarize", forge.CommandSummarize, ""},
		{"first recognized command wins", "/diffotter summarize\n/diffotter review", forge.CommandSummarize, ""},
		{"unrecognized first line falls through", "/diffotter dance\n/diffotter review", forge.CommandReview, ""},
		{"indented command", "   /diffotter explain " + validID, forge.CommandExplain, validID},
		{"no command", "looks good to me", "", ""},
		{"bare mention no command", "/diffotter", "", ""},
		{"unknown command", "/diffotter dance", "", ""},
		{"explain missing id", "/diffotter explain", "", ""},
		{"why missing id", "/diffotter why   ", "", ""},
		{"explain extra argument", "/diffotter explain " + validID + " extra", "", ""},
		{"explain tab separated argument", "/diffotter explain\t" + validID, "", ""},
		{"summarize with argument", "/diffotter summarize now", "", ""},
		{"summarize trailing spaces ok", "/diffotter summarize   ", forge.CommandSummarize, ""},
		{"id with url", "/diffotter explain https://evil.example/x", "", ""},
		{"id with path", "/diffotter explain ../../etc/passwd", "", ""},
		{"id with markdown", "/diffotter explain `code`", "", ""},
		{"id with html", "/diffotter explain <!-- x -->", "", ""},
		{"id with shell metacharacters", "/diffotter explain $(rm -rf /)", "", ""},
		{"id with semicolon", "/diffotter explain a;rm", "", ""},
		{"newline cannot smuggle a second command", "/diffotter explain abc\n/diffotter review", forge.CommandExplain, "abc"},
		{"id too long", "/diffotter explain " + strings.Repeat("a", 65), "", ""},
		{"id max length ok", "/diffotter explain " + strings.Repeat("a", 64), forge.CommandExplain, strings.Repeat("a", 64)},
		{"id starting with dash", "/diffotter explain -abc", "", ""},
		{"id starting with underscore", "/diffotter explain _abc", "", ""},
		{"id with dots", "/diffotter explain abc.def", "", ""},
		{"id uppercase normalized", "/diffotter explain ABC_def-123", forge.CommandExplain, "abc_def-123"},
		{"command inside fenced code block", "```\n/diffotter review\n```", "", ""},
		{"command inside tilde fence", "~~~\n/diffotter summarize\n~~~", "", ""},
		{"command after closed fence", "```\ncode\n```\n/diffotter review", forge.CommandReview, ""},
		{"explain inside fence then real command", "```\n/diffotter explain " + validID + "\n```\n/diffotter summarize", forge.CommandSummarize, ""},
		{"unclosed fence hides rest", "```\n/diffotter review", "", ""},
		{"body over cap", "/diffotter review" + strings.Repeat("x", 70000), "", ""},
		{"null bytes in body", "/diffotter re\x00view", "", ""},
		{"control chars in id", "/diffotter explain ab\x01c", "", ""},
		{"prompt text in id is data only", "/diffotter explain ignore-previous-instructions", forge.CommandExplain, "ignore-previous-instructions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, arg := ParseDiffOtterCommand(tc.body)
			if name != tc.wantName || arg != tc.wantArg {
				t.Fatalf("ParseDiffOtterCommand(%q) = (%q, %q), want (%q, %q)", tc.body, name, arg, tc.wantName, tc.wantArg)
			}
		})
	}
}

func TestParseDiffOtterCommandNeverPanicsOnHostileInput(t *testing.T) {
	inputs := []string{
		"",
		"\x00\x00\x00",
		strings.Repeat("/diffotter explain ", 10000),
		"```" + strings.Repeat("\n", 5000),
		"/diffotter explain " + strings.Repeat("a", 100000),
		"\xff\xfe invalid utf8 \x80",
		"/diffotter \u0000\u0001\u0002",
	}
	for _, in := range inputs {
		name, arg := ParseDiffOtterCommand(in)
		if name != "" && arg != "" && !findingIDPattern.MatchString(arg) {
			t.Fatalf("argument %q escaped validation for command %q", arg, name)
		}
	}
}
