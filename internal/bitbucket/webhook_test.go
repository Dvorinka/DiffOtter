package bitbucket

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
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

const testPRPayload = `{
	"repository": {
		"uuid": "{12345678-1234-1234-1234-123456789abc}",
		"full_name": "workspace/repo",
		"links": {"html": {"href": "https://bitbucket.org/workspace/repo"}}
	},
	"pullrequest": {
		"id": 42,
		"title": "Add feature",
		"description": "Fixes #7",
		"state": "OPEN",
		"author": {"username": "alice", "display_name": "Alice"},
		"source": {
			"branch": {"name": "feature"},
			"commit": {"hash": "2222222222222222222222222222222222222222"}
		},
		"destination": {
			"branch": {"name": "main"},
			"commit": {"hash": "1111111111111111111111111111111111111111"}
		},
		"links": {"html": {"href": "https://bitbucket.org/workspace/repo/pull-requests/42"}}
	}
}`

func newBitbucketRequest(secret []byte, eventKey, deliveryID, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, eventKey)
	req.Header.Set(DeliveryHeader, deliveryID)
	req.Header.Set(SignatureHeader, signBody(secret, []byte(body)))
	return req
}

func TestVerifySignatureValid(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(testPRPayload)
	sig := signBody(secret, body)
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
	if err := VerifySignature(nil, []byte("body"), "sha256=abc"); err != ErrMissingSecret {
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
		"abc123",                             // missing sha256= prefix
		sha256PrefixOnly(),                   // empty hex
		"sha256=zzzz",                        // invalid hex
		"sha256=" + strings.Repeat("a", 300), // too long
	}
	for _, sig := range cases {
		if err := VerifySignature(secret, body, sig); err != ErrMalformedSignature {
			t.Errorf("VerifySignature(%q) error = %v, want %v", sig, err, ErrMalformedSignature)
		}
	}
}

func sha256PrefixOnly() string { return "sha256=" }

func TestReadDeliveryValid(t *testing.T) {
	secret := []byte("test-secret")
	req := newBitbucketRequest(secret, "pullrequest:created", "delivery-uuid-1", testPRPayload)
	delivery, err := ReadDelivery(req, secret, 0)
	if err != nil {
		t.Fatalf("ReadDelivery() error = %v", err)
	}
	if delivery.Forge != Forge {
		t.Errorf("Forge = %q, want %q", delivery.Forge, Forge)
	}
	if delivery.Event != "pullrequest:created" {
		t.Errorf("Event = %q, want %q", delivery.Event, "pullrequest:created")
	}
	if delivery.DeliveryID != "delivery-uuid-1" {
		t.Errorf("DeliveryID = %q, want %q", delivery.DeliveryID, "delivery-uuid-1")
	}
}

func TestReadDeliveryMissingSecret(t *testing.T) {
	req := newBitbucketRequest([]byte("secret"), "pullrequest:created", "uuid", testPRPayload)
	if _, err := ReadDelivery(req, nil, 0); err != ErrMissingSecret {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestReadDeliveryMissingSignature(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pullrequest:created")
	req.Header.Set(DeliveryHeader, "uuid")
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingSignature {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingSignature)
	}
}

func TestReadDeliveryInvalidSignature(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pullrequest:created")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody([]byte("wrong"), []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidSignature {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidSignature)
	}
}

func TestReadDeliveryMissingEvent(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingEvent {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingEvent)
	}
}

func TestReadDeliveryMissingDelivery(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pullrequest:created")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrMissingDelivery {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrMissingDelivery)
	}
}

func TestReadDeliveryPayloadTooLarge(t *testing.T) {
	secret := []byte("test-secret")
	req := newBitbucketRequest(secret, "pullrequest:created", "uuid", testPRPayload)
	if _, err := ReadDelivery(req, secret, 10); err != ErrPayloadTooLarge {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrPayloadTooLarge)
	}
}

func TestReadDeliveryInvalidJSON(t *testing.T) {
	secret := []byte("test-secret")
	body := "{not json"
	req := newBitbucketRequest(secret, "pullrequest:created", "uuid", body)
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidPayload {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestReadDeliveryNonJSONObject(t *testing.T) {
	secret := []byte("test-secret")
	body := `["array", "not", "object"]`
	req := newBitbucketRequest(secret, "pullrequest:created", "uuid", body)
	if _, err := ReadDelivery(req, secret, 0); err != ErrInvalidPayload {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestReadDeliveryUnsupportedContentType(t *testing.T) {
	secret := []byte("test-secret")
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(EventHeader, "pullrequest:created")
	req.Header.Set(DeliveryHeader, "uuid")
	req.Header.Set(SignatureHeader, signBody(secret, []byte(testPRPayload)))
	if _, err := ReadDelivery(req, secret, 0); err != ErrUnsupportedContentType {
		t.Fatalf("ReadDelivery() error = %v, want %v", err, ErrUnsupportedContentType)
	}
}
