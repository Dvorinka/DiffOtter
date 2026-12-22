package patch

import "testing"

func FuzzParse(f *testing.F) {
	f.Add([]byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"))
	f.Add([]byte("Binary files a/img.png and b/img.png differ\n"))
	f.Add([]byte(""))
	f.Add([]byte("@@ -0,0 +1,2 @@\n+line1\n+line2\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		files := Parse(data)
		for _, file := range files {
			_ = file.HasNewRange(1, 2)
			_ = file.HasOldRange(1, 2)
		}
	})
}
