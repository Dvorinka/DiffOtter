package cli

import (
	"strings"
	"testing"
	"time"
)

// The primary API key must never be sent to a different fallback endpoint:
// buildOpenAIProvider is the shared root for review, worker, and eval.
func TestBuildOpenAIProviderFallbackKeyRules(t *testing.T) {
	primary := "https://primary.example.test/v1/chat/completions"
	other := "https://fallback.example.test/v1/chat/completions"
	lan := "http://10.0.0.160:8317/v1/chat/completions"

	// Cross-endpoint fallback without its own key: rejected, primary key set.
	if _, err := buildOpenAIProvider(primary, "m1", "primary-key", time.Second, false, []string{"m2"}, other, ""); err == nil || !strings.Contains(err.Error(), "FALLBACK_API_KEY") {
		t.Fatalf("cross-endpoint fallback without key accepted: err=%v", err)
	}
	// Cross-endpoint fallback reusing the primary key explicitly: rejected.
	if _, err := buildOpenAIProvider(primary, "m1", "primary-key", time.Second, false, []string{"m2"}, other, "primary-key"); err == nil || !strings.Contains(err.Error(), "must differ") {
		t.Fatalf("cross-endpoint fallback reusing primary key accepted: err=%v", err)
	}
	// Private-LAN fallback endpoint without its own key: rejected.
	if _, err := buildOpenAIProvider(primary, "m1", "primary-key", time.Second, true, []string{"m2"}, lan, ""); err == nil {
		t.Fatal("private-LAN fallback without own key accepted")
	}
	// Cross-endpoint fallback with its own distinct key: accepted.
	if _, err := buildOpenAIProvider(primary, "m1", "primary-key", time.Second, false, []string{"m2"}, other, "fallback-key"); err != nil {
		t.Fatalf("cross-endpoint fallback with own key rejected: %v", err)
	}
	// Same-endpoint fallback models reuse the primary key: accepted.
	if _, err := buildOpenAIProvider(primary, "m1", "primary-key", time.Second, false, []string{"m2"}, "", ""); err != nil {
		t.Fatalf("same-endpoint fallback rejected: %v", err)
	}
	// No primary key configured: cross-endpoint fallback without a key leaks
	// nothing and stays accepted (endpoint rules still apply).
	if _, err := buildOpenAIProvider(primary, "m1", "", time.Second, false, []string{"m2"}, other, ""); err != nil {
		t.Fatalf("keyless cross-endpoint fallback rejected: %v", err)
	}
}
