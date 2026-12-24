package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func teamCLIRequest(t *testing.T, handler http.Handler, method, path, token string) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(nil))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec, rec.Body.Bytes()
}

func TestPrincipalCLIAndTeamModePersistence(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "team-ws"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	installID := int64(990001)
	if err := pgStore.UpsertInstallation(ctx, &store.Installation{
		ID: installID, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
	}); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: installID, ProviderRepository: "990002",
		Owner: "octo", Name: "app", FullName: "octo/app",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	code, out, errOut := runCLI(t, t.TempDir(), "principal", "create", "alice", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal create: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	token := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "token=") {
			token = strings.TrimPrefix(line, "token=")
		}
	}
	if !strings.HasPrefix(token, "dot_") || len(token) != 47 {
		t.Fatalf("token = %q, want dot_ plus 43 url-safe chars", token)
	}
	if strings.Contains(out, "TokenHash") {
		t.Fatalf("create output leaked token hash: %q", out)
	}
	alice, err := pgStore.GetPrincipalByName(ctx, "alice")
	if err != nil {
		t.Fatalf("GetPrincipalByName: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	if alice.TokenHash != hex.EncodeToString(sum[:]) || alice.TokenHash == token {
		t.Fatalf("stored token hash mismatch")
	}
	if code, _, _ := runCLI(t, t.TempDir(), "principal", "create", "alice", "--dsn", testDSN); code != 1 {
		t.Fatalf("duplicate principal create code=%d, want 1", code)
	}

	code, out, errOut = runCLI(t, t.TempDir(), "principal", "grant", "alice", "--workspace", ws.Name, "--repo", "octo/app", "--capability", "read", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "capability=read") || !strings.Contains(out, "principal=alice") {
		t.Fatalf("principal grant: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if code, out2, _ := runCLI(t, t.TempDir(), "principal", "grant", "alice", "--workspace", string(ws.ID), "--repo", "octo/app", "--capability", "read", "--dsn", testDSN); code != 0 || !strings.Contains(out2, "membership ") {
		t.Fatalf("idempotent grant: code=%d stdout=%q", code, out2)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "principal", "list", "--format", "json", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal list json: code=%d stderr=%q", code, errOut)
	}
	if strings.Contains(out, token) || !strings.Contains(out, "alice") || !strings.Contains(out, "octo/app") && !strings.Contains(out, string(repo.ID)) {
		t.Fatalf("principal list json unexpected: %q", out)
	}
	var listed []struct {
		Name        string `json:"name"`
		Memberships []struct {
			Capability string `json:"capability"`
		} `json:"memberships"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 1 || listed[0].Name != "alice" || len(listed[0].Memberships) != 1 {
		t.Fatalf("principal list json = %q err=%v", out, err)
	}

	// Start an API server against Postgres in team mode.
	newServer := func(st *postgres.Store) *httptest.Server {
		srv := api.New(st, api.WithAPIToken("operator-token"), api.WithTeamMode(true), api.WithMeta(api.ServerMeta{Workspace: ws.Name}))
		mux := http.NewServeMux()
		srv.Mux(mux)
		return httptest.NewServer(mux)
	}
	first := newServer(pgStore)
	defer first.Close()
	rec, body := teamCLIRequest(t, first.Config.Handler, http.MethodGet, "/v1/me?workspace="+ws.Name, token)
	if rec.Code != 200 || !strings.Contains(string(body), `"name":"alice"`) || !strings.Contains(string(body), `"capability":"read"`) {
		t.Fatalf("alice /v1/me = %d %s", rec.Code, body)
	}
	rec, body = teamCLIRequest(t, first.Config.Handler, http.MethodGet, "/v1/repos?workspace="+ws.Name, token)
	if rec.Code != 200 || !strings.Contains(string(body), `"fullName":"octo/app"`) {
		t.Fatalf("alice repos = %d %s", rec.Code, body)
	}

	// Restart: open a fresh store and server; the principal survives.
	restarted, err := postgres.Open(testDSN)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer func() { _ = restarted.Close() }()
	second := newServer(restarted)
	defer second.Close()
	rec, body = teamCLIRequest(t, second.Config.Handler, http.MethodGet, "/v1/me?workspace="+ws.Name, token)
	if rec.Code != 200 || !strings.Contains(string(body), `"name":"alice"`) {
		t.Fatalf("restarted /v1/me = %d %s", rec.Code, body)
	}

	// Revoke principal; next request returns 401 and list reports revoked.
	code, out, errOut = runCLI(t, t.TempDir(), "principal", "revoke", "alice", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "status=revoked") {
		t.Fatalf("principal revoke: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	rec, _ = teamCLIRequest(t, second.Config.Handler, http.MethodGet, "/v1/repos?workspace="+ws.Name, token)
	if rec.Code != 401 {
		t.Fatalf("revoked token request = %d, want 401", rec.Code)
	}
	code, out, _ = runCLI(t, t.TempDir(), "principal", "list", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "status=revoked") {
		t.Fatalf("list after revoke: code=%d stdout=%q", code, out)
	}

	// Scoped grant revoke removes only the matching membership.
	if code, _, errOut := runCLI(t, t.TempDir(), "principal", "create", "bob", "--dsn", testDSN); code != 0 {
		t.Fatalf("create bob: code=%d stderr=%q", code, errOut)
	}
	if code, _, errOut := runCLI(t, t.TempDir(), "principal", "grant", "bob", "--workspace", ws.Name, "--capability", "review", "--dsn", testDSN); code != 0 {
		t.Fatalf("grant bob: code=%d stderr=%q", code, errOut)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "principal", "revoke", "bob", "--workspace", ws.Name, "--capability", "review", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "revoked 1 membership(s) for bob") {
		t.Fatalf("scoped revoke: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	bob, err := pgStore.GetPrincipalByName(ctx, "bob")
	if err != nil || bob.RevokedAt != nil {
		t.Fatalf("bob after scoped revoke = %+v err=%v, want active principal", bob, err)
	}
	memberships, err := pgStore.ListMemberships(ctx, bob.ID)
	if err != nil || len(memberships) != 0 {
		t.Fatalf("bob memberships after scoped revoke = %+v err=%v", memberships, err)
	}
}

func TestTeamModeStartupRequiresPostgresAndToken(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "missing.config.json")
	t.Setenv("DIFFOTTER_TEAM_MODE", "true")
	t.Setenv("DIFFOTTER_API_TOKEN", "operator-token")
	code, out, errOut := runCLI(t, t.TempDir(), "api", "serve", "--demo", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "requires --dsn") {
		t.Fatalf("team mode demo: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	t.Setenv("DIFFOTTER_API_TOKEN", "")
	code, out, errOut = runCLI(t, t.TempDir(), "api", "serve", "--dsn", "host=127.0.0.1 port=1 user=x dbname=x", "--config", cfgPath)
	if code != 2 || out != "" || !strings.Contains(errOut, "requires an operator token") {
		t.Fatalf("team mode no token: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestPrincipalLinkUnlinkCLI(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()

	code, out, errOut := runCLI(t, t.TempDir(), "principal", "create", "alice", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal create: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Link requires both flags.
	code, _, errOut = runCLI(t, t.TempDir(), "principal", "link", "alice", "--oidc-issuer", "https://idp.example.com", "--dsn", testDSN)
	if code != 2 || !strings.Contains(errOut, "both required") {
		t.Fatalf("link missing subject: code=%d stderr=%q", code, errOut)
	}

	// Link with both flags succeeds.
	code, out, errOut = runCLI(t, t.TempDir(), "principal", "link", "alice",
		"--oidc-issuer", "https://idp.example.com", "--oidc-subject", "user-123", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal link: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "oidc_issuer=https://idp.example.com") || !strings.Contains(out, "oidc_subject=user-123") {
		t.Fatalf("link output = %q", out)
	}

	alice, err := pgStore.GetPrincipalByName(ctx, "alice")
	if err != nil {
		t.Fatalf("GetPrincipalByName: %v", err)
	}
	if alice.OIDCIssuer != "https://idp.example.com" || alice.OIDCSubject != "user-123" {
		t.Fatalf("alice OIDC fields = %+v", alice)
	}

	// Lookup by OIDC identity works.
	found, err := pgStore.GetPrincipalByOIDC(ctx, "https://idp.example.com", "user-123")
	if err != nil || found.ID != alice.ID {
		t.Fatalf("GetPrincipalByOIDC = %+v err=%v", found, err)
	}

	// Linking a second principal to the same identity fails.
	code, _, _ = runCLI(t, t.TempDir(), "principal", "create", "bob", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal create bob: code=%d", code)
	}
	code, _, errOut = runCLI(t, t.TempDir(), "principal", "link", "bob",
		"--oidc-issuer", "https://idp.example.com", "--oidc-subject", "user-123", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("duplicate link: code=%d stderr=%q, want 1", code, errOut)
	}

	// Unknown principal.
	code, _, errOut = runCLI(t, t.TempDir(), "principal", "link", "nonexistent",
		"--oidc-issuer", "https://idp.example.com", "--oidc-subject", "user-999", "--dsn", testDSN)
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("link unknown: code=%d stderr=%q", code, errOut)
	}

	// Unlink clears the identity.
	code, out, errOut = runCLI(t, t.TempDir(), "principal", "unlink", "alice", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("principal unlink: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	alice, err = pgStore.GetPrincipalByName(ctx, "alice")
	if err != nil {
		t.Fatalf("GetPrincipalByName after unlink: %v", err)
	}
	if alice.OIDCIssuer != "" || alice.OIDCSubject != "" {
		t.Fatalf("alice still has OIDC fields after unlink: %+v", alice)
	}
	if _, err := pgStore.GetPrincipalByOIDC(ctx, "https://idp.example.com", "user-123"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetPrincipalByOIDC after unlink = %v, want ErrNotFound", err)
	}

	// The bearer token still works after unlink (token-hash principals unaffected).
	if alice.TokenHash == "" {
		t.Fatal("alice token hash was cleared by unlink")
	}
}
