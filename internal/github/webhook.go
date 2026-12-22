// Package github implements GitHub webhook ingress primitives for DiffOtter.
// It verifies signed deliveries and bounds request input without performing
// any GitHub API calls.
package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

const (
	// SignatureHeader carries the HMAC-SHA256 signature of the raw body.
	SignatureHeader = "X-Hub-Signature-256"
	// EventHeader carries the GitHub event name.
	EventHeader = "X-GitHub-Event"
	// DeliveryHeader carries the unique delivery identifier.
	DeliveryHeader = "X-GitHub-Delivery"

	// DefaultMaxWebhookBytes bounds a webhook body read when no limit is given.
	DefaultMaxWebhookBytes = 10 * 1024 * 1024

	maxEventLength    = 64
	maxDeliveryLength = 128
)

var (
	// ErrMissingSecret means the operator has not configured a webhook secret.
	ErrMissingSecret = errors.New("webhook secret is not configured")
	// ErrMissingSignature means the signature header is absent or blank.
	ErrMissingSignature = errors.New("missing X-Hub-Signature-256 header")
	// ErrMalformedSignature means the signature header is not sha256=<hex>.
	ErrMalformedSignature = errors.New("malformed X-Hub-Signature-256 header")
	// ErrInvalidSignature means the signature does not match the raw body.
	ErrInvalidSignature = errors.New("webhook signature does not match payload")
	// ErrMissingEvent means the event header is absent or invalid.
	ErrMissingEvent = errors.New("missing or invalid X-GitHub-Event header")
	// ErrMissingDelivery means the delivery header is absent or invalid.
	ErrMissingDelivery = errors.New("missing or invalid X-GitHub-Delivery header")
	// ErrPayloadTooLarge means the body exceeds the configured byte limit.
	ErrPayloadTooLarge = errors.New("webhook payload exceeds size limit")
	// ErrInvalidPayload means the body is not a JSON object.
	ErrInvalidPayload = errors.New("webhook payload is not a JSON object")
	// ErrUnsupportedContentType means a non-JSON content type was supplied.
	ErrUnsupportedContentType = errors.New("webhook content type must be application/json")
)

// Delivery is a verified, bounded GitHub webhook delivery.
type Delivery struct {
	Event      string
	DeliveryID string
	Body       []byte
}

// VerifySignature checks a GitHub X-Hub-Signature-256 value against the raw
// request body. The comparison is constant time and errors never echo the
// secret or body.
func VerifySignature(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return ErrMissingSecret
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return ErrMissingSignature
	}
	const prefix = "sha256="
	if !strings.HasPrefix(value, prefix) {
		return ErrMalformedSignature
	}
	supplied, err := hex.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil || len(supplied) != sha256.Size {
		return ErrMalformedSignature
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(body)
	if !hmac.Equal(supplied, mac.Sum(nil)) {
		return ErrInvalidSignature
	}
	return nil
}

// ReadDelivery validates the webhook headers, reads a size-bounded body,
// verifies its signature, and requires a JSON object payload. It never calls
// GitHub and does not retain the request after returning.
func ReadDelivery(r *http.Request, secret []byte, maxBytes int64) (*Delivery, error) {
	if len(secret) == 0 {
		return nil, ErrMissingSecret
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	if r == nil {
		return nil, errors.New("webhook request is nil")
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || !strings.EqualFold(mediaType, "application/json") {
			return nil, ErrUnsupportedContentType
		}
	}
	event := strings.TrimSpace(r.Header.Get(EventHeader))
	if !validToken(event, maxEventLength) {
		return nil, ErrMissingEvent
	}
	deliveryID := strings.TrimSpace(r.Header.Get(DeliveryHeader))
	if !validToken(deliveryID, maxDeliveryLength) {
		return nil, ErrMissingDelivery
	}
	signature := strings.TrimSpace(r.Header.Get(SignatureHeader))
	if signature == "" {
		return nil, ErrMissingSignature
	}
	if r.Body == nil {
		return nil, ErrInvalidPayload
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, ErrPayloadTooLarge
	}
	if err := VerifySignature(secret, body, signature); err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil || object == nil {
		return nil, ErrInvalidPayload
	}
	return &Delivery{Event: event, DeliveryID: deliveryID, Body: body}, nil
}

func validToken(value string, maxLength int) bool {
	if value == "" || len(value) > maxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_' || c == '.':
		default:
			return false
		}
	}
	return true
}
