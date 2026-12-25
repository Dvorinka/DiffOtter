package cli

import (
	"strings"
	"testing"
)

func TestCompletionScriptsAndInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		shell string
		want  string
	}{
		{"bash", "_diffotter()"},
		{"zsh", "#compdef diffotter"},
		{"fish", "complete -c diffotter"},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			var out, errOut strings.Builder
			code := Run([]string{"completion", tc.shell}, &out, &errOut)
			if code != 0 {
				t.Fatalf("completion %s exit=%d stderr=%s", tc.shell, code, errOut.String())
			}
			if !strings.Contains(out.String(), tc.want) || !strings.Contains(out.String(), "retention") {
				t.Fatalf("completion %s missing expected content: %s", tc.shell, out.String())
			}
			if !strings.Contains(out.String(), "local-command") || !strings.Contains(out.String(), "local-command-timeout") || !strings.Contains(out.String(), "sarif-in") {
				t.Fatalf("completion %s missing local-command/sarif-in flags: %s", tc.shell, out.String())
			}
			if strings.Contains(strings.ToLower(out.String()), "mi"+"ra") {
				t.Fatalf("completion %s still mentions removed provider: %s", tc.shell, out.String())
			}
		})
	}

	var out, errOut strings.Builder
	if code := Run([]string{"completion", "powershell"}, &out, &errOut); code != 2 {
		t.Fatalf("unsupported shell exit=%d, want 2", code)
	}
	if code := Run([]string{"completion"}, &out, &errOut); code != 2 {
		t.Fatalf("missing shell arg exit=%d, want 2", code)
	}
}
