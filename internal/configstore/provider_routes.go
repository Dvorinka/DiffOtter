package configstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// FreeOnlyProviderEndpoint is the exact chat completions endpoint allowed
	// when providerFreeOnly is enabled. Free-only never permits overrides.
	FreeOnlyProviderEndpoint = "https://openrouter.ai/api/v1/chat/completions"
	// FreeOnlyModelSuffix is required on every configured model in free-only mode.
	FreeOnlyModelSuffix = ":free"
	// MaxProviderRoutes bounds operator route tree size and fallback attempts.
	MaxProviderRoutes = 256
)

// ProviderRoute is one operator-configured fallback tree node. The implicit
// root node id "primary" comes from providerUrl/providerModel and uses the
// primary credential. Children are traversed depth-first in array order.
type ProviderRoute struct {
	ID         string `json:"id"`
	ParentID   string `json:"parentId"`
	Model      string `json:"model"`
	Endpoint   string `json:"endpoint,omitempty"`
	Credential string `json:"credential,omitempty"`
}

// ResolvedProviderRoute is one ordered provider attempt after route tree
// inheritance. Credential is "primary", "fallback" or "none"; credentials are
// inherited only when the child endpoint keeps the credential owner's origin.
type ResolvedProviderRoute struct {
	ID         string
	ParentID   string
	Model      string
	Endpoint   string
	Credential string
}

var reProviderRouteID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func parseRouteTimeoutSeconds(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 1 || secs > 3600 {
			return 0, errors.New("must be between 1 and 3600 seconds")
		}
		return secs, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("must be a duration or whole seconds: %w", err)
	}
	if d <= 0 || d > 3600*time.Second {
		return 0, errors.New("must be between 1 and 3600 seconds")
	}
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 || secs > 3600 {
		return 0, errors.New("must be between 1 and 3600 seconds")
	}
	return secs, nil
}

// ParseProviderRoutes strictly decodes the JSON array form used by the
// DIFFOTTER_PROVIDER_ROUTES env var. Unknown fields, malformed JSON, trailing
// data and oversized input are errors.
func ParseProviderRoutes(raw string) ([]ProviderRoute, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 256*1024 {
		return nil, fmt.Errorf("provider routes JSON is %d bytes (limit %d)", len(raw), 256*1024)
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var routes []ProviderRoute
	if err := dec.Decode(&routes); err != nil {
		return nil, fmt.Errorf("parse provider routes: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("provider routes JSON has trailing data")
	}
	if len(routes) > MaxProviderRoutes {
		return nil, fmt.Errorf("providerRoutes has %d entries (limit %d)", len(routes), MaxProviderRoutes)
	}
	return routes, nil
}

func endpointOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

func validFreeOnlyModel(model string) bool {
	m := strings.TrimSpace(model)
	return m == model && !invalidModelText(m) && len(m) > len(FreeOnlyModelSuffix) && strings.HasSuffix(m, FreeOnlyModelSuffix)
}

func invalidModelText(model string) bool {
	if len(model) > 256 {
		return true
	}
	for _, r := range model {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func normalizedProviderRoutes(routes []ProviderRoute) []ProviderRoute {
	if len(routes) == 0 {
		return nil
	}
	out := make([]ProviderRoute, len(routes))
	for i, r := range routes {
		out[i] = ProviderRoute{
			ID:         strings.TrimSpace(r.ID),
			ParentID:   strings.TrimSpace(r.ParentID),
			Model:      strings.TrimSpace(r.Model),
			Endpoint:   strings.TrimSpace(r.Endpoint),
			Credential: strings.TrimSpace(r.Credential),
		}
	}
	return out
}

// ResolveProviderRoutes validates the flat ordered route array and returns the
// root "primary" plus every descendant in DFS pre-order. Endpoint blank inherits
// the parent endpoint; a blank credential inherits the parent's effective
// credential only while the resolved endpoint keeps the credential owner's
// origin. Explicit credential use off the owner's origin is rejected.
func ResolveProviderRoutes(cfg Config) ([]ResolvedProviderRoute, error) {
	routes := normalizedProviderRoutes(cfg.ProviderRoutes)
	if len(routes) == 0 {
		return nil, nil
	}
	if len(routes) > MaxProviderRoutes {
		return nil, fmt.Errorf("providerRoutes has %d entries (limit %d)", len(routes), MaxProviderRoutes)
	}
	rootEndpoint := strings.TrimSpace(cfg.ProviderURL)
	rootModel := strings.TrimSpace(cfg.ProviderModel)
	if rootEndpoint == "" {
		return nil, errors.New("providerUrl is required when providerRoutes are configured")
	}
	if rootModel == "" {
		return nil, errors.New("providerModel is required when providerRoutes are configured")
	}
	if invalidModelText(rootModel) {
		return nil, errors.New("providerModel must be a printable model id of at most 256 bytes")
	}
	if err := validateEndpointURL("providerUrl", rootEndpoint, cfg.ProviderAllowPrivate); err != nil {
		return nil, err
	}
	if cfg.ProviderFreeOnly {
		if rootEndpoint != FreeOnlyProviderEndpoint {
			return nil, fmt.Errorf("providerFreeOnly requires providerUrl %s", FreeOnlyProviderEndpoint)
		}
		if !validFreeOnlyModel(rootModel) {
			return nil, fmt.Errorf("providerFreeOnly requires providerModel ending in %s", FreeOnlyModelSuffix)
		}
	}

	indexByID := make(map[string]int, len(routes))
	for i, r := range routes {
		field := fmt.Sprintf("providerRoutes[%d]", i)
		if r.ID == "primary" {
			return nil, fmt.Errorf("%s.id %q is reserved for the implicit root", field, r.ID)
		}
		if !reProviderRouteID.MatchString(r.ID) {
			return nil, fmt.Errorf("%s.id must match ^[a-z0-9][a-z0-9_-]{0,63}$", field)
		}
		if _, dup := indexByID[r.ID]; dup {
			return nil, fmt.Errorf("%s.id %q is duplicated", field, r.ID)
		}
		indexByID[r.ID] = i
		if r.ParentID == "" {
			return nil, fmt.Errorf("%s.parentId is required (use \"primary\" for the root's children)", field)
		}
		if r.ParentID != "primary" && !reProviderRouteID.MatchString(r.ParentID) {
			return nil, fmt.Errorf("%s.parentId must reference \"primary\" or an existing route id", field)
		}
		if r.ParentID == r.ID {
			return nil, fmt.Errorf("%s.parentId %q creates a cycle", field, r.ParentID)
		}
		if r.Model == "" || invalidModelText(r.Model) {
			return nil, fmt.Errorf("%s.model must be a printable model id of at most 256 bytes", field)
		}
		if len(r.Endpoint) > 2048 {
			return nil, fmt.Errorf("%s.endpoint is %d bytes (limit 2048)", field, len(r.Endpoint))
		}
		if r.Endpoint != "" {
			if err := validateEndpointURL(field+".endpoint", r.Endpoint, cfg.ProviderAllowPrivate); err != nil {
				return nil, err
			}
		}
		switch r.Credential {
		case "", "primary", "fallback", "none":
		default:
			return nil, fmt.Errorf("%s.credential %q is invalid (want primary, fallback, or none)", field, r.Credential)
		}
		if cfg.ProviderFreeOnly {
			if !validFreeOnlyModel(r.Model) {
				return nil, fmt.Errorf("%s.model must end in %s in providerFreeOnly mode", field, FreeOnlyModelSuffix)
			}
			if r.Endpoint != "" && r.Endpoint != FreeOnlyProviderEndpoint {
				return nil, fmt.Errorf("%s.endpoint must be %s in providerFreeOnly mode", field, FreeOnlyProviderEndpoint)
			}
		}
	}
	for i, r := range routes {
		if r.ParentID == "primary" {
			continue
		}
		if _, ok := indexByID[r.ParentID]; !ok {
			return nil, fmt.Errorf("providerRoutes[%d].parentId %q is not a configured route or \"primary\"", i, r.ParentID)
		}
	}
	// Cycle check via bounded parent walk (every chain is <= len(routes)).
	for i := range routes {
		seen := map[string]struct{}{routes[i].ID: {}}
		parent := routes[i].ParentID
		for parent != "primary" {
			if _, dup := seen[parent]; dup {
				return nil, fmt.Errorf("providerRoutes contains a cycle at route %q", routes[i].ID)
			}
			seen[parent] = struct{}{}
			pIdx, ok := indexByID[parent]
			if !ok {
				return nil, fmt.Errorf("providerRoutes[%d].parentId %q is not a configured route or \"primary\"", i, parent)
			}
			parent = routes[pIdx].ParentID
		}
	}

	children := make(map[string][]int, len(routes)+1)
	for i, r := range routes {
		children[r.ParentID] = append(children[r.ParentID], i)
	}
	fallbackEndpoint := strings.TrimSpace(cfg.FallbackURL)
	if fallbackEndpoint == "" {
		fallbackEndpoint = rootEndpoint
	}
	primaryOrigin := endpointOrigin(rootEndpoint)
	fallbackOrigin := endpointOrigin(fallbackEndpoint)

	root := ResolvedProviderRoute{
		ID:         "primary",
		Model:      rootModel,
		Endpoint:   rootEndpoint,
		Credential: "primary",
	}
	out := make([]ResolvedProviderRoute, 0, len(routes)+1)
	out = append(out, root)
	var walk func(parent ResolvedProviderRoute) error
	walk = func(parent ResolvedProviderRoute) error {
		for _, idx := range children[parent.ID] {
			r := routes[idx]
			endpoint := r.Endpoint
			if endpoint == "" {
				endpoint = parent.Endpoint
			}
			declared := r.Credential
			credential := declared
			if credential == "" {
				credential = parent.Credential
			}
			if credential == "" {
				credential = "none"
			}
			if credential == "primary" || credential == "fallback" {
				owner := primaryOrigin
				if credential == "fallback" {
					owner = fallbackOrigin
				}
				if endpointOrigin(endpoint) != owner {
					if declared != "" {
						return fmt.Errorf(
							"providerRoutes[%d] (%s).credential %q cannot be used on endpoint origin %s (owner origin is %s)",
							idx, r.ID, declared, endpointOrigin(endpoint), owner,
						)
					}
					credential = "none"
				}
			}
			if credential == "fallback" && fallbackOrigin != primaryOrigin &&
				strings.TrimSpace(cfg.ProviderAPIKey) != "" && strings.TrimSpace(cfg.FallbackAPIKey) == "" {
				return fmt.Errorf(
					"providerRoutes[%d] (%s) uses fallback credential off the primary origin: set fallbackProviderApiKey (the primary API key is never sent to a different endpoint)",
					idx, r.ID,
				)
			}
			node := ResolvedProviderRoute{
				ID:         r.ID,
				ParentID:   parent.ID,
				Model:      r.Model,
				Endpoint:   endpoint,
				Credential: credential,
			}
			out = append(out, node)
			if err := walk(node); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	if len(out) != len(routes)+1 {
		return nil, errors.New("providerRoutes contains unreachable nodes")
	}
	fallbackUsed := false
	for _, r := range out {
		if r.Credential == "fallback" {
			fallbackUsed = true
			break
		}
	}
	if fallbackUsed && primaryOrigin != fallbackOrigin &&
		strings.TrimSpace(cfg.ProviderAPIKey) != "" && strings.TrimSpace(cfg.FallbackAPIKey) == strings.TrimSpace(cfg.ProviderAPIKey) {
		return nil, errors.New("fallback API key must differ from the primary API key when the fallback endpoint origin differs from the primary endpoint origin")
	}
	return out, nil
}

func supportSettingsConfigured(cfg Config) bool {
	return strings.TrimSpace(cfg.SupportProvider) != "" ||
		strings.TrimSpace(cfg.SupportURL) != "" ||
		strings.TrimSpace(cfg.SupportModel) != "" ||
		strings.TrimSpace(cfg.SupportAPIKey) != "" ||
		cfg.SupportAllowPrivate ||
		len(cfg.SupportProviderOnly) > 0
}

// ValidateProviderConfig validates provider endpoints, optional fallback
// models, the ordered route tree and free-only invariants without any network
// access. It is shared by configstore.Validate and provider construction.
func ValidateProviderConfig(cfg Config) error {
	if strings.TrimSpace(cfg.ProviderURL) != "" {
		if err := validateEndpointURL("providerUrl", cfg.ProviderURL, cfg.ProviderAllowPrivate); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.FallbackURL) != "" {
		if err := validateEndpointURL("fallbackProviderUrl", cfg.FallbackURL, cfg.ProviderAllowPrivate); err != nil {
			return err
		}
	}
	if len(cfg.FallbackModels) > MaxProviderRoutes {
		return fmt.Errorf("fallbackModels has %d entries (limit %d)", len(cfg.FallbackModels), MaxProviderRoutes)
	}
	if len(cfg.ProviderRoutes) > MaxProviderRoutes {
		return fmt.Errorf("providerRoutes has %d entries (limit %d)", len(cfg.ProviderRoutes), MaxProviderRoutes)
	}
	if cfg.ProviderRoutesErr != "" {
		return fmt.Errorf("DIFFOTTER_PROVIDER_ROUTES: %s", cfg.ProviderRoutesErr)
	}
	if cfg.ProviderRouteTimeoutErr != "" {
		return fmt.Errorf("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT: %s", cfg.ProviderRouteTimeoutErr)
	}
	if cfg.ProviderRouteTimeoutSeconds < 0 || cfg.ProviderRouteTimeoutSeconds > 3600 {
		return errors.New("providerRouteTimeoutSeconds must be between 1 and 3600")
	}
	if cfg.ProviderFreeOnly {
		if cfg.ProviderAllowPrivate {
			return errors.New("providerFreeOnly does not allow providerAllowPrivateHttp")
		}
		if strings.TrimSpace(cfg.ProviderURL) != FreeOnlyProviderEndpoint {
			return fmt.Errorf("providerFreeOnly requires providerUrl %s", FreeOnlyProviderEndpoint)
		}
		if !validFreeOnlyModel(cfg.ProviderModel) {
			return fmt.Errorf("providerFreeOnly requires providerModel ending in %s", FreeOnlyModelSuffix)
		}
		if fb := strings.TrimSpace(cfg.FallbackURL); fb != "" && fb != FreeOnlyProviderEndpoint {
			return fmt.Errorf("providerFreeOnly requires fallbackProviderUrl %s or empty", FreeOnlyProviderEndpoint)
		}
		for i, m := range cfg.FallbackModels {
			if !validFreeOnlyModel(strings.TrimSpace(m)) {
				return fmt.Errorf("providerFreeOnly requires fallbackModels[%d] ending in %s", i, FreeOnlyModelSuffix)
			}
		}
		if supportSettingsConfigured(cfg) {
			return errors.New("providerFreeOnly disables optional support settings (supportProvider, supportUrl, supportModel, supportApiKey)")
		}
	}
	if len(cfg.ProviderRoutes) > 0 {
		if _, err := ResolveProviderRoutes(cfg); err != nil {
			return err
		}
	}
	return nil
}
