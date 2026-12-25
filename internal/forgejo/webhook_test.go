package forgejo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func signBody(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

const testPRPayload = `{
	"action": "opened",
	"number": 42,
	"repository": {"id": 99, "full_name": "owner/repo"},
	"pull_request": {
		"number": 42,
		"title": "Add feature",
		"body": "Fixes #7",
		"state": "open",
		"draft": false,
		"html_url": "https://forgejo.example.com/owner/repo/pulls/42",
		"user": {"login": "alice"},
		"base": {"ref": "main", "sha": "1111111111111111111111111111111111111111"},
		"head": {"ref": "feature", "sha": "2222222222222222222222222222222222222222"}
	},
	"sender": {"login": "alice"}
}`

func newForgejoRequest(secret []byte, event, deliveryID, body string, signatureHeader string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, event)
	req.Header.Set(DeliveryHeader, deliveryID)
	sig := signBody(secret, []byte(body))
	switch signatureHeader {
	case SignatureHeader:
		req.Header.Set(SignatureHeader, sig)
	case GiteaSignatureHeader:
		req.Header.Set(GiteaSignatureHeader, sig)
	case HubSignatureHeader:
		req.Header.Set(HubSignatureHeader, "sha256="+sig)
	}
	return req
}

func TestVerifySignatureValidForgejoHeader(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	sig := signBody(secret, body)
	if err := VerifySignature(secret, body, sig); err != nil {
		t.Fatalf("VerifySignature() error = %v", err)
	}
}

func TestVerifySignatureValidGiteaHeader(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	sig := signBody(secret, body)
	// Same bare hex digest works for the Gitea-compatible header.
	if err := VerifySignature(secret, body, sig); err != nil {
		t.Fatalf("VerifySignature() error = %v", err)
	}
}

func TestVerifySignatureValidHubHeader(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	sig := "sha256=" + signBody(secret, body)
	if err := VerifySignature(secret, body, sig); err != nil {
		t.Fatalf("VerifySignature() error = %v", err)
	}
}

func TestVerifySignatureInvalid(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	wrongSig := signBody([]byte("wrong-secret"), body)
	if err := VerifySignature(secret, body, wrongSig); err != ErrInvalidSignature {
		t.Fatalf("VerifySignature() error = %v, want %v", err, ErrInvalidSignature)
	}
}

func TestVerifySignatureMissingSecret(t *testing.T) {
	if err := VerifySignature(nil, []byte("body"), "abc"); err != ErrMissingSecret {
		t.Fatalf("VerifySignature() error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestVerifySignatureMissingHeader(t *testing.T) {
	if err := VerifySignature([]byte("secret"), []byte("body"), ""); err != ErrMissingSignature {
		t.Fatalf("VerifySignature() error = %v, want %v", err, ErrMissingSignature)
	}
}

func TestVerifySignatureMalformed(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	cases := []string{
		"not-hex",
		"sha256=not-hex",
		"abc123",                 // too short
		"zzzz",                   // invalid hex
		strings.Repeat("a", 300), // too long
	}
	for _, sig := range cases {
		if err := VerifySignature(secret, body, sig); err != ErrMalformedSignature {
			t.Errorf("VerifySignature(%q) error = %v, want %v", sig, err, ErrMalformedSignature)
		}
	}
}

func TestReadDeliveryValidForgejoHeaders(t *testing.T) {
	secret := []byte("test-secret")
	req := newForgejoRequest(secret, "pull_request", "delivery-uuid-1", testPRPayload, SignatureHeader)
	delivery, err := ReadDelivery(req, secret, 0)
	if err != nil {
		t.Fatalf("ReadDelivery() error = %v", err)
	}
	if delivery.Forge != Forge {
		t.Errorf("Forge = %q, want %q", delivery.Forge, Forge)
	}
	if delivery.Event != "pull_request" {
		t.Errorf("Event = %q, want %q", delivery.Event, "pull_request")
	}
	if delivery.DeliveryID != "delivery-uuid-1" {
		t.Errorf("DeliveryID = %q, want %q", delivery.DeliveryID, "delivery-uuid-1")
	}
}

func TestReadDeliveryValidGiteaCompatHeaders(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(GiteaEventHeader, "pull_request")
	req.Header.Set(GiteaDeliveryHeader, "delivery-uuid-2")
	req.Header.Set(GiteaSignatureHeader, signBody(secret, []byte(testPRPayload)))
	delivery, err := ReadDelivery(req, secret, 0)
	if err != nil {
		t.Fatalf("ReadDelivery() error = %v", err)
	}
	if delivery.Event != "pull_request" {
		t.Errorf("Event = %q, want %q", delivery.Event, "pull_request")
	}
	if delivery.DeliveryID != "delivery-uuid-2" {
		t.Errorf("DeliveryID = %q, want %q", delivery.DeliveryID, "delivery-uuid-2")
	}
}

func TestReadDeliveryValidHubSignature(t *testing.T) {
	secret := []byte("test-secret")
	req := newForgejoRequest(secret, "pull_request", "delivery-uuid-3", testPRPayload, HubSignatureHeader)
	delivery, err := ReadDelivery(req, secret, 0)
	if err != nil {
		t.Fatalf("ReadDelivery() error = %v", err)
	}
	if delivery.DeliveryID != "delivery-uuid-3" {
		t.Errorf("DeliveryID = %q, want %q", delivery.DeliveryID, "delivery-uuid-3")
	}
}

func TestReadDeliveryMissingSecret(t *testing.T) {
	req := newForgejoRequest([]byte("secret"), "pull_request", "uuid", testPRPayload, SignatureHeader)
	if _, err := ReadDelivery(req, nil, 0); err != ErrMissingSecret {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestReadDeliveryMissingSignature(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(DeliveryHeader, "uuid")
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingSignature {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingSignature)
	}
}

func TestReadDeliveryInvalidSignature(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody([]byte("wrong"), []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidSignature {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidSignature)
	}
}

func TestReadDeliveryMissingEvent(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingEvent {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingEvent)
	}
}

func TestReadDeliveryMissingDelivery(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingDelivery {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingDelivery)
	}
}

func TestReadDeliveryPayloadTooLarge(t *testing.T) {
	secret := []byte("test-secret")
	req := newForgejoRequest(secret, "pull_request", "uuid", testPRPayload, SignatureHeader)
	if _, err := ReadDelivery(req, secret, 10); err != ErrPayloadTooLarge {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrPayloadTooLarge)
	}
}

func TestReadDeliveryInvalidJSON(t *testing.T) {
	secret := []byte("test-secret")
	body := "{not json"
	req := newForgejoRequest(secret, "pull_request", "uuid", body, SignatureHeader)
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidPayload {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestReadDeliveryNonJSONObject(t *testing.T) {
	secret := []byte("test-secret")
	body := `["array", "not", "object"]`
	req := newForgejoRequest(secret, "pull_request", "uuid", body, SignatureHeader)
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidPayload {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestReadDeliveryUnsupportedContentType(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/forgejo", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrUnsupportedContentType {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrUnsupportedContentType)
	}
}
