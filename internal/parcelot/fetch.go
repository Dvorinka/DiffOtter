package parcelot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// RequestTimeout bounds one Parcelot API page request.
const RequestTimeout = 30 * time.Second

// exportPath is the pinned API path template under the configured base URL.
const exportPath = "/api/v1/projects/{project}/export"

// ReadExportFile reads and strictly parses an exported Parcelot file within
// MaxExportBytes. It performs no network I/O.
func ReadExportFile(path string) (*Export, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat parcelot export: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("parcelot export path is a directory")
	}
	if info.Size() > MaxExportBytes {
		return nil, fmt.Errorf("parcelot export is %d bytes (limit %d)", info.Size(), MaxExportBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read parcelot export: %w", err)
	}
	return ParseExport(data)
}

// Load reads the configured source: the exported file when File is set,
// otherwise the pinned HTTPS API. Disabled configuration is an error here;
// callers check Enabled first.
func Load(ctx context.Context, cfg Config, client *http.Client) (*Export, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.File) != "" {
		return ReadExportFile(strings.TrimSpace(cfg.File))
	}
	if strings.TrimSpace(cfg.URL) == "" {
		return nil, errors.New("parcelot bridge is not configured")
	}
	return Fetch(ctx, cfg, client)
}

// Fetch reads every page of the pinned Parcelot API export with bounded
// pagination, bytes and items. Redirects are refused, the token is sent only
// to the pinned configured URL as a Bearer header, and errors never echo the
// token, response bodies or credentials.
func Fetch(ctx context.Context, cfg Config, client *http.Client) (*Export, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	base := strings.TrimSpace(cfg.URL)
	project := strings.TrimSpace(cfg.Project)
	if client == nil {
		client = &http.Client{
			Timeout: RequestTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	acc := &Export{SchemaVersion: SchemaVersion, Project: project}
	totalBytes := 0
	for page := 1; page <= MaxPages; page++ {
		pageURL, err := buildPageURL(base, project, page)
		if err != nil {
			return nil, err
		}
		data, err := fetchPage(ctx, client, pageURL, cfg.Token)
		if err != nil {
			return nil, err
		}
		totalBytes += len(data)
		if totalBytes > MaxTotalBytes {
			return nil, fmt.Errorf("parcelot pages exceed %d total bytes (limit %d)", totalBytes, MaxTotalBytes)
		}
		exp, err := ParseExport(data)
		if err != nil {
			return nil, fmt.Errorf("parcelot page %d: %w", page, err)
		}
		if exp.Page != 0 && exp.Page != page {
			return nil, fmt.Errorf("parcelot page %d: response reports page %d (pagination mismatch)", page, exp.Page)
		}
		if err := acc.MergePage(exp); err != nil {
			return nil, err
		}
		if exp.TotalPages > 0 && page >= exp.TotalPages {
			return acc, nil
		}
		if exp.TotalPages == 0 {
			// Unpaginated single response.
			return acc, nil
		}
	}
	return nil, fmt.Errorf("parcelot pagination did not terminate within %d pages", MaxPages)
}

// buildPageURL joins the pinned base URL with the export path and page
// query. The base was already validated by Config.Validate; this re-checks
// the joined result so a path join can never smuggle a different host.
func buildPageURL(base, project string, page int) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parcelot URL is not valid: %w", err)
	}
	escaped := url.PathEscape(project)
	joined := strings.TrimSuffix(u.Path, "/") + strings.ReplaceAll(exportPath, "{project}", escaped)
	u.Path = joined
	q := u.Query()
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("per_page", "250")
	u.RawQuery = q.Encode()
	if u.Hostname() == "" {
		return "", errors.New("parcelot URL requires a host")
	}
	return u.String(), nil
}

// fetchPage performs one bounded GET. Error values are categorical: they
// name the host (already validated as operator-pinned) and the failure
// category, never the token, headers or response body.
func fetchPage(ctx context.Context, client *http.Client, pageURL, token string) ([]byte, error) {
	u, err := url.Parse(pageURL)
	if err != nil {
		return nil, errors.New("parcelot request URL is invalid")
	}
	host := u.Hostname()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("parcelot request to %s could not be built", host)
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("parcelot request to %s failed: %s", host, redactTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, fmt.Errorf("parcelot request to %s returned redirect status %d (redirects are refused)", host, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("parcelot request to %s was refused with status %d (check the configured token)", host, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("parcelot request to %s returned status %d", host, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxExportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("parcelot response from %s could not be read", host)
	}
	if len(data) > MaxExportBytes {
		return nil, fmt.Errorf("parcelot response from %s exceeds %d bytes (limit %d)", host, MaxExportBytes, MaxExportBytes)
	}
	return data, nil
}

// redactTransportError reduces a transport failure to a stable category
// without echoing URLs, headers or addresses beyond the validated host.
func redactTransportError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "host lookup failed"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "connection failed"
	}
	return "connection failed"
}
