package verify

import (
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	r := NewRedactor()
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"bearer token", "Authorization: Bearer abc123def456ghi789", "Bearer " + Redacted},
		{"aws key", "AKIAIOSFODNN7EXAMPLE", Redacted},
		{"github token", "ghp_abcdefghijklmnopqrstuvwxyz1234567890", Redacted},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", Redacted},
		{"password assignment", "password=hunter2secret", "password=" + Redacted},
		{"api key assignment", "api_key: sk-1234567890abcdef", "api_key: " + Redacted},
		{"clean text", "hello world", "hello world"},
		{"pem key", "-----BEGIN PRIVATE KEY-----\nMIIBOgIBAAJBAKj\n-----END PRIVATE KEY-----", Redacted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := r.Redact(tc.input)
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("Redact(%q) = %q, want containing %q", tc.input, got, tc.want)
			}
			if strings.Contains(got, "abc123def456ghi789") || strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") ||
				strings.Contains(got, "ghp_abcdefghijklmnopqrstuvwxyz1234567890") ||
				strings.Contains(got, "hunter2secret") || strings.Contains(got, "sk-1234567890abcdef") {
				t.Fatalf("Redact(%q) = %q still contains secret", tc.input, got)
			}
		})
	}
}

func TestRedactEnvValues(t *testing.T) {
	old := environ
	defer func() { environ = old }()
	environ = func() []string {
		return []string{
			"DIFFOTTER_API_KEY=supersecretkey123",
			"MY_TOKEN=tok_abcdefgh12345",
			"PATH=/usr/bin",
			"NORMAL_VAR=visible",
		}
	}
	r := NewRedactor()
	got := r.Redact("key is supersecretkey123 and token tok_abcdefgh12345 but PATH=/usr/bin and NORMAL_VAR=visible")
	if strings.Contains(got, "supersecretkey123") {
		t.Fatal("env secret value not redacted")
	}
	if strings.Contains(got, "tok_abcdefgh12345") {
		t.Fatal("env token value not redacted")
	}
	if !strings.Contains(got, "/usr/bin") {
		t.Fatal("non-sensitive env value should not be redacted")
	}
	if !strings.Contains(got, "visible") {
		t.Fatal("non-sensitive env value should not be redacted")
	}
}

func TestRedactBytesBounded(t *testing.T) {
	r := NewRedactor()
	data := strings.Repeat("a", 200)
	got := r.RedactBytes([]byte(data), 100)
	if len(got) > 100+len(Redacted) {
		t.Fatalf("RedactBytes exceeded bound: %d", len(got))
	}
}
