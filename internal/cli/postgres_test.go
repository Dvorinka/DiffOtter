package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const testPostgresDSN = "host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable"

func openTestPostgres(t *testing.T) *postgres.Store {
	t.Helper()
	s, err := postgres.Open(testPostgresDSN)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func signedCLIRequest(deliveryID string, body []byte, signingSecret []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/github", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(github.EventHeader, "pull_request")
	req.Header.Set(github.DeliveryHeader, deliveryID)
	mac := hmac.New(sha256.New, signingSecret)
	_, _ = mac.Write(body)
	req.Header.Set(github.SignatureHeader, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func TestPostgresWebhookAcksAfterPersistence(t *testing.T) {
	pgStore := openTestPostgres(t)
	secret := []byte("test-secret")
	deliveryID := fmt.Sprintf("cli-dsn-%d", time.Now().UnixNano())
	body := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	handler := &github.Handler{Secret: secret, Store: postgresDeliveryStore{store: pgStore}}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID, body, secret))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first delivery status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID, body, secret))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"duplicate"`) {
		t.Fatalf("redelivery status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID+"-bad", body, []byte("other-secret")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature status = %d, body = %s", rec.Code, rec.Body.String())
	}

	deliveries, err := listPostgresDeliveries(context.Background(), pgStore)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	count := 0
	for _, d := range deliveries {
		if d.DeliveryID == deliveryID {
			count++
		}
		if d.DeliveryID == deliveryID+"-bad" {
			t.Fatalf("rejected delivery %q was persisted", d.DeliveryID)
		}
	}
	if count != 1 {
		t.Fatalf("persisted deliveries for %q = %d, want 1", deliveryID, count)
	}
}

func TestPostgresWebhookNoAckAfterFailedPersist(t *testing.T) {
	pgStore, err := postgres.Open(testPostgresDSN)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := pgStore.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	handler := &github.Handler{Secret: secret, Store: postgresDeliveryStore{store: pgStore}}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(fmt.Sprintf("cli-dsn-closed-%d", time.Now().UnixNano()), body, secret))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"error":"delivery_not_recorded"`) {
		t.Fatalf("closed store status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestWorkerPostgresDSNClassifies(t *testing.T) {
	pgStore := openTestPostgres(t)
	deliveryID := fmt.Sprintf("cli-worker-%d", time.Now().UnixNano())
	body := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	if _, err := pgStore.RecordDelivery(context.Background(), &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	want := "delivery " + deliveryID + " event=pull_request action=review"
	if !strings.Contains(out, want) {
		t.Fatalf("stdout=%q missing %q (code=%d stderr=%q)", out, want, code, errOut)
	}
}
