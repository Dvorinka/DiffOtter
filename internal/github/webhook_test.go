package github

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignatureKnownVector(t *testing.T) {
	// Standard HMAC-SHA256 test vector: key "key", message "The quick brown fox jumps over the lazy dog".
	const want = "sha256=f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"
	body := []byte("The quick brown fox jumps over the lazy dog")
	if err := VerifySignature([]byte("key"), body, want); err != nil {
		t.Fatalf("VerifySignature() error = %v", err)
	}
	if err := VerifySignature([]byte("key"), body, "sha256="+strings.ToUpper(strings.TrimPrefix(want, "sha256="))); err != nil {
		t.Fatalf("uppercase hex rejected: %v", err)
	}
	if err := VerifySignature([]byte("key"), body, "  "+want+"  "); err != nil {
		t.Fatalf("surrounding whitespace rejected: %v", err)
	}
}

func TestVerifySignatureRejectsInvalidInput(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"ok":true}`)
	valid := sign(secret, body)
	short := "sha256=" + strings.Repeat("0", 62)

	cases := []struct {
		name   string
		secret []byte
		body   []byte
		header string
		want   error
	}{
		{"empty secret", nil, body, valid, ErrMissingSecret},
		{"empty header", secret, body, "", ErrMissingSignature},
		{"blank header", secret, body, "   ", ErrMissingSignature},
		{"sha1 prefix", secret, body, "sha1=" + strings.TrimPrefix(valid, "sha256="), ErrMalformedSignature},
		{"no prefix", secret, body, strings.TrimPrefix(valid, "sha256="), ErrMalformedSignature},
		{"invalid hex", secret, body, "sha256=" + strings.Repeat("z", 64), ErrMalformedSignature},
		{"short hex", secret, body, short, ErrMalformedSignature},
		{"wrong secret", []byte("other"), body, valid, ErrInvalidSignature},
		{"tampered body", secret, []byte(`{"ok":false}`), valid, ErrInvalidSignature},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifySignature(tc.secret, tc.body, tc.header)
			if !errors.Is(err, tc.want) {
				t.Fatalf("VerifySignature() error = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), `{"ok":true}`) {
				t.Fatalf("error leaked secret or body: %v", err)
			}
		})
	}
}

func TestReadDeliveryValidRequest(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened","number":42}`)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(DeliveryHeader, "72d3162e-cc78-11e3-81ab-4c9367dc0958")
	req.Header.Set(SignatureHeader, sign(secret, body))

	delivery, err := ReadDelivery(req, secret, 0)
	if err != nil {
		t.Fatalf("ReadDelivery() error = %v", err)
	}
	if delivery.Event != "pull_request" ||
		delivery.DeliveryID != "72d3162e-cc78-11e3-81ab-4c9367dc0958" ||
		!bytes.Equal(delivery.Body, body) {
		t.Fatalf("delivery = %+v", delivery)
	}
}

func TestReadDeliveryRejectsBadRequests(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	validSig := sign(secret, body)

	build := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(EventHeader, "pull_request")
		req.Header.Set(DeliveryHeader, "delivery-1")
		req.Header.Set(SignatureHeader, validSig)
		return req
	}

	t.Run("nil request", func(t *testing.T) {
		if _, err := ReadDelivery(nil, secret, 0); err == nil {
			t.Fatal("ReadDelivery(nil) succeeded")
		}
	})
	t.Run("missing secret", func(t *testing.T) {
		if _, err := ReadDelivery(build(), nil, 0); !errors.Is(err, ErrMissingSecret) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("unsupported content type", func(t *testing.T) {
		req := build()
		req.Header.Set("Content-Type", "text/plain")
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrUnsupportedContentType) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("missing content type is accepted", func(t *testing.T) {
		req := build()
		req.Header.Del("Content-Type")
		if _, err := ReadDelivery(req, secret, 0); err != nil {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("missing event", func(t *testing.T) {
		req := build()
		req.Header.Del(EventHeader)
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingEvent) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid event", func(t *testing.T) {
		req := build()
		req.Header.Set(EventHeader, "pull request")
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingEvent) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("oversized event", func(t *testing.T) {
		req := build()
		req.Header.Set(EventHeader, strings.Repeat("a", maxEventLength+1))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingEvent) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("missing delivery", func(t *testing.T) {
		req := build()
		req.Header.Del(DeliveryHeader)
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingDelivery) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid delivery", func(t *testing.T) {
		req := build()
		req.Header.Set(DeliveryHeader, "bad delivery")
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingDelivery) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("missing signature", func(t *testing.T) {
		req := build()
		req.Header.Del(SignatureHeader)
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrMissingSignature) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid signature", func(t *testing.T) {
		req := build()
		req.Header.Set(SignatureHeader, sign([]byte("wrong"), body))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("oversized body", func(t *testing.T) {
		req := build()
		if _, err := ReadDelivery(req, secret, int64(len(body)-1)); !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("exact size limit accepted", func(t *testing.T) {
		req := build()
		if _, err := ReadDelivery(req, secret, int64(len(body))); err != nil {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("nil body", func(t *testing.T) {
		req := build()
		req.Body = nil
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid json", func(t *testing.T) {
		bad := []byte(`not-json`)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(EventHeader, "pull_request")
		req.Header.Set(DeliveryHeader, "delivery-1")
		req.Header.Set(SignatureHeader, sign(secret, bad))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("json array is not an object", func(t *testing.T) {
		array := []byte(`[1,2]`)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(array))
		req.Header.Set(EventHeader, "pull_request")
		req.Header.Set(DeliveryHeader, "delivery-1")
		req.Header.Set(SignatureHeader, sign(secret, array))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("json null is not an object", func(t *testing.T) {
		null := []byte(`null`)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(null))
		req.Header.Set(EventHeader, "pull_request")
		req.Header.Set(DeliveryHeader, "delivery-1")
		req.Header.Set(SignatureHeader, sign(secret, null))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("trailing data is rejected", func(t *testing.T) {
		trailing := []byte(`{"ok":true} {}`)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(trailing))
		req.Header.Set(EventHeader, "pull_request")
		req.Header.Set(DeliveryHeader, "delivery-1")
		req.Header.Set(SignatureHeader, sign(secret, trailing))
		if _, err := ReadDelivery(req, secret, 0); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v", err)
		}
	})
}
