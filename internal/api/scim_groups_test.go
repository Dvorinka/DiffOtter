package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func scimTestGroupPayload(displayName, externalID, workspace, repository, capability string, memberIDs ...string) map[string]any {
	extension := map[string]any{"workspace": workspace, "capability": capability}
	if repository != "" {
		extension["repository"] = repository
	}
	members := make([]any, 0, len(memberIDs))
	for _, id := range memberIDs {
		members = append(members, map[string]any{"value": id})
	}
	return map[string]any{
		"schemas":                []string{scimGroupSchema, scimGroupExtensionSchema},
		"displayName":            displayName,
		"externalId":             externalID,
		"members":                members,
		scimGroupExtensionSchema: extension,
	}
}

func TestSCIMGroupLifecycleAndMembership(t *testing.T) {
	fixture := newSCIMFixture(t)
	createdResponse := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Reviewers", "group-external", "ws1", "", "review", string(fixture.memberID)), "")
	if createdResponse.status != http.StatusCreated {
		t.Fatalf("create group = %d %s", createdResponse.status, createdResponse.body)
	}
	created := decodeSCIMTestGroup(t, createdResponse.body)
	if created.ID == "" || created.DisplayName != "Reviewers" || created.Extension.Workspace != "ws1" || created.Extension.Capability != "review" || len(created.Members) != 1 {
		t.Fatalf("created group = %+v", created)
	}

	response := fixture.do(t, http.MethodGet, "/v1/me", fixture.memberToken, nil, "")
	if response.status != http.StatusOK || !strings.Contains(string(response.body), `"capability":"review"`) || !strings.Contains(string(response.body), `"operator":false`) {
		t.Fatalf("group member /v1/me = %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodGet, "/v1/metrics", fixture.memberToken, nil, "")
	if response.status != http.StatusForbidden {
		t.Fatalf("group member reached instance route: %d %s", response.status, response.body)
	}

	for _, filter := range []string{`displayName eq "Reviewers"`, `externalId eq "group-external"`} {
		response = fixture.do(t, http.MethodGet, "/scim/v2/Groups?filter="+url.QueryEscape(filter), fixture.scimToken, nil, "")
		total, _, groups := decodeSCIMTestList[scimGroupResource](t, response.body)
		if response.status != http.StatusOK || total != 1 || len(groups) != 1 || groups[0].ID != created.ID {
			t.Fatalf("group filter %q = %d total=%d groups=%+v", filter, response.status, total, groups)
		}
	}
	response = fixture.do(t, http.MethodGet, "/scim/v2/Groups/"+created.ID, fixture.scimToken, nil, "")
	if response.status != http.StatusOK || len(decodeSCIMTestGroup(t, response.body).Members) != 1 {
		t.Fatalf("get group = %d %s", response.status, response.body)
	}

	memberPath := `members[value eq "` + string(fixture.memberID) + `"]`
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Groups/"+created.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("remove", memberPath, nil)), "")
	if response.status != http.StatusOK || len(decodeSCIMTestGroup(t, response.body).Members) != 0 {
		t.Fatalf("remove group member = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, "/v1/repos?workspace=ws1", fixture.memberToken, nil, ""); response.status != http.StatusForbidden {
		t.Fatalf("membership removal did not apply on next request: %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPatch, "/scim/v2/Groups/"+created.ID, fixture.scimToken, scimTestPatch(
		scimTestOperation("add", "members", []any{map[string]any{"value": string(fixture.memberID)}}),
		scimTestOperation("replace", "displayName", "Reviewers Updated"),
	), "")
	patched := decodeSCIMTestGroup(t, response.body)
	if response.status != http.StatusOK || patched.DisplayName != "Reviewers Updated" || len(patched.Members) != 1 {
		t.Fatalf("patch add member and rename = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, "/v1/repos?workspace=ws1", fixture.memberToken, nil, ""); response.status != http.StatusOK {
		t.Fatalf("membership add did not apply on next request: %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPut, "/scim/v2/Groups/"+created.ID, fixture.scimToken,
		scimTestGroupPayload("Reviewers Replaced", "group-external", "ws1", "", "read"), "")
	replaced := decodeSCIMTestGroup(t, response.body)
	if response.status != http.StatusOK || replaced.DisplayName != "Reviewers Replaced" || replaced.Extension.Capability != "read" || len(replaced.Members) != 0 {
		t.Fatalf("replace group = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, "/v1/repos?workspace=ws1", fixture.memberToken, nil, ""); response.status != http.StatusForbidden {
		t.Fatalf("replace members did not remove access: %d %s", response.status, response.body)
	}

	response = fixture.do(t, http.MethodPatch, "/scim/v2/Groups/"+created.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("add", "members", map[string]any{"value": string(fixture.memberID)})), "")
	if response.status != http.StatusOK || len(decodeSCIMTestGroup(t, response.body).Members) != 1 {
		t.Fatalf("add single member = %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodDelete, "/scim/v2/Groups/"+created.ID, fixture.scimToken, nil, "")
	if response.status != http.StatusNoContent {
		t.Fatalf("delete group = %d %s", response.status, response.body)
	}
	if response := fixture.do(t, http.MethodGet, "/v1/repos?workspace=ws1", fixture.memberToken, nil, ""); response.status != http.StatusForbidden {
		t.Fatalf("group delete did not remove access: %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodGet, "/scim/v2/Groups/"+created.ID, fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusNotFound, "")
}

func TestSCIMGroupCapabilitiesAndRepositoryScope(t *testing.T) {
	fixture := newSCIMFixture(t)
	for _, capability := range []string{"read", "review", "operate"} {
		response := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
			scimTestGroupPayload("Capability "+capability, "cap-"+capability, "ws1", "", capability, string(fixture.memberID)), "")
		if response.status != http.StatusCreated {
			t.Fatalf("create %s group = %d %s", capability, response.status, response.body)
		}
		group := decodeSCIMTestGroup(t, response.body)
		me := fixture.do(t, http.MethodGet, "/v1/me", fixture.memberToken, nil, "")
		if me.status != http.StatusOK || !strings.Contains(string(me.body), `"capability":"`+capability+`"`) || !strings.Contains(string(me.body), `"operator":false`) {
			t.Fatalf("%s group /v1/me = %d %s", capability, me.status, me.body)
		}
		if metrics := fixture.do(t, http.MethodGet, "/v1/metrics", fixture.memberToken, nil, ""); metrics.status != http.StatusForbidden {
			t.Fatalf("%s group granted instance operator: %d %s", capability, metrics.status, metrics.body)
		}
		if deleted := fixture.do(t, http.MethodDelete, "/scim/v2/Groups/"+group.ID, fixture.scimToken, nil, ""); deleted.status != http.StatusNoContent {
			t.Fatalf("delete %s group = %d %s", capability, deleted.status, deleted.body)
		}
	}

	createdResponse := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Repository Operators", "repo-operators", "ws1", "octo/one", "operate", string(fixture.memberID)), "")
	created := decodeSCIMTestGroup(t, createdResponse.body)
	if createdResponse.status != http.StatusCreated || created.Extension.Repository != "r1" {
		t.Fatalf("create repository group = %d %s", createdResponse.status, createdResponse.body)
	}
	response := fixture.do(t, http.MethodPatch, "/v1/repos/octo/one", fixture.memberToken, map[string]any{"publishEnabled": true}, "")
	if response.status != http.StatusOK {
		t.Fatalf("repository operate group could not update scoped repo: %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodPatch, "/v1/repos/octo/two", fixture.memberToken, map[string]any{"publishEnabled": true}, "")
	if response.status != http.StatusNotFound {
		t.Fatalf("repository group escaped scope: %d %s", response.status, response.body)
	}
	response = fixture.do(t, http.MethodGet, "/v1/metrics", fixture.memberToken, nil, "")
	if response.status != http.StatusForbidden {
		t.Fatalf("repository operate group granted instance operator: %d %s", response.status, response.body)
	}
}

func TestSCIMGroupValidation(t *testing.T) {
	fixture := newSCIMFixture(t)
	response := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken, map[string]any{
		"displayName": "Missing Extension", "members": []any{},
	}, "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Operator Escalation", "operator-group", "ws1", "", "operator", string(fixture.memberID)), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Missing Repo", "missing-repo", "ws1", "octo/missing", "read", string(fixture.memberID)), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Missing Member", "missing-member", "ws1", "", "read", "missing-principal"), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")

	created := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Unique Group", "unique-group", "ws1", "", "read"), "")
	if created.status != http.StatusCreated {
		t.Fatalf("create unique group = %d %s", created.status, created.body)
	}
	group := decodeSCIMTestGroup(t, created.body)
	duplicate := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Unique Group", "another-external", "ws1", "", "read"), "")
	assertSCIMTestError(t, duplicate, http.StatusConflict, "uniqueness")
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Groups/"+group.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("remove", "displayName", nil)), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "mutability")
	response = fixture.do(t, http.MethodPatch, "/scim/v2/Groups/"+group.ID, fixture.scimToken,
		scimTestPatch(scimTestOperation("remove", `members[value eq "broken]`, nil)), "")
	assertSCIMTestError(t, response, http.StatusBadRequest, "invalidValue")
	response = fixture.do(t, http.MethodDelete, "/scim/v2/Groups/missing", fixture.scimToken, nil, "")
	assertSCIMTestError(t, response, http.StatusNotFound, "")
}

func TestSCIMMemStoreGroupUpdateIsAtomic(t *testing.T) {
	fixture := newSCIMFixture(t)
	created := fixture.do(t, http.MethodPost, "/scim/v2/Groups", fixture.scimToken,
		scimTestGroupPayload("Atomic Group", "atomic-group", "ws1", "", "read", string(fixture.memberID)), "")
	if created.status != http.StatusCreated {
		t.Fatalf("create atomic group = %d %s", created.status, created.body)
	}
	resource := decodeSCIMTestGroup(t, created.body)
	current, err := fixture.ms.GetSCIMGroup(context.Background(), store.ID(resource.ID))
	if err != nil {
		t.Fatalf("GetSCIMGroup: %v", err)
	}
	candidate := *current
	candidate.DisplayName = "Must Not Persist"
	candidate.Capability = "operate"
	if err := fixture.ms.UpdateSCIMGroup(context.Background(), &candidate, []store.ID{"missing-principal"}); err == nil {
		t.Fatal("MemStore group update with missing principal unexpectedly succeeded")
	}
	after, err := fixture.ms.GetSCIMGroup(context.Background(), store.ID(resource.ID))
	if err != nil || after.DisplayName != "Atomic Group" || after.Capability != "read" {
		t.Fatalf("MemStore group update was not atomic: %+v, %v", after, err)
	}
	members, err := fixture.ms.ListSCIMGroupMembers(context.Background(), store.ID(resource.ID))
	if err != nil || len(members) != 1 || members[0].ID != fixture.memberID {
		t.Fatalf("members after rolled back update = %+v, %v", members, err)
	}
}
