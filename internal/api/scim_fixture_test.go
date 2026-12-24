package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/oidc"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type scimFixture struct {
	ms             *MemStore
	server         *httptest.Server
	client         *http.Client
	operatorToken  string
	scimToken      string
	principalToken string
	principalID    store.ID
	memberToken    string
	memberID       store.ID
	sessions       *oidc.SessionManager
}

type scimTestResponse struct {
	status int
	header http.Header
	body   []byte
}

func newSCIMFixture(t *testing.T) *scimFixture {
	t.Helper()
	ms := NewMemStore()
	now := time.Now().UTC()
	ms.workspaces["ws1"] = &store.Workspace{ID: "ws1", Name: "ws1", CreatedAt: now}
	ms.repositories["r1"] = &store.Repository{
		ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "101",
		Owner: "octo", Name: "one", FullName: "octo/one", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	ms.repositories["r2"] = &store.Repository{
		ID: "r2", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "102",
		Owner: "octo", Name: "two", FullName: "octo/two", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	fixture := &scimFixture{
		ms:             ms,
		operatorToken:  strings.Repeat("o", 32),
		scimToken:      strings.Repeat("s", 32),
		principalToken: "dot_" + strings.Repeat("p", 40),
		memberToken:    "dot_" + strings.Repeat("m", 40),
		sessions:       oidc.NewSessionManager([]byte(strings.Repeat("k", 32)), time.Hour, false),
	}
	principal := &store.Principal{
		Name: "existing", DisplayName: "Existing User", ExternalID: "existing-external",
		TokenHash: teamTokenHash(fixture.principalToken),
	}
	if err := ms.CreatePrincipal(context.Background(), principal); err != nil {
		t.Fatalf("create existing principal: %v", err)
	}
	fixture.principalID = principal.ID
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{
		PrincipalID: principal.ID, WorkspaceID: "ws1", Capability: "read",
	}); err != nil {
		t.Fatalf("create existing membership: %v", err)
	}
	member := &store.Principal{Name: "member", TokenHash: teamTokenHash(fixture.memberToken)}
	if err := ms.CreatePrincipal(context.Background(), member); err != nil {
		t.Fatalf("create member principal: %v", err)
	}
	fixture.memberID = member.ID

	srv := New(ms,
		WithAPIToken(fixture.operatorToken),
		WithSCIMToken(fixture.scimToken),
		WithTeamMode(true),
		WithOIDC(nil, fixture.sessions, nil, ""),
		WithMeta(ServerMeta{Workspace: "ws1"}),
	)
	mux := http.NewServeMux()
	srv.Mux(mux)
	fixture.server = httptest.NewServer(mux)
	fixture.client = fixture.server.Client()
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *scimFixture) doHTTPRequest(t *testing.T, req *http.Request) scimTestResponse {
	t.Helper()
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s: %v", req.Method, req.URL.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*maxSCIMBodyBytes))
	if err != nil {
		t.Fatalf("read HTTP response: %v", err)
	}
	return scimTestResponse{status: resp.StatusCode, header: resp.Header.Clone(), body: body}
}

func (f *scimFixture) do(t *testing.T, method, path, token string, body any, contentType string) scimTestResponse {
	t.Helper()
	var reader io.Reader
	if body != nil {
		switch value := body.(type) {
		case []byte:
			reader = bytes.NewReader(value)
		case string:
			reader = strings.NewReader(value)
		default:
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		if contentType == "" {
			contentType = "application/json"
			if strings.HasPrefix(path, "/scim/") {
				contentType = scimMediaType
			}
		}
		req.Header.Set("Content-Type", contentType)
	}
	return f.doHTTPRequest(t, req)
}

func (f *scimFixture) doWithSession(t *testing.T, method, path string, principalID store.ID) scimTestResponse {
	t.Helper()
	value, expiry := f.sessions.NewSession(string(principalID))
	req, err := http.NewRequest(method, f.server.URL+path, nil)
	if err != nil {
		t.Fatalf("new session request: %v", err)
	}
	req.AddCookie(f.sessions.SessionCookie(value, expiry))
	return f.doHTTPRequest(t, req)
}

func decodeSCIMTestList[T any](t *testing.T, data []byte) (int, int, []T) {
	t.Helper()
	var page struct {
		TotalResults int `json:"totalResults"`
		StartIndex   int `json:"startIndex"`
		Resources    []T `json:"Resources"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatalf("decode SCIM list: %v: %s", err, data)
	}
	return page.TotalResults, page.StartIndex, page.Resources
}

func decodeSCIMTestUser(t *testing.T, data []byte) scimUserResource {
	t.Helper()
	var user scimUserResource
	if err := json.Unmarshal(data, &user); err != nil {
		t.Fatalf("decode SCIM user: %v: %s", err, data)
	}
	return user
}

func decodeSCIMTestGroup(t *testing.T, data []byte) scimGroupResource {
	t.Helper()
	var group scimGroupResource
	if err := json.Unmarshal(data, &group); err != nil {
		t.Fatalf("decode SCIM group: %v: %s", err, data)
	}
	return group
}
