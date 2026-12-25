package azuredevops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const minimalEvent = `{"id":"evt-1","eventType":"git.pullrequest.created","resource":{}}`

func TestReadDeliveryBasicAndHMAC(t *testing.T) {
	secret := []byte("azure-secret")
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("diffotter:azure-secret"))
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/azuredevops", strings.NewReader(minimalEvent))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", basic)
	d, err := ReadDelivery(req, secret, 4096)
	if err != nil {
		t.Fatalf("basic ReadDelivery: %v", err)
	}
	if d.Forge != Forge || d.Event != "git.pullrequest.created" || d.DeliveryID != "evt-1" || len(d.Body) != len(minimalEvent) {
		t.Fatalf("basic delivery = %+v", d)
	}
	// Header activity id overrides body id when present.
	req = httptest.NewRequest(http.MethodPost, "/v1/hooks/azuredevops", strings.NewReader(minimalEvent))
	req.Header.Set("Authorization", basic)
	req.Header.Set(ActivityHeader, "activity-123")
	if d, err = ReadDelivery(req, secret, 4096); err != nil || d.DeliveryID != "activity-123" {
		t.Fatalf("activity header delivery = %+v err=%v", d, err)
	}

	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(minimalEvent))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	req = httptest.NewRequest(http.MethodPost, "/v1/hooks/azuredevops", strings.NewReader(minimalEvent))
	req.Header.Set(SignatureHeader, sig)
	if d, err = ReadDelivery(req, secret, 4096); err != nil || d.DeliveryID != "evt-1" {
		t.Fatalf("hmac ReadDelivery = %+v err=%v", d, err)
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/hooks/azuredevops", strings.NewReader(minimalEvent))
	req.Header.Set(AzureSignatureHeader, sig)
	if _, err = ReadDelivery(req, secret, 4096); err != nil {
		t.Fatalf("azure signature header: %v", err)
	}

	// Wrong basic password, malformed headers, missing auth, bad content type, oversized body.
	cases := []struct {
		name   string
		header map[string]string
		body   string
		max    int64
		want   error
	}{
		{"wrong basic", map[string]string{BasicAuthHeader: "Basic " + base64.StdEncoding.EncodeToString([]byte("x:wrong"))}, minimalEvent, 4096, ErrInvalidBasicAuth},
		{"malformed basic", map[string]string{BasicAuthHeader: "Bearer token"}, minimalEvent, 4096, ErrMalformedBasicAuth},
		{"missing auth", nil, minimalEvent, 4096, ErrMissingCredentials},
		{"bad hmac", map[string]string{SignatureHeader: "sha256=" + strings.Repeat("0", 64)}, minimalEvent, 4096, ErrInvalidSignature},
		{"malformed hmac", map[string]string{SignatureHeader: "sha1=abc"}, minimalEvent, 4096, ErrMalformedSignature},
		{"bad content type", map[string]string{BasicAuthHeader: basic, "Content-Type": "text/plain"}, minimalEvent, 4096, ErrUnsupportedContent},
		{"oversized", map[string]string{BasicAuthHeader: basic}, minimalEvent, 8, ErrPayloadTooLarge},
		{"missing event", map[string]string{BasicAuthHeader: basic}, `{"id":"evt-1"}`, 4096, ErrMissingEvent},
		{"missing delivery", map[string]string{BasicAuthHeader: basic}, `{"eventType":"git.pullrequest.created"}`, 4096, ErrMissingDelivery},
		{"malformed json", map[string]string{BasicAuthHeader: basic}, `{`, 4096, ErrInvalidPayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/hooks/azuredevops", bytes.NewReader([]byte(tc.body)))
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			_, err := ReadDelivery(req, secret, tc.max)
			if err == nil || !strings.Contains(err.Error(), tc.want.Error()) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := ReadDelivery(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(minimalEvent)), nil, 4096); err != ErrMissingSecret {
		t.Fatalf("missing secret err = %v", err)
	}
}

func TestHandlerRecordsOnceAndRejectsUnauthorized(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("azure-secret"), MaxBytes: 4096, Store: store}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:azure-secret"))
	serve := func(method, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/hooks/azuredevops", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := serve(http.MethodGet, basic, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", rec.Code)
	}
	if rec := serve(http.MethodPost, "Basic "+base64.StdEncoding.EncodeToString([]byte("u:bad")), minimalEvent); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", rec.Code)
	}
	if rec := serve(http.MethodPost, basic, minimalEvent); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"accepted"`) {
		t.Fatalf("accepted = %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(http.MethodPost, basic, minimalEvent); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"duplicate"`) {
		t.Fatalf("duplicate = %d %s", rec.Code, rec.Body.String())
	}
	if store.records != 1 {
		t.Fatalf("records = %d", store.records)
	}
}

type fakeStore struct{ records int }

func (f *fakeStore) Record(_ context.Context, _ *Delivery) (bool, error) {
	if f.records > 0 {
		return true, nil
	}
	f.records++
	return false, nil
}
