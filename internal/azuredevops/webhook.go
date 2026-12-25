package azuredevops

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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
	// BasicAuthHeader carries Basic base64(username:secret) configured on the
	// Azure DevOps service hook HTTP webhook subscription.
	BasicAuthHeader = "Authorization"
	// SignatureHeader carries an optional HMAC-SHA256 "sha256=<hex>" digest
	// of the raw body when the ingress is fronted by a signing proxy or a
	// custom Azure DevOps webhook bridge.
	SignatureHeader = "X-Hub-Signature-256"
	// AzureSignatureHeader is an additional accepted HMAC-SHA256 header name.
	AzureSignatureHeader = "X-AzureDevOps-Signature"
	// ActivityHeader optionally carries the delivery activity id.
	ActivityHeader = "X-VSS-ActivityId"

	maxEventLength     = 128
	maxDeliveryLength  = 128
	maxSignatureLength = 256
	maxBasicLength     = 2048
)

var (
	ErrMissingSecret      = errors.New("azuredevops webhook secret is not configured")
	ErrMissingCredentials = errors.New("missing Azure DevOps Basic or HMAC credentials")
	ErrMalformedSignature = errors.New("malformed Azure DevOps HMAC signature header")
	ErrInvalidSignature   = errors.New("azure devops webhook HMAC signature does not match payload")
	ErrInvalidBasicAuth   = errors.New("azure devops webhook basic authentication does not match secret")
	ErrMalformedBasicAuth = errors.New("malformed Azure DevOps Basic authorization header")
	ErrMissingEvent       = errors.New("missing or invalid Azure DevOps eventType")
	ErrMissingDelivery    = errors.New("missing or invalid Azure DevOps delivery id")
	ErrPayloadTooLarge    = errors.New("webhook payload exceeds size limit")
	ErrInvalidPayload     = errors.New("webhook payload is not a JSON object")
	ErrUnsupportedContent = errors.New("webhook content type must be application/json")
)

// VerifyBasic checks an HTTP Basic authorization header against secret using
// constant-time comparison. Any username is accepted; the password must equal
// the configured webhook secret.
func VerifyBasic(secret []byte, header string) error {
	if len(secret) == 0 {
		return ErrMissingSecret
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return ErrMissingCredentials
	}
	if len(value) > maxBasicLength {
		return ErrMalformedBasicAuth
	}
	parts := strings.Fields(value)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "basic") {
		return ErrMalformedBasicAuth
	}
	decoded, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrMalformedBasicAuth
	}
	idx := strings.IndexByte(string(decoded), ':')
	if idx < 0 {
		return ErrMalformedBasicAuth
	}
	password := decoded[idx+1:]
	if subtle.ConstantTimeCompare(password, secret) != 1 {
		return ErrInvalidBasicAuth
	}
	return nil
}

// VerifyHMAC checks an HMAC-SHA256 "sha256=<hex>" signature header against
// the raw body in constant time.
func VerifyHMAC(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return ErrMissingSecret
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return ErrMissingCredentials
	}
	if len(value) > maxSignatureLength || !strings.HasPrefix(value, "sha256=") {
		return ErrMalformedSignature
	}
	supplied, err := hex.DecodeString(strings.TrimPrefix(value, "sha256="))
	if err != nil || len(supplied) != sha256.Size {
		return ErrMalformedSignature
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(body)
	if subtle.ConstantTimeCompare(supplied, mac.Sum(nil)) != 1 {
		return ErrInvalidSignature
	}
	return nil
}

// ReadDelivery verifies and bounds one Azure DevOps service hook request. It
// accepts either valid HMAC-SHA256 signature headers or Basic auth with the
// configured secret, requires a JSON object payload with eventType, and uses
// the body id (or X-VSS-ActivityId) as the delivery id.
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
			return nil, ErrUnsupportedContent
		}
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
	sig := strings.TrimSpace(r.Header.Get(SignatureHeader))
	if sig == "" {
		sig = strings.TrimSpace(r.Header.Get(AzureSignatureHeader))
	}
	if sig != "" {
		if err := VerifyHMAC(secret, body, sig); err != nil {
			return nil, err
		}
	} else {
		if err := VerifyBasic(secret, r.Header.Get(BasicAuthHeader)); err != nil {
			if errors.Is(err, ErrMissingCredentials) {
				return nil, ErrMissingCredentials
			}
			return nil, err
		}
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil || object == nil {
		return nil, ErrInvalidPayload
	}
	var envelope struct {
		ID        string `json:"id"`
		EventType string `json:"eventType"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, ErrInvalidPayload
	}
	event := strings.TrimSpace(envelope.EventType)
	if !validToken(event, maxEventLength) {
		return nil, ErrMissingEvent
	}
	deliveryID := strings.TrimSpace(r.Header.Get(ActivityHeader))
	if deliveryID == "" {
		deliveryID = strings.TrimSpace(envelope.ID)
	}
	if !validToken(deliveryID, maxDeliveryLength) {
		return nil, ErrMissingDelivery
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
		case c == '-' || c == '_' || c == '.' || c == ':' || c == '{' || c == '}':
		default:
			return false
		}
	}
	return true
}
