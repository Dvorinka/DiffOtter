package forgejo

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	// SignatureHeader carries the HMAC-SHA256 hex digest of the raw body.
	// Forgejo sends the bare lowercase hex digest without a prefix.
	SignatureHeader = "X-Forgejo-Signature"
	// GiteaSignatureHeader is the compatible Gitea signature header Forgejo
	// also sends with the same bare hex digest value.
	GiteaSignatureHeader = "X-Gitea-Signature"
	// HubSignatureHeader is the GitHub-compatible signature header Forgejo
	// also sends with a "sha256=" prefix.
	HubSignatureHeader = "X-Hub-Signature-256"
	// EventHeader carries the Forgejo event name (for example "pull_request").
	EventHeader = "X-Forgejo-Event"
	// GiteaEventHeader is the compatible Gitea event header fallback.
	GiteaEventHeader = "X-Gitea-Event"
	// DeliveryHeader carries the unique delivery UUID.
	DeliveryHeader = "X-Forgejo-Delivery"
	// GiteaDeliveryHeader is the compatible Gitea delivery header fallback.
	GiteaDeliveryHeader = "X-Gitea-Delivery"

	// DefaultMaxWebhookBytes bounds a webhook body read when no limit is given.
	DefaultMaxWebhookBytes = 10 * 1024 * 1024

	maxEventLength     = 64
	maxDeliveryLength  = 128
	maxSignatureLength = 256
)

var (
	// ErrMissingSecret means the operator has not configured a webhook secret.
	ErrMissingSecret = errors.New("forgejo webhook secret is not configured")
	// ErrMissingSignature means no supported signature header is present.
	ErrMissingSignature = errors.New("missing X-Forgejo-Signature header")
	// ErrMalformedSignature means the signature header is not a valid hex digest.
	ErrMalformedSignature = errors.New("malformed forgejo signature header")
	// ErrInvalidSignature means the signature does not match the raw body.
	ErrInvalidSignature = errors.New("webhook signature does not match payload")
	// ErrMissingEvent means the event header is absent or invalid.
	ErrMissingEvent = errors.New("missing or invalid X-Forgejo-Event header")
	// ErrMissingDelivery means the delivery header is absent or invalid.
	ErrMissingDelivery = errors.New("missing or invalid X-Forgejo-Delivery header")
	// ErrPayloadTooLarge means the body exceeds the configured byte limit.
	ErrPayloadTooLarge = errors.New("webhook payload exceeds size limit")
	// ErrInvalidPayload means the body is not a JSON object.
	ErrInvalidPayload = errors.New("webhook payload is not a JSON object")
	// ErrUnsupportedContentType means a non-JSON content type was supplied.
	ErrUnsupportedContentType = errors.New("webhook content type must be application/json")
)

// VerifySignature checks a Forgejo HMAC-SHA256 signature against the raw
// request body. It accepts the bare hex digest from X-Forgejo-Signature or
// X-Gitea-Signature, and the "sha256="-prefixed hex digest from
// X-Hub-Signature-256. The comparison is constant time and errors never echo
// the secret or body.
func VerifySignature(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return ErrMissingSecret
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return ErrMissingSignature
	}
	if len(value) > maxSignatureLength {
		return ErrMalformedSignature
	}
	hexValue := value
	if strings.HasPrefix(value, "sha256=") {
		hexValue = strings.TrimPrefix(value, "sha256=")
	}
	supplied, err := hex.DecodeString(hexValue)
	if err != nil || len(supplied) != sha256.Size {
		return ErrMalformedSignature
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(body)
	expected := mac.Sum(nil)
	if subtle.ConstantTimeCompare(supplied, expected) != 1 {
		return ErrInvalidSignature
	}
	return nil
}

// signatureFromHeaders extracts the signature value from the request headers,
// trying X-Forgejo-Signature first, then X-Gitea-Signature, then
// X-Hub-Signature-256.
func signatureFromHeaders(r *http.Request) string {
	for _, header := range []string{SignatureHeader, GiteaSignatureHeader, HubSignatureHeader} {
		if v := strings.TrimSpace(r.Header.Get(header)); v != "" {
			return v
		}
	}
	return ""
}

// ReadDelivery validates the webhook headers, reads a size-bounded body,
// verifies its HMAC-SHA256 signature, and requires a JSON object payload. It
// never calls Forgejo and does not retain the request after returning.
func ReadDelivery(r *http.Request, secret []byte, maxBytes int64) (*forge.Delivery, error) {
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
	if event == "" {
		event = strings.TrimSpace(r.Header.Get(GiteaEventHeader))
	}
	if !validToken(event, maxEventLength) {
		return nil, ErrMissingEvent
	}
	deliveryID := strings.TrimSpace(r.Header.Get(DeliveryHeader))
	if deliveryID == "" {
		deliveryID = strings.TrimSpace(r.Header.Get(GiteaDeliveryHeader))
	}
	if !validToken(deliveryID, maxDeliveryLength) {
		return nil, ErrMissingDelivery
	}
	signature := signatureFromHeaders(r)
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
	return &forge.Delivery{Forge: Forge, Event: event, DeliveryID: deliveryID, Body: body}, nil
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
