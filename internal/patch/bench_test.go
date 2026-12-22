package patch

import (
	"fmt"
	"strings"
	"testing"
)

func buildLargeSyntheticPatch(files, linesPerFile int) []byte {
	var b strings.Builder
	for f := 0; f < files; f++ {
		path := fmt.Sprintf("internal/pkg%02d/file%02d.go", f%10, f)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", path, path)
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", path)
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", linesPerFile)
		b.WriteString("+package pkg\n")
		for l := 2; l <= linesPerFile; l++ {
			if l%25 == 0 {
				fmt.Fprintf(&b, "+var v%d = \"value-%d\"\n", l, f)
			} else {
				fmt.Fprintf(&b, "+// line %d in file %d\n", l, f)
			}
		}
	}
	return []byte(b.String())
}

func BenchmarkParseLargePatch(b *testing.B) {
	raw := buildLargeSyntheticPatch(100, 100)
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parsed := Parse(raw)
		if len(parsed) != 100 {
			b.Fatalf("parsed %d files, want 100", len(parsed))
		}
	}
}
