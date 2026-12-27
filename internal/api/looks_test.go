package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestReviewLooksSaveReplaceDelete(t *testing.T) {
	_, mux := newStudioFixture(t)
	call := func(method, path, body string) (int, string) {
		rec := studioRequest(mux, method, path, body)
		return rec.Code, rec.Body.String()
	}
	list := func() ReviewLooksResponse {
		_, body := call(http.MethodGet, "/v1/settings/looks?workspace=ws1", "")
		var out ReviewLooksResponse
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if l := list(); len(l.BuiltIn) != 6 || len(l.Saved) != 0 || !strings.HasSuffix(l.ImageBaseURL, "/DiffOtter/main/assets/review") {
		t.Fatalf("first list = %+v", l)
	}
	for _, body := range []string{
		`{"workspace":"ws1","name":"Ours","appearance":{"look":"charts","heroImageBaseUrl":"https://static.example.com/x"}}`,
		`{"workspace":"ws1","name":"Ours","appearance":{"look":"charts","note":"Ask in web"}}`,
	} {
		if code, out := call(http.MethodPost, "/v1/settings/looks", body); code != http.StatusOK || strings.Contains(out, "static.example.com") {
			t.Fatalf("save = %d %s", code, out)
		}
	}
	saved := list().Saved
	if len(saved) != 1 || saved[0].Appearance.Note != "Ask in web" {
		t.Fatalf("saving under the same name must replace: %+v", saved)
	}
	for body, want := range map[string]int{
		`{"workspace":"ws1","name":"plain","appearance":{}}`:           http.StatusConflict,
		`{"workspace":"ws1","name":" ","appearance":{}}`:               http.StatusBadRequest,
		`{"workspace":"ws1","name":"x","appearance":{"look":"nope"}}`:  http.StatusBadRequest,
		`{"workspace":"ws1","name":"x","appearance":{"unknown":true}}`: http.StatusBadRequest,
	} {
		if code, out := call(http.MethodPost, "/v1/settings/looks", body); code != want {
			t.Errorf("%s = %d %s, want %d", body, code, out, want)
		}
	}
	del := "" + "/v1/settings/looks/" + saved[0].ID + "?workspace=ws1"
	if code, _ := call(http.MethodDelete, del, ""); code != http.StatusOK {
		t.Errorf("delete = %d", code)
	}
	if code, _ := call(http.MethodDelete, del, ""); code != http.StatusNotFound {
		t.Errorf("second delete = %d", code)
	}
}

func TestPublishedImageBaseIsPinnedToARelease(t *testing.T) {
	for version, ref := range map[string]string{"2.1.0": "/v2.1.0/", "2.2.0-rc1": "/main/", "": "/main/"} {
		if got := publishedImageBase(version); !strings.Contains(got, ref) {
			t.Errorf("version %q uses %s, want %s", version, got, ref)
		}
	}
}

func TestStudioPreviewExample(t *testing.T) {
	_, mux := newStudioFixture(t)
	call := func(method, path, body string) (int, string) {
		rec := studioRequest(mux, method, path, body)
		return rec.Code, rec.Body.String()
	}
	for example, want := range map[string]int{"findings": 200, "clean": 200, "partial": 200, "nope": 400} {
		code, out := call(http.MethodPost, "/v1/settings/studio/preview",
			`{"workspace":"ws1","example":"`+example+`","policyJson":"{\"schemaVersion\":1,\"output\":{\"appearance\":{\"look\":\"plain\"}}}"}`)
		if code != want || (want == 200 && (!strings.Contains(out, `"previewAvailable":true`) || strings.Contains(out, "What changed"))) {
			t.Errorf("%s = %d %.300s", example, code, out)
		}
	}
}

// A saved look must reach the published review without the caller repeating it.
func TestSavedLookReachesPublishPreview(t *testing.T) {
	_, mux := newStudioFixture(t)
	preview := func() string {
		rec := studioRequest(mux, http.MethodPost, "/v1/runs/run1/publish-preview", `{}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("publish preview = %d %s", rec.Code, rec.Body.String())
		}
		var out PublishIntent
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.SummaryBody
	}
	if !strings.Contains(preview(), "## What changed") {
		t.Fatal("the default output lost its change table")
	}
	put := studioRequest(mux, http.MethodPut, "/v1/settings/studio", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"output":{"appearance":{"look":"plain","note":"Our own line"}}}`}))
	if put.Code != http.StatusOK {
		t.Fatalf("save = %d %s", put.Code, put.Body.String())
	}
	if body := preview(); strings.Contains(body, "## What changed") || !strings.Contains(body, "Our own line") {
		t.Fatalf("the saved look did not reach the review\n%s", body)
	}
}

var _ store.ReviewLookStore = (*MemStore)(nil)
var _ publish.OverrideReader = (*MemStore)(nil)
