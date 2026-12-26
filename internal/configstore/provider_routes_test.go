package configstore

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestResolveProviderRoutesDFSOrderEndpointAndCredentialInheritance(t *testing.T) {
	root := "http://127.0.0.1:11434/v1/chat/completions"
	other := "http://127.0.0.1:9200/v1/chat/completions"
	cfg := Config{
		ProviderURL:    root,
		ProviderModel:  "root-model",
		ProviderAPIKey: "primary-secret",
		ProviderRoutes: []ProviderRoute{
			{ID: "b", ParentID: "primary", Model: "model-b", Credential: "none"},
			{ID: "a1", ParentID: "a", Model: "model-a1", Endpoint: other},
			{ID: "a", ParentID: "primary", Model: "model-a", Endpoint: other},
			{ID: "a2", ParentID: "a", Model: "model-a2", Endpoint: root, Credential: "primary"},
			{ID: "a3", ParentID: "a", Model: "model-a3", Endpoint: root},
		},
	}
	got, err := ResolveProviderRoutes(cfg)
	if err != nil {
		t.Fatalf("ResolveProviderRoutes: %v", err)
	}
	wantIDs := []string{"primary", "b", "a", "a1", "a2", "a3"}
	if len(got) != len(wantIDs) {
		t.Fatalf("resolved = %+v", got)
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("order[%d] = %q, want %q (all=%+v)", i, got[i].ID, id, got)
		}
	}
	if got[0].Credential != "primary" || got[0].Endpoint != root || got[0].ParentID != "" {
		t.Fatalf("root = %+v", got[0])
	}
	if got[1].Endpoint != root || got[1].Credential != "none" {
		t.Fatalf("explicit none route = %+v", got[1])
	}
	if got[2].Endpoint != other || got[2].Credential != "none" {
		t.Fatalf("off-origin inherited credential must drop to none: %+v", got[2])
	}
	if got[3].Endpoint != other || got[3].Credential != "none" {
		t.Fatalf("child inherits parent endpoint and effective none credential: %+v", got[3])
	}
	if got[4].Endpoint != root || got[4].Credential != "primary" {
		t.Fatalf("explicit primary back on primary origin = %+v", got[4])
	}
	if got[5].Endpoint != root || got[5].Credential != "none" {
		t.Fatalf("credential must stay dropped after leaving origin: %+v", got[5])
	}
}

func TestResolveProviderRoutesSameOriginCredentialInheritance(t *testing.T) {
	root := "http://127.0.0.1:11434/v1/chat/completions"
	cfg := Config{
		ProviderURL:   root,
		ProviderModel: "root-model",
		ProviderRoutes: []ProviderRoute{
			{ID: "child", ParentID: "primary", Model: "child-model"},
			{ID: "grand", ParentID: "child", Model: "grand-model", Endpoint: "http://127.0.0.1:11434/v2/chat/completions"},
		},
	}
	got, err := ResolveProviderRoutes(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if r.Credential != "primary" {
			t.Fatalf("same-origin route %q credential = %q, want primary", r.ID, r.Credential)
		}
	}
}

func TestResolveProviderRoutesCredentialOwnershipAndKeyReuse(t *testing.T) {
	primary := "https://primary.example.test/v1/chat/completions"
	fallback := "https://fallback.example.test/v1/chat/completions"
	// Explicit primary credential off its owner origin is rejected.
	if _, err := ResolveProviderRoutes(Config{
		ProviderURL:   primary,
		ProviderModel: "m1",
		ProviderRoutes: []ProviderRoute{
			{ID: "bad", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "primary"},
		},
	}); err == nil || !strings.Contains(err.Error(), "credential \"primary\" cannot be used") {
		t.Fatalf("explicit primary off origin accepted or wrong error: %v", err)
	}
	// Explicit fallback credential is restricted to the fallback owner origin.
	if _, err := ResolveProviderRoutes(Config{
		ProviderURL:    primary,
		ProviderModel:  "m1",
		FallbackURL:    fallback,
		FallbackAPIKey: "fb-key",
		ProviderRoutes: []ProviderRoute{
			{ID: "ok", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "fallback"},
			{ID: "bad", ParentID: "ok", Model: "m3", Endpoint: primary, Credential: "fallback"},
		},
	}); err == nil || !strings.Contains(err.Error(), "credential \"fallback\" cannot be used") {
		t.Fatalf("explicit fallback off origin accepted or wrong error: %v", err)
	}
	// Reusing the primary key as the fallback key on another origin is rejected.
	if _, err := ResolveProviderRoutes(Config{
		ProviderURL:    primary,
		ProviderModel:  "m1",
		ProviderAPIKey: "same-key",
		FallbackURL:    fallback,
		FallbackAPIKey: "same-key",
		ProviderRoutes: []ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "fallback"},
		},
	}); err == nil || !strings.Contains(err.Error(), "must differ") {
		t.Fatalf("same key across origins accepted or wrong error: %v", err)
	}
	// Different fallback key on fallback origin is accepted; inherited
	// primary on the off-origin child drops to none.
	got, err := ResolveProviderRoutes(Config{
		ProviderURL:    primary,
		ProviderModel:  "m1",
		ProviderAPIKey: "primary-key",
		FallbackURL:    fallback,
		FallbackAPIKey: "fb-key",
		ProviderRoutes: []ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "fallback"},
			{ID: "child", ParentID: "fb", Model: "m3", Endpoint: primary},
		},
	})
	if err != nil {
		t.Fatalf("valid fallback credential rejected: %v", err)
	}
	if got[1].Credential != "fallback" || got[2].Credential != "none" {
		t.Fatalf("resolved credentials = %+v", got)
	}
	// Keyless cross-origin fallback credential is allowed (no credential to leak).
	if _, err := ResolveProviderRoutes(Config{
		ProviderURL:    primary,
		ProviderModel:  "m1",
		ProviderAPIKey: "primary-key",
		FallbackURL:    fallback,
		ProviderRoutes: []ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "fallback"},
		},
	}); err == nil || !strings.Contains(err.Error(), "set fallbackProviderApiKey") {
		t.Fatalf("missing cross-origin fallback key accepted or wrong error: %v", err)
	}
	if _, err := ResolveProviderRoutes(Config{
		ProviderURL:   primary,
		ProviderModel: "m1",
		FallbackURL:   fallback,
		ProviderRoutes: []ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "m2", Endpoint: fallback, Credential: "fallback"},
		},
	}); err != nil {
		t.Fatalf("keyless cross-origin fallback should be allowed: %v", err)
	}
}

func TestValidateProviderRoutesRejectsInvalidGraphs(t *testing.T) {
	valid := Config{
		ProviderURL:   "http://127.0.0.1:11434/v1/chat/completions",
		ProviderModel: "root",
		ProviderRoutes: []ProviderRoute{
			{ID: "a", ParentID: "primary", Model: "m-a"},
			{ID: "b", ParentID: "a", Model: "m-b"},
		},
	}
	if err := Validate(valid); err != nil {
		t.Fatalf("valid tree rejected: %v", err)
	}
	tooMany := make([]ProviderRoute, MaxProviderRoutes+1)
	for i := range tooMany {
		tooMany[i] = ProviderRoute{ID: fmt.Sprintf("r%d", i), ParentID: "primary", Model: "m"}
	}
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"reserved primary id", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "primary", ParentID: "primary", Model: "m"}}}, "reserved"},
		{"duplicate id", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m"}, {ID: "a", ParentID: "primary", Model: "m2"}}}, "duplicated"},
		{"bad id", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "Bad ID", ParentID: "primary", Model: "m"}}}, "id must match"},
		{"missing parent id", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", Model: "m"}}}, "parentId is required"},
		{"self cycle", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "a", Model: "m"}}}, "cycle"},
		{"two node cycle", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "b", Model: "m"}, {ID: "b", ParentID: "a", Model: "m"}}}, "cycle"},
		{"orphan parent", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "missing", Model: "m"}}}, "not a configured route"},
		{"bad parent format", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: strings.Repeat("p", 70), Model: "m"}}}, "parentId must reference"},
		{"bad credential", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m", Credential: "other"}}}, "credential"},
		{"empty model", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "  "}}}, "model must be"},
		{"newline model", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m\nx"}}}, "model must be"},
		{"invalid endpoint", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m", Endpoint: "http://169.254.169.254/latest"}}}, "endpoint"},
		{"huge endpoint", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m", Endpoint: "https://example.test/" + strings.Repeat("x", 2100)}}}, "limit 2048"},
		{"missing root model", Config{ProviderURL: valid.ProviderURL, ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m"}}}, "providerModel is required"},
		{"missing root url", Config{ProviderModel: "root", ProviderRoutes: []ProviderRoute{{ID: "a", ParentID: "primary", Model: "m"}}}, "providerUrl is required"},
		{"too many routes", Config{ProviderURL: valid.ProviderURL, ProviderModel: "root", ProviderRoutes: tooMany}, "limit 256"},
		{"too many fallback models", Config{FallbackModels: make([]string, MaxProviderRoutes+1)}, "limit 256"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestValidateProviderFreeOnlyRules(t *testing.T) {
	exact := FreeOnlyProviderEndpoint
	valid := Config{
		ProviderURL:      exact,
		ProviderModel:    "vendor/alpha:free",
		ProviderFreeOnly: true,
		ProviderAPIKey:   "or-key",
		FallbackModels:   []string{"vendor/beta:free"},
		FallbackURL:      exact,
		ProviderRoutes: []ProviderRoute{
			{ID: "b", ParentID: "primary", Model: "vendor/beta:free"},
			{ID: "a", ParentID: "primary", Model: "vendor/alpha:free", Endpoint: exact, Credential: "primary"},
			{ID: "a1", ParentID: "a", Model: "vendor/gamma:free", Credential: "none"},
		},
	}
	if err := Validate(valid); err != nil {
		t.Fatalf("valid free-only config rejected: %v", err)
	}
	if _, err := ResolveProviderRoutes(valid); err != nil {
		t.Fatalf("valid free-only routes rejected: %v", err)
	}
	for _, route := range []ProviderRoute{
		{ID: "b", ParentID: "primary", Model: "vendor/beta"},
		{ID: "b", ParentID: "primary", Model: "vendor/beta:free", Endpoint: "https://openrouter.ai/api/v1/chat/completions/"},
		{ID: "b", ParentID: "primary", Model: "vendor/beta:free", Endpoint: "https://other.example.test/v1/chat/completions"},
	} {
		cfg := valid
		cfg.ProviderRoutes = []ProviderRoute{route}
		if err := Validate(cfg); err == nil {
			t.Fatalf("invalid free-only route accepted: %+v", route)
		}
	}
	zdr := true
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"wrong endpoint", Config{ProviderFreeOnly: true, ProviderURL: "https://openrouter.ai/api/v1/chat/completions/", ProviderModel: "m:free"}, "requires providerUrl"},
		{"paid primary model", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "vendor/model"}, ":free"},
		{"bare suffix model", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: ":free"}, ":free"},
		{"paid fallback model", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", FallbackModels: []string{"b:free", "paid"}}, "fallbackModels"},
		{"fallback url override", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", FallbackURL: "https://other.example.test/v1"}, "fallbackProviderUrl"},
		{"private http override", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", ProviderAllowPrivate: true}, "providerAllowPrivateHttp"},
		{"support provider", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportProvider: "jev"}, "support"},
		{"support url", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportURL: "https://openrouter.ai/api/v1/decisions"}, "support"},
		{"support model", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportModel: "typesafe/jev-1.14"}, "support"},
		{"support key", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportAPIKey: "secret"}, "support"},
		{"support provider only", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportProviderOnly: []string{"typesafe"}}, "support"},
		{"support allow private", Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportAllowPrivate: true}, "support"},
		{"free only missing url", Config{ProviderFreeOnly: true, ProviderModel: "a:free"}, "requires providerUrl"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
	// A leftover ZDR preference alone is not an active support model and must
	// not make switching to free-only impossible after support fields clear.
	ok := Config{ProviderFreeOnly: true, ProviderURL: exact, ProviderModel: "a:free", SupportZDR: &zdr}
	if err := Validate(ok); err != nil {
		t.Fatalf("free-only with inactive supportZdr rejected: %v", err)
	}
}

func TestProviderRoutesMergeRedactionAndEnv(t *testing.T) {
	existing := Config{
		ProviderFreeOnly: true,
		ProviderRoutes:   []ProviderRoute{{ID: "old", ParentID: "primary", Model: "m"}},
		ProviderAPIKey:   "primary-secret",
	}
	merged := MergeUpdate(existing, Config{
		ProviderFreeOnly: true,
		ProviderRoutes: []ProviderRoute{
			{ID: " a ", ParentID: " primary ", Model: " m ", Endpoint: " https://openrouter.ai/api/v1/chat/completions ", Credential: " none "},
			{ID: "b", ParentID: "a", Model: "m2"},
		},
	}, ClearSecrets{})
	wantRoutes := []ProviderRoute{
		{ID: "a", ParentID: "primary", Model: "m", Endpoint: FreeOnlyProviderEndpoint, Credential: "none"},
		{ID: "b", ParentID: "a", Model: "m2"},
	}
	if !reflect.DeepEqual(merged.ProviderRoutes, wantRoutes) || !merged.ProviderFreeOnly || merged.ProviderAPIKey != "primary-secret" {
		t.Fatalf("merged = %+v", merged)
	}
	cleared := MergeUpdate(existing, Config{ProviderFreeOnly: false, ProviderRoutes: []ProviderRoute{}}, ClearSecrets{})
	if len(cleared.ProviderRoutes) != 0 || cleared.ProviderFreeOnly {
		t.Fatalf("routes/freeOnly did not clear: %+v", cleared)
	}

	red := Redacted(Config{ProviderRoutes: wantRoutes})
	if len(red.ProviderRoutes) != len(wantRoutes) {
		t.Fatalf("redacted routes = %+v", red.ProviderRoutes)
	}
	red.ProviderRoutes[0].Model = "mutated"
	if wantRoutes[0].Model != "m" {
		t.Fatal("Redacted mutated original route slice")
	}

	t.Setenv("DIFFOTTER_PROVIDER_FREE_ONLY", "true")
	t.Setenv("DIFFOTTER_PROVIDER_ROUTES", `[{"id":"env","parentId":"primary","model":"env/model:free"}]`)
	resolved := ResolveEnv(Config{ProviderURL: FreeOnlyProviderEndpoint, ProviderModel: "root:free"})
	if !resolved.ProviderFreeOnly || len(resolved.ProviderRoutes) != 1 || resolved.ProviderRoutes[0].ID != "env" {
		t.Fatalf("env routes not applied: %+v", resolved)
	}
	if err := Validate(resolved); err != nil {
		t.Fatalf("env free-only config rejected: %v", err)
	}
	t.Setenv("DIFFOTTER_PROVIDER_ROUTES", `[{"id":"env","parentId":"primary","model":"m","unknown":true}]`)
	bad := ResolveEnv(Config{ProviderURL: FreeOnlyProviderEndpoint, ProviderModel: "root:free", ProviderFreeOnly: true})
	if err := Validate(bad); err == nil || !strings.Contains(err.Error(), "DIFFOTTER_PROVIDER_ROUTES") {
		t.Fatalf("malformed env routes error = %v", err)
	}
	t.Setenv("DIFFOTTER_PROVIDER_ROUTES", "")
}

func TestProviderRouteTimeoutEnvParsingAndPreservation(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT", "90s")
	cfg := ResolveEnv(Config{ProviderRouteTimeoutSeconds: 30})
	if cfg.ProviderRouteTimeoutErr != "" || cfg.ProviderRouteTimeoutSeconds != 90 {
		t.Fatalf("duration env resolved = %d err=%q, want 90", cfg.ProviderRouteTimeoutSeconds, cfg.ProviderRouteTimeoutErr)
	}
	t.Setenv("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT", "45")
	cfg = ResolveEnv(Config{})
	if cfg.ProviderRouteTimeoutErr != "" || cfg.ProviderRouteTimeoutSeconds != 45 {
		t.Fatalf("seconds env resolved = %d err=%q, want 45", cfg.ProviderRouteTimeoutSeconds, cfg.ProviderRouteTimeoutErr)
	}
	t.Setenv("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT", "not-a-duration")
	cfg = ResolveEnv(Config{})
	if cfg.ProviderRouteTimeoutErr == "" || Validate(cfg) == nil || !strings.Contains(Validate(cfg).Error(), "DIFFOTTER_PROVIDER_ROUTE_TIMEOUT") {
		t.Fatalf("invalid env accepted: err=%q validate=%v", cfg.ProviderRouteTimeoutErr, Validate(cfg))
	}
	t.Setenv("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT", "")
	existing := Config{ProviderURL: "http://127.0.0.1:11434/v1/chat/completions", ProviderModel: "m", ProviderRouteTimeoutSeconds: 75}
	incoming := Config{ProviderURL: existing.ProviderURL, ProviderModel: existing.ProviderModel}
	merged := MergeUpdate(existing, incoming, ClearSecrets{})
	if merged.ProviderRouteTimeoutSeconds != 75 {
		t.Fatalf("route timeout not preserved across Setup-style update: %d", merged.ProviderRouteTimeoutSeconds)
	}
	if err := Validate(Config{ProviderRouteTimeoutSeconds: 3601}); err == nil {
		t.Fatal("route timeout > 3600 accepted")
	}
}
