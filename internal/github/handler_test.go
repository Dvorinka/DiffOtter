package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type recordingStore struct {
	deliveries []*Delivery
	duplicate  bool
	err        error
	calls      int
}

func (s *recordingStore) Record(_ context.Context, delivery *Delivery) (bool, error) {
	s.calls++
	if s.err != nil {
		return false, s.err
	}
	s.deliveries = append(s.deliveries, delivery)
	return s.duplicate, nil
}

func signedRequest(secret, body []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/github", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pull_request")
	req.Header.Set(DeliveryHeader, "delivery-1")
	req.Header.Set(SignatureHeader, sign(secret, body))
	return req
}

func decodeHandlerBody(t *testing.T, rec *httptest.ResponseRecorder) handlerResponse {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	var resp handlerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
	}
	return resp
}

func TestHandlerAcceptsVerifiedDelivery(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened","number":42}`)
	store := &recordingStore{}
	handler := &Handler{Secret: secret, Store: store}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(secret, body))

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	resp := decodeHandlerBody(t, rec)
	if resp.Status != "accepted" || resp.DeliveryID != "delivery-1" || resp.Error != "" {
		t.Fatalf("response = %+v", resp)
	}
	if store.calls != 1 || len(store.deliveries) != 1 {
		t.Fatalf("store calls = %d, deliveries = %d", store.calls, len(store.deliveries))
	}
	got := store.deliveries[0]
	if got.Event != "pull_request" || got.DeliveryID != "delivery-1" || !bytes.Equal(got.Body, body) {
		t.Fatalf("stored delivery = %+v", got)
	}
	if strings.Contains(rec.Body.String(), "test-secret") || strings.Contains(rec.Body.String(), string(body)) {
		t.Fatalf("response leaked secret or payload: %s", rec.Body.String())
	}
}

func TestHandlerAcknowledgesDuplicateWithoutEnqueueingAgain(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	store := &recordingStore{duplicate: true}
	handler := &Handler{Secret: secret, Store: store}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(secret, body))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	resp := decodeHandlerBody(t, rec)
	if resp.Status != "duplicate" || resp.DeliveryID != "delivery-1" || resp.Error != "" {
		t.Fatalf("response = %+v", resp)
	}
	if store.calls != 1 {
		t.Fatalf("store calls = %d", store.calls)
	}
}

func TestHandlerDoesNotAcknowledgeFailedStore(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	store := &recordingStore{err: errors.New("disk full")}
	handler := &Handler{Secret: secret, Store: store}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(secret, body))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	resp := decodeHandlerBody(t, rec)
	if resp.Error != "delivery_not_recorded" || resp.Status != "" || resp.DeliveryID != "" {
		t.Fatalf("response = %+v", resp)
	}
	if strings.Contains(rec.Body.String(), "disk full") {
		t.Fatalf("response leaked store error: %s", rec.Body.String())
	}
}

func TestHandlerRejectsBadRequestsBeforeStore(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)

	cases := []struct {
		name   string
		build  func() *http.Request
		status int
		code   string
	}{
		{
			name: "wrong method",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Method = http.MethodGet
				return req
			},
			status: http.StatusMethodNotAllowed,
			code:   "method_not_allowed",
		},
		{
			name: "missing signature",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Header.Del(SignatureHeader)
				return req
			},
			status: http.StatusUnauthorized,
			code:   "unauthorized",
		},
		{
			name: "malformed signature",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Header.Set(SignatureHeader, "sha1=abc")
				return req
			},
			status: http.StatusUnauthorized,
			code:   "unauthorized",
		},
		{
			name: "invalid signature",
			build: func() *http.Request {
				req := signedRequest([]byte("other-secret"), body)
				return req
			},
			status: http.StatusUnauthorized,
			code:   "unauthorized",
		},
		{
			name: "missing event",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Header.Del(EventHeader)
				return req
			},
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name: "missing delivery",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Header.Del(DeliveryHeader)
				return req
			},
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name: "unsupported content type",
			build: func() *http.Request {
				req := signedRequest(secret, body)
				req.Header.Set("Content-Type", "text/plain")
				return req
			},
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name: "non-object payload",
			build: func() *http.Request {
				return signedRequest(secret, []byte(`[1,2]`))
			},
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &recordingStore{}
			handler := &Handler{Secret: secret, Store: store}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, tc.build())
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tc.status, rec.Body.String())
			}
			resp := decodeHandlerBody(t, rec)
			if resp.Error != tc.code {
				t.Fatalf("error = %q, want %q", resp.Error, tc.code)
			}
			if store.calls != 0 {
				t.Fatalf("store was called %d times", store.calls)
			}
			if tc.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPost {
				t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestHandlerRejectsOversizedPayload(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	store := &recordingStore{}
	handler := &Handler{Secret: secret, Store: store, MaxBytes: int64(len(body) - 1)}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(secret, body))

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if resp := decodeHandlerBody(t, rec); resp.Error != "payload_too_large" {
		t.Fatalf("response = %+v", resp)
	}
	if store.calls != 0 {
		t.Fatalf("store was called %d times", store.calls)
	}
}

func TestHandlerRequiresConfiguration(t *testing.T) {
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	for name, handler := range map[string]*Handler{
		"nil handler":    nil,
		"missing store":  {Secret: secret},
		"missing secret": {Store: &recordingStore{}},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, signedRequest(secret, body))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if resp := decodeHandlerBody(t, rec); resp.Error != "internal_error" {
				t.Fatalf("response = %+v", resp)
			}
		})
	}
}
