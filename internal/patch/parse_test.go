package patch

import (
	"reflect"
	"testing"
)

func TestParseModifiedFileWithCRLFAndNoNewlineMarker(t *testing.T) {
	data := "diff --git a/a.txt b/a.txt\r\n" +
		"index 1111111..2222222 100644\r\n" +
		"--- a/a.txt\r\n" +
		"+++ b/a.txt\r\n" +
		"@@ -1,3 +1,4 @@\r\n" +
		" keep\r\n" +
		"-old\r\n" +
		"+new\r\n" +
		"+\r\n" +
		" tail\r\n" +
		"\\ No newline at end of file\r\n"

	got := Parse([]byte(data))
	want := []File{{
		Path:    "a.txt",
		OldPath: "a.txt",
		Deleted: 1,
		Added: []Line{
			{Number: 2, Text: "new"},
			{Number: 3, Text: ""},
		},
		Hunks: []Hunk{{
			Header:   "@@ -1,3 +1,4 @@",
			OldStart: 1,
			OldCount: 3,
			NewStart: 1,
			NewCount: 4,
			Lines: []HunkLine{
				{Kind: "context", OldLine: 1, NewLine: 1, Text: "keep"},
				{Kind: "delete", OldLine: 2, Text: "old"},
				{Kind: "add", NewLine: 2, Text: "new"},
				{Kind: "add", NewLine: 3, Text: ""},
				{Kind: "context", OldLine: 3, NewLine: 4, Text: "tail"},
			},
		}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestParseAddedDeletedBinaryAndRename(t *testing.T) {
	data := "diff --git a/new.txt b/new.txt\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/new.txt\n" +
		"@@ -0,0 +1,2 @@\n" +
		"+one\n" +
		"+two\n" +
		"diff --git a/gone.txt b/gone.txt\n" +
		"deleted file mode 100644\n" +
		"--- a/gone.txt\n" +
		"+++ /dev/null\n" +
		"@@ -1,2 +0,0 @@\n" +
		"-one\n" +
		"-two\n" +
		"diff --git a/old name.txt b/new name.txt\n" +
		"similarity index 80%\n" +
		"rename from old name.txt\n" +
		"rename to new name.txt\n" +
		"--- a/old name.txt\n" +
		"+++ b/new name.txt\n" +
		"@@ -10,2 +10,2 @@\n" +
		" keep\n" +
		"-before\n" +
		"+after\n" +
		"diff --git a/logo.png b/logo.png\n" +
		"index 1111111..2222222 100644\n" +
		"Binary files a/logo.png and b/logo.png differ\n"

	got := Parse([]byte(data))
	if len(got) != 4 {
		t.Fatalf("got %d files, want 4: %+v", len(got), got)
	}
	if got[0].Path != "new.txt" || got[0].OldPath != "" {
		t.Fatalf("added paths = %q/%q", got[0].Path, got[0].OldPath)
	}
	if !reflect.DeepEqual(got[0].Added, []Line{{Number: 1, Text: "one"}, {Number: 2, Text: "two"}}) {
		t.Fatalf("added lines = %+v", got[0].Added)
	}
	if !got[0].HasNewRange(1, 2) || got[0].HasOldRange(1, 1) {
		t.Fatalf("added range checks: new=%v old=%v", got[0].HasNewRange(1, 2), got[0].HasOldRange(1, 1))
	}
	if got[1].Path != "" || got[1].OldPath != "gone.txt" || len(got[1].Added) != 0 {
		t.Fatalf("deleted file = %+v", got[1])
	}
	if !got[1].HasOldRange(1, 2) || got[1].HasNewRange(1, 1) {
		t.Fatalf("deleted range checks")
	}
	if got[2].OldPath != "old name.txt" || got[2].Path != "new name.txt" {
		t.Fatalf("rename paths = %q -> %q", got[2].OldPath, got[2].Path)
	}
	if !got[2].HasNewRange(11, 11) || !got[2].HasOldRange(11, 11) {
		t.Fatalf("rename hunk range not visible")
	}
	if got[2].HasNewRange(10, 13) {
		t.Fatalf("rename range extended beyond hunk")
	}
	if got[3].Path != "" || got[3].OldPath != "" || !got[3].Binary || got[3].BinaryPath != "logo.png" || len(got[3].Added) != 0 {
		t.Fatalf("binary entry = %+v", got[3])
	}
}

func TestParseQuotedPathsAndMultipleHunks(t *testing.T) {
	data := "diff --git \"a/tab\\tname\" \"b/tab\\tname\"\n" +
		"--- \"a/tab\\tname\"\n" +
		"+++ \"b/tab\\tname\"\n" +
		"@@ -1 +1 @@\n" +
		"-old\n" +
		"+new\n" +
		"@@ -40,2 +40,3 @@ func keep() {\n" +
		" ctx\n" +
		"+added\n" +
		"+line\n" +
		" end\n"

	got := Parse([]byte(data))
	if len(got) != 1 {
		t.Fatalf("got %d files, want 1", len(got))
	}
	file := got[0]
	if file.OldPath != "tab\tname" || file.Path != "tab\tname" {
		t.Fatalf("quoted paths decoded to %q -> %q", file.OldPath, file.Path)
	}
	if len(file.Hunks) != 2 {
		t.Fatalf("hunks = %+v", file.Hunks)
	}
	if !reflect.DeepEqual(file.Added, []Line{
		{Number: 1, Text: "new"},
		{Number: 41, Text: "added"},
		{Number: 42, Text: "line"},
	}) {
		t.Fatalf("added = %+v", file.Added)
	}
	if !file.HasNewRange(40, 42) || file.HasNewRange(2, 2) || file.HasOldRange(42, 42) {
		t.Fatalf("multi-hunk range checks failed")
	}
}

func TestUnquoteGitPathEscapes(t *testing.T) {
	got, err := unquoteGitPath(`"caf\303\251\\dir\"\n\a\b\f\r\t\v"`)
	if err != nil {
		t.Fatal(err)
	}
	want := "caf\xc3\xa9\\dir\"\n\a\b\f\r\t\v"
	if got != want {
		t.Fatalf("unquote = %q, want %q", got, want)
	}
	for _, bad := range []string{"plain", `"unterminated`, `"bad\q"`, `"trail\`} {
		if _, err := unquoteGitPath(bad); err == nil {
			t.Fatalf("unquoteGitPath(%q) succeeded, want error", bad)
		}
	}
}

func TestParseIgnoresHeaderLikeAddedContentAndBlankHunkLines(t *testing.T) {
	data := "diff --git a/doc.md b/doc.md\n" +
		"--- a/doc.md\n" +
		"+++ b/doc.md\n" +
		"@@ -1,2 +1,3 @@\n" +
		" title\n" +
		"+diff --git a/fake b/fake\n" +
		"+@@ -9 +9 @@\n" +
		" end\n"

	got := Parse([]byte(data))
	if len(got) != 1 {
		t.Fatalf("got %d files, want 1: %+v", len(got), got)
	}
	if len(got[0].Added) != 2 {
		t.Fatalf("added = %+v", got[0].Added)
	}
	if got[0].Added[0].Text != "diff --git a/fake b/fake" || got[0].Added[1].Text != "@@ -9 +9 @@" {
		t.Fatalf("header-like added content parsed incorrectly: %+v", got[0].Added)
	}
}

func TestParseEmptyAndModeOnlyPatch(t *testing.T) {
	if got := Parse(nil); len(got) != 0 {
		t.Fatalf("empty patch parsed as %+v", got)
	}
	data := "diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n"
	got := Parse([]byte(data))
	if len(got) != 1 || len(got[0].Hunks) != 0 || len(got[0].Added) != 0 {
		t.Fatalf("mode-only patch = %+v", got)
	}
}

func TestParseHeaderPathsWithTrailingTab(t *testing.T) {
	data := "diff --git a/dir with space/a.txt b/dir with space/a.txt\n" +
		"index 1111111..2222222 100644\n" +
		"--- a/dir with space/a.txt\t\n" +
		"+++ b/dir with space/a.txt\t\n" +
		"@@ -1 +1 @@\n" +
		"-old\n" +
		"+new\n"
	got := Parse([]byte(data))
	if len(got) != 1 || got[0].Path != "dir with space/a.txt" || got[0].OldPath != "dir with space/a.txt" {
		t.Fatalf("Parse() = %+v", got)
	}
	if !got[0].HasNewRange(1, 1) || len(got[0].Added) != 1 || got[0].Added[0].Text != "new" {
		t.Fatalf("added lines = %+v", got[0].Added)
	}
}
