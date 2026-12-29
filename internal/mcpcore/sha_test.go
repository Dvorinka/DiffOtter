package mcpcore

import "testing"

func TestSHAPatternAcceptsSHA1AndSHA256(t *testing.T) {
	sha1 := "0123456789abcdef0123456789abcdef01234567"
	sha256 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if !shaPattern.MatchString(sha1) {
		t.Fatalf("expected 40-char SHA-1 accepted")
	}
	if !shaPattern.MatchString(sha256) {
		t.Fatalf("expected 64-char SHA-256 accepted")
	}
	bad := []string{
		"",
		"01234567",
		sha1[:39],
		sha1 + "0",
		sha256[:63],
		sha256 + "0",
		"0123456789ABCDEF0123456789abcdef01234567",
		"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz",
	}
	for _, s := range bad {
		if shaPattern.MatchString(s) {
			t.Errorf("expected %q rejected by shaPattern", s)
		}
	}
}
