package gitlab

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	// TokenHeader carries the GitLab webhook secret token.
	TokenHeader = "X-Gitlab-Token"
	// EventHeader carries the GitLab event name (for example "Merge Request Hook").
	EventHeader = "X-Gitlab-Event"
	// DeliveryHeader carries the unique delivery UUID.
	DeliveryHeader = "X-Gitlab-Event-UUID"
	// WebhookHeader is the older webhook UUID header fallback.
	WebhookHeader = "X-Gitlab-Webhook-UUID"

	// DefaultMaxWebhookBytes bounds a webhook body read when no limit is given.
	DefaultMaxWebhookBytes = 10 * 1024 * 1024

	maxEventLength    = 128
	maxDeliveryLength = 128
	maxTokenLength    = 256
)

var (
	// ErrMissingSecret means the operator has not configured a webhook secret token.
	ErrMissingSecret = errors.New("gitlab webhook secret token is not configured")
	// ErrMissingToken means the X-Gitlab-Token header is absent or blank.
	ErrMissingToken = errors.New("missing X-Gitlab-Token header")
	// ErrInvalidToken means the token does not match the configured secret.
	ErrInvalidToken = errors.New("gitlab webhook token does not match")
	// ErrMissingEvent means the event header is absent or invalid.
	ErrMissingEvent = errors.New("missing or invalid X-Gitlab-Event header")
	// ErrMissingDelivery means the delivery header is absent or invalid.
	ErrMissingDelivery = errors.New("missing or invalid X-Gitlab-Event-UUID header")
	// ErrPayloadTooLarge means the body exceeds the configured byte limit.
	ErrPayloadTooLarge = errors.New("webhook payload exceeds size limit")
	// ErrInvalidPayload means the body is not a JSON object.
	ErrInvalidPayload = errors.New("webhook payload is not a JSON object")
	// ErrUnsupportedContentType means a non-JSON content type was supplied.
	ErrUnsupportedContentType = errors.New("webhook content type must be application/json")
)

// VerifyToken checks a GitLab X-Gitlab-Token value against the configured
// secret. The comparison is constant time and errors never echo the secret.
func VerifyToken(secret []byte, header string) error {
	if len(secret) == 0 {
		return ErrMissingSecret
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return ErrMissingToken
	}
	if len(value) > maxTokenLength {
		return ErrInvalidToken
	}
	if subtle.ConstantTimeCompare([]byte(value), secret) != 1 {
		return ErrInvalidToken
	}
	return nil
}

// ReadDelivery validates the webhook headers, reads a size-bounded body,
// verifies the secret token, and requires a JSON object payload. It never
// calls GitLab and does not retain the request after returning.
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
	if !validToken(event, maxEventLength) {
		return nil, ErrMissingEvent
	}
	deliveryID := strings.TrimSpace(r.Header.Get(DeliveryHeader))
	if deliveryID == "" {
		deliveryID = strings.TrimSpace(r.Header.Get(WebhookHeader))
	}
	if !validToken(deliveryID, maxDeliveryLength) {
		return nil, ErrMissingDelivery
	}
	token := strings.TrimSpace(r.Header.Get(TokenHeader))
	if token == "" {
		return nil, ErrMissingToken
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
	if err := VerifyToken(secret, token); err != nil {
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
		case c == '-' || c == '_' || c == '.' || c == ' ':
		default:
			return false
		}
	}
	return true
}
