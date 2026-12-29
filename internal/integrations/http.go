package integrations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

const (
	DefaultTimeout   = 10 * time.Second
	MaxResponseBytes = 512 * 1024
)

// ValidateBaseURL enforces HTTPS by default, permits HTTP only on loopback
// (or RFC1918 private IP literals when allowPrivateHTTP is true), and rejects
// cloud metadata, link-local, unspecified, multicast, userinfo, query, and fragments.
func ValidateBaseURL(raw string, allowPrivateHTTP bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("integration URL is required")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return nil, errors.New("integration URL contains control characters")
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, errors.New("integration URL is invalid")
	}
	if parsed.User != nil {
		return nil, errors.New("integration URL must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return nil, errors.New("integration URL must not contain query, fragment, or opaque parts")
	}
	host := parsed.Hostname()
	if parsed.Host == "" || host == "" {
		return nil, errors.New("integration URL requires a host")
	}
	if configstore.IsBlockedEndpointHost(host) {
		return nil, errors.New("integration URL must not target a link-local or cloud metadata host")
	}
	switch {
	case strings.EqualFold(parsed.Scheme, "https"):
		return parsed, nil
	case strings.EqualFold(parsed.Scheme, "http"):
		ip := net.ParseIP(host)
		isLoopback := strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
		isPrivate := allowPrivateHTTP && ip != nil && ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
		if !isLoopback && !isPrivate {
			return nil, errors.New("plain HTTP integration URLs are allowed only on loopback hosts")
		}
		return parsed, nil
	default:
		return nil, errors.New("integration URL must use https, or http on a loopback host")
	}
}

// NewReadOnlyClient builds an HTTP client with explicit timeout and redirect refusal.
func NewReadOnlyClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func doBoundedRequest(ctx context.Context, client *http.Client, req *http.Request, provider, host, tokenToRedact string) ([]byte, error) {
	if client == nil {
		client = NewReadOnlyClient(DefaultTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s request to %s failed: %s", provider, host, redactTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, fmt.Errorf("%s request to %s returned redirect status %d (redirects are refused)", provider, host, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%s request to %s refused with status %d", provider, host, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s request to %s returned status %d", provider, host, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s response from %s could not be read", provider, host)
	}
	if len(data) > MaxResponseBytes {
		return nil, fmt.Errorf("%s response from %s exceeds %d bytes", provider, host, MaxResponseBytes)
	}
	_ = tokenToRedact // never echoed in errors or logs
	return data, nil
}

func redactTransportError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "host lookup failed"
	}
	return "connection failed"
}

func clipText(s string, maxBytes int) string {
	t := strings.TrimSpace(s)
	if maxBytes > 0 && len(t) > maxBytes {
		return strings.TrimSpace(t[:maxBytes])
	}
	return t
}
