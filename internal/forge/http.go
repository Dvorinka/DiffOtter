package forge

import (
	"net/http"
	"time"
)

// NoRedirectHTTPClient returns a shallow copy of client (or a bounded default
// client when client is nil) that refuses redirects. Outbound forge API
// requests carry installation tokens in headers; refusing redirects keeps
// those credentials from being replayed to a Location target and keeps a
// redirect response visible to the caller as an unexpected status.
func NoRedirectHTTPClient(client *http.Client, timeout time.Duration) *http.Client {
	var out http.Client
	if client != nil {
		out = *client
	} else {
		out.Timeout = timeout
	}
	out.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &out
}
