package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func scimTestOperation(op, path string, value any) map[string]any {
	operation := map[string]any{"op": op, "path": path}
	if value != nil {
		operation["value"] = value
	}
	return operation
}

func scimTestPatch(operations ...any) map[string]any {
	return map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": operations,
	}
}

func assertSCIMTestError(t *testing.T, response scimTestResponse, status int, scimType string) {
	t.Helper()
	if response.status != status {
		t.Fatalf("status = %d, want %d: %s", response.status, status, response.body)
	}
	if got := response.header.Get("Content-Type"); !strings.HasPrefix(got, scimMediaType) {
		t.Fatalf("error content type = %q", got)
	}
	var payload scimErrorResponse
	if err := json.Unmarshal(response.body, &payload); err != nil {
		t.Fatalf("decode SCIM error: %v: %s", err, response.body)
	}
	if len(payload.Schemas) != 1 || payload.Schemas[0] != scimErrorSchema || payload.Status != strconv.Itoa(status) {
		t.Fatalf("invalid SCIM error envelope: %+v", payload)
	}
	if payload.ScimType != scimType {
		t.Fatalf("scimType = %q, want %q: %+v", payload.ScimType, scimType, payload)
	}
}

func TestSCIMUserLifecycle(t *testing.T) {
	fixture := newSCIMFixture(t)
	createdResponse := fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, map[string]any{
		"schemas":     []string{scimUserSchema},
		"userName":    "alice",
		"displayName": "Alice Example",
		"externalId":  "ext-alice",
		"active":      true,
		"emails":      []any{map[string]any{"value": "alice@example.test", "primary": true}},
	}, "")
	if createdResponse.status != http.StatusCreated {
		t.Fatalf("create user = %d %s", createdResponse.status, createdResponse.body)
	}
	created := decodeSCIMTestUser(t, createdResponse.body)
	if created.ID == "" || created.UserName != "alice" || created.DisplayName != "Alice Example" || created.ExternalID != "ext-alice" || !created.Active {
		t.Fatalf("created user = %+v", created)
	}
	if createdResponse.header.Get("Location") == "" || created.Meta.Location == "" {
		t.Fatalf("missing user location: headers=%v meta=%+v", createdResponse.header, created.Meta)
	}
	stored, err := fixture.ms.GetPrincipal(context.Background(), store.ID(created.ID))
	if err != nil {
		t.Fatalf("get created principal: %v", err)
	}
	if stored.Name != "alice" || stored.DisplayName != "Alice Example" || stored.ExternalID != "ext-alice" || stored.TokenHash == "" || stored.RevokedAt != nil {
		t.Fatalf("stored principal = %+v", stored)
	}

	for _, filter := range []string{`userName eq "alice"`, `externalId eq "ext-alice"`} {
		response := fixture.do(t, http.MethodGet, "/scim/v2/Users?filter="+url.QueryEscape(filter), fixture.scimToken, nil, "")
		if response.status != http.StatusOK {
			t.Fatalf("filter %q = %d %s", filter, response.status, response.body)
		}
		total, _, users := decodeSCIMTestList[scimUserResource](t, response.body)
		if total != 1 || len(users) != 1 || users[0].ID != created.ID {
			t.Fatalf("filter %q total=%d users=%+v", filter, total, users)
		}
	}

	response := fixture.do(t, http.MethodGet, "/scim/v2/Users/"+created.ID, fixture.scimToken, nil, "")
	if response.status != http.StatusOK || decodeSCIMTestUser(t, response.body).ID != created.ID {
		t.Fatalf("get user = %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+created.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("replace", "active", false)), "")
	if response.status != http.StatusOK || decodeSCIMTestUser(t, response.body).Active {
		t.Fatalf("deactivate user = %d %s", response.status, response.body)
	}
	stored, _ = fixture.ms.GetPrincipal(context.Background(), store.ID(created.ID))
	if stored.RevokedAt == nil {
		t.Fatal("deactivated principal is not revoked")
	}
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+created.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("replace", "active", true)), "")
	if response.status != http.StatusOK || !decodeSCIMTestUser(t, response.body).Active {
		t.Fatalf("reactivate user = %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPut, "/scim/v2/Users/"+created.ID, fixture.scimToken, map[string]any{
		"schemas":     []string{scimUserSchema},
		"userName":    "alice-renamed",
		"displayName": "Alice Renamed",
		"externalId":  "ext-alice-renamed",
		"active":      true,
	}, "")
	replaced := decodeSCIMTestUser(t, response.body)
	if response.status != http.StatusOK || replaced.UserName != "alice-renamed" || replaced.ExternalID != "ext-alice-renamed" {
		t.Fatalf("replace user = %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+created.ID, fixture.scimToken, scimTestPatch(
		scimTestOperation("remove", "externalId", nil),
		scimTestOperation("remove", "displayName", nil),
	), "")
	patched := decodeSCIMTestUser(t, response.body)
	if response.status != http.StatusOK || patched.ExternalID != "" || patched.DisplayName != "alice-renamed" {
		t.Fatalf("patch remove = %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodDelete, "/scim/v2/Users/"+created.ID, fixture.scimToken, nil, "")
	if response.status != http.StatusNoContent {
		t.Fatalf("delete user = %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodGet, "/scim/v2/Users/"+created.ID, fixture.scimToken, nil, "")
	if response.status != http.StatusOK || decodeSCIMTestUser(t, response.body).Active {
		t.Fatalf("deleted user should remain as inactive: %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+created.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("add", "active", true)), "")
	if response.status != http.StatusOK || !decodeSCIMTestUser(t, response.body).Active {
		t.Fatalf("reactivate after delete = %d %s", response.status, response.body)
	}

	duplicate := fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, map[string]any{
		"userName": "alice-renamed", "externalId": "another-external",
	}, "")
	assertSCIMTestError(t, duplicate, http.StatusConflict, "uniqueness")

	second := fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, map[string]any{
		"userName": "second", "externalId": "ext-second", "active": false,
	}, "")
	if second.status != http.StatusCreated {
		t.Fatalf("create second user = %d %s", second.status, second.body)
	}
	secondUser := decodeSCIMTestUser(t, second.body)
	secondPrincipal, err := fixture.ms.GetPrincipal(context.Background(), store.ID(secondUser.ID))
	if err != nil || secondUser.Active || secondPrincipal.RevokedAt == nil {
		t.Fatalf("inactive create was not atomic: user=%+v principal=%+v err=%v", secondUser, secondPrincipal, err)
	}
	page := fixture.do(t, http.MethodGet, "/scim/v2/Users?startIndex=2&count=1", fixture.scimToken, nil, "")
	total, start, users := decodeSCIMTestList[scimUserResource](t, page.body)
	if page.status != http.StatusOK || total < 4 || start != 2 || len(users) != 1 {
		t.Fatalf("paginated users = %d total=%d start=%d users=%+v", page.status, total, start, users)
	}
}

func TestSCIMDeactivationRevokesBearerAndSession(t *testing.T) {
	fixture := newSCIMFixture(t)
	path := "/v1/repos?workspace=ws1"
	if response := fixture.do(t, http.MethodGet, path, fixture.principalToken, nil, ""); response.status != http.StatusOK {
		t.Fatalf("initial bearer access = %d %s", response.status, response.body)
	}
	if response := fixture.doWithSession(t, http.MethodGet, path, fixture.principalID); response.status != http.StatusOK {
		t.Fatalf("initial session access = %d %s", response.status, response.body)
	}

	response := fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+string(fixture.principalID), fixture.scimToken,
		scimTestPatch(scimTestOperation("replace", "active", false)), "")
	if response.status != http.StatusOK {
		t.Fatalf("SCIM deactivation = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, path, fixture.principalToken, nil, ""); response.status != http.StatusUnauthorized {
		t.Fatalf("bearer after deactivation = %d, want 401", response.status)
	}
	if response := fixture.doWithSession(t, http.MethodGet, path, fixture.principalID); response.status != http.StatusUnauthorized {
		t.Fatalf("session after deactivation = %d, want 401", response.status)
	}
	if response := fixture.do(t, http.MethodGet, path, fixture.operatorToken, nil, ""); response.status != http.StatusOK {
		t.Fatalf("operator after user deactivation = %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+string(fixture.principalID), fixture.scimToken,
		scimTestPatch(scimTestOperation("replace", "active", true)), "")
	if response.status != http.StatusOK {
		t.Fatalf("SCIM reactivation = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, path, fixture.principalToken, nil, ""); response.status != http.StatusOK {
		t.Fatalf("bearer after reactivation = %d %s", response.status, response.body)
	}
	if response := fixture.doWithSession(t, http.MethodGet, path, fixture.principalID); response.status != http.StatusOK {
		t.Fatalf("session after reactivation = %d %s", response.status, response.body)
	}

	if response := fixture.do(t, http.MethodDelete, "/scim/v2/Users/"+string(fixture.principalID), fixture.scimToken, nil, ""); response.status != http.StatusNoContent {
		t.Fatalf("delete existing user = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, path, fixture.principalToken, nil, ""); response.status != http.StatusUnauthorized {
		t.Fatalf("bearer after delete = %d, want 401", response.status)
	}
	response = fixture.do(t, http.MethodPut, "/scim/v2/Users/"+string(fixture.principalID), fixture.scimToken, map[string]any{
		"userName": "existing", "displayName": "Existing User", "active": true,
	}, "")
	if response.status != http.StatusOK {
		t.Fatalf("replace reactivate = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, path, fixture.principalToken, nil, ""); response.status != http.StatusOK {
		t.Fatalf("bearer after replace reactivation = %d %s", response.status, response.body)
	}
}

func TestSCIMDiscoveryAndRejectedRequests(t *testing.T) {
	fixture := newSCIMFixture(t)
	for _, path := range []string{"/scim/v2/ServiceProviderConfig", "/scim/v2/Schemas", "/scim/v2/ResourceTypes"} {
		response := fixture.do(t, http.MethodGet, path, fixture.scimToken, nil, "")
		if response.status != http.StatusOK || !strings.HasPrefix(response.header.Get("Content-Type"), scimMediaType) {
			t.Fatalf("discovery %s = %d %s", path, response.status, response.body)
		}
		if response.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("discovery %s Cache-Control = %q", path, response.header.Get("Cache-Control"))
		}
	}
	schemasResponse := fixture.do(t, http.MethodGet, "/scim/v2/Schemas", fixture.scimToken, nil, "")
	_, _, schemaResources := decodeSCIMTestList[map[string]any](t, schemasResponse.body)
	for _, resource := range schemaResources {
		schemas, ok := resource["schemas"].([]any)
		if !ok || len(schemas) != 1 || schemas[0] != scimSchemaResourceSchema {
			t.Fatalf("schema resource has wrong schemas: %+v", resource)
		}
	}
	resourceTypesResponse := fixture.do(t, http.MethodGet, "/scim/v2/ResourceTypes", fixture.scimToken, nil, "")
	_, _, resourceTypes := decodeSCIMTestList[map[string]any](t, resourceTypesResponse.body)
	for _, resource := range resourceTypes {
		schemas, ok := resource["schemas"].([]any)
		if !ok || len(schemas) != 1 || schemas[0] != scimResourceTypeSchema {
			t.Fatalf("resource type has wrong schemas: %+v", resource)
		}
	}

	for _, token := range []string{"", fixture.operatorToken, fixture.principalToken, "wrong"} {
		response := fixture.do(t, http.MethodGet, "/scim/v2/Users", token, nil, "")
		assertSCIMTestError(t, response, http.StatusUnauthorized, "")
	}
	response := fixture.do(t, http.MethodGet, "/v1/me", fixture.scimToken, nil, "")
	if response.status != http.StatusUnauthorized {
		t.Fatalf("normal API accepted SCIM token: %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, `{"userName":"json"}`, "application/json")
	assertSCIMTestError(t, response, http.StatusUnsupportedMediaType, "invalidValue")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, `{`, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, bytes.Repeat([]byte(" "), maxSCIMBodyBytes+1), "")
	assertSCIMTestError(t, response, http.StatusRequestEntityTooLarge, "tooMany")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Users", fixture.scimToken, map[string]any{
		"emails": []any{map[string]any{"value": "person@example.test"}},
	}, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodGet, "/scim/v2/Users?filter="+url.QueryEscape(`displayName eq "alice"`), fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidFilter")
	response = fixture.do(t, http.MethodGet, "/scim/v2/Users?count=101", fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodGet, "/scim/v2/Users?startIndex=0", fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodGet, "/scim/v2/Users/missing", fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusNotFound, "")
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Users/"+string(fixture.principalID), fixture.scimToken, scimTestPatch(), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")

	shared := strings.Repeat("x", 32)
	srv := New(NewMemStore(), WithAPIToken(shared), WithSCIMToken(shared), WithTeamMode(true))
	mux := http.NewServeMux()
	srv.Mux(mux)
	req := httptest.NewRequest(http.MethodGet, "/scim/v2/ServiceProviderConfig", nil)
	req.Header.Set("Authorization", "Bearer "+shared)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("shared operator and SCIM credential accepted on SCIM: %d", rec.Code)
	}
}
