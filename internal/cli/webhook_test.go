package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
)

func TestWebhookCommandInputAndHelp(t *testing.T) {
	t.Setenv(webhookWebhookSecretEnv, "")
	dir := t.TempDir()
	writeFile(t, dir, "not-a-dir", "x")

	cases := []struct {
		name     string
		args     []string
		code     int
		want     string
		toStdout bool
	}{
		{"no subcommand", []string{"webhook"}, 2, "Usage: diffotter webhook", false},
		{"unknown subcommand", []string{"webhook", "nope"}, 2, "unknown webhook command", false},
		{"help subcommand", []string{"webhook", "help"}, 0, "Usage: diffotter webhook", true},
		{"serve help", []string{"webhook", "serve", "--help"}, 0, "Usage: diffotter webhook serve", false},
		{"help topic", []string{"help", "webhook"}, 0, "Usage: diffotter webhook", true},
		{"help serve topic", []string{"help", "webhook", "serve"}, 0, "Usage: diffotter webhook serve", true},
		{"missing secret", []string{"webhook", "serve", "--store", "deliveries"}, 2, webhookWebhookSecretEnv, false},
		{"missing store", []string{"webhook", "serve"}, 2, "--store or --dsn is required", false},
		{"empty store", []string{"webhook", "serve", "--store="}, 2, "--store or --dsn is required", false},
		{"empty dsn", []string{"webhook", "serve", "--dsn="}, 2, "--store or --dsn is required", false},
		{"store and dsn", []string{"webhook", "serve", "--store", "deliveries", "--dsn", "host=x"}, 2, "--store and --dsn are mutually exclusive", false},
		{"empty addr", []string{"webhook", "serve", "--store", "deliveries", "--addr="}, 2, "--addr requires", false},
		{"zero max bytes", []string{"webhook", "serve", "--store", "deliveries", "--max-bytes", "0"}, 2, "--max-bytes must be positive", false},
		{"negative max bytes", []string{"webhook", "serve", "--store", "deliveries", "--max-bytes", "-1"}, 2, "--max-bytes must be positive", false},
		{"extra argument", []string{"webhook", "serve", "--store", "deliveries", "extra"}, 2, "unexpected argument", false},
		{"bad flag", []string{"webhook", "serve", "--nope"}, 2, "flag provided but not defined", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, dir, tc.args...)
			if code != tc.code {
				t.Fatalf("code = %d, want %d, stdout=%q stderr=%q", code, tc.code, out, errOut)
			}
			if tc.toStdout {
				if !strings.Contains(out, tc.want) || errOut != "" {
					t.Fatalf("stdout=%q stderr=%q, want %q", out, errOut, tc.want)
				}
				return
			}
			if !strings.Contains(errOut, tc.want) {
				t.Fatalf("stderr=%q, want %q", errOut, tc.want)
			}
		})
	}

	// Store path validation and listen failures are reported distinctly.
	t.Setenv(webhookWebhookSecretEnv, "test-secret")
	code, out, errOut := runCLI(t, dir, "webhook", "serve", "--store", "not-a-dir")
	if code != 2 || out != "" || !strings.Contains(errOut, "not a directory") {
		t.Fatalf("store file: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	storeDir := filepath.Join(dir, "deliveries")
	code, out, errOut = runCLI(t, dir, "webhook", "serve", "--store", storeDir, "--addr", "127.0.0.1:-1")
	if code != 1 || out != "" || !strings.Contains(errOut, "listen 127.0.0.1:-1") {
		t.Fatalf("listen failure: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(errOut, "test-secret") {
		t.Fatalf("stderr leaked secret: %q", errOut)
	}
	badDSN := "host=127.0.0.1 port=1 user=x password=hunter2 dbname=x sslmode=disable connect_timeout=1"
	code, out, errOut = runCLI(t, dir, "webhook", "serve", "--dsn", badDSN)
	if code != 2 || out != "" || !strings.Contains(errOut, "open postgres store") || strings.Contains(errOut, "hunter2") {
		t.Fatalf("bad dsn: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestServeWebhookLifecycle(t *testing.T) {
	const secret = "super-secret-webhook-value"
	storeDir := filepath.Join(t.TempDir(), "deliveries")
	store, err := github.NewFileStore(storeDir)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	handler := &github.Handler{Secret: []byte(secret), Store: store}
	done := make(chan int, 1)
	go func() { done <- serveWebhook(ctx, ln, handler, &stderr) }()

	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	endpoint := "http://" + ln.Addr().String() + "/v1/hooks/github"
	body := []byte(`{"action":"opened","number":7}`)
	send := func(method string, target []byte, signingSecret string) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, endpoint, bytes.NewReader(target))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(github.EventHeader, "pull_request")
		req.Header.Set(github.DeliveryHeader, "delivery-42")
		mac := hmac.New(sha256.New, []byte(signingSecret))
		_, _ = mac.Write(target)
		req.Header.Set(github.SignatureHeader, "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, endpoint, err)
		}
		defer func() { _ = resp.Body.Close() }()
		payload, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, payload
	}

	status, header, payload := send(http.MethodPost, body, secret)
	if status != http.StatusAccepted {
		t.Fatalf("first delivery status = %d, body = %s", status, payload)
	}
	if header.Get("Cache-Control") != "no-store" || header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers = %v", header)
	}
	var resp handlerResponseForTest
	if err := json.Unmarshal(payload, &resp); err != nil {
		t.Fatalf("response invalid: %v\n%s", err, payload)
	}
	if resp.Status != "accepted" || resp.DeliveryID != "delivery-42" {
		t.Fatalf("response = %+v", resp)
	}
	if strings.Contains(string(payload), secret) || strings.Contains(string(payload), string(body)) {
		t.Fatalf("response leaked secret or body: %s", payload)
	}

	status, _, payload = send(http.MethodPost, body, secret)
	if status != http.StatusOK || !strings.Contains(string(payload), `"status":"duplicate"`) {
		t.Fatalf("redelivery status = %d, body = %s", status, payload)
	}
	status, _, payload = send(http.MethodPost, body, "wrong-secret")
	if status != http.StatusUnauthorized || !strings.Contains(string(payload), `"error":"unauthorized"`) {
		t.Fatalf("bad signature status = %d, body = %s", status, payload)
	}
	status, header, _ = send(http.MethodGet, body, secret)
	if status != http.StatusMethodNotAllowed || header.Get("Allow") != http.MethodPost {
		t.Fatalf("GET status = %d, Allow = %q", status, header.Get("Allow"))
	}

	resp2, err := client.Get("http://" + ln.Addr().String() + "/other")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown path status = %d", resp2.StatusCode)
	}
	if resp2.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff on webhook server: %v", resp2.Header)
	}

	for _, probe := range []string{"/v1/health", "/v1/readyz"} {
		pr, err := client.Get("http://" + ln.Addr().String() + probe)
		if err != nil {
			t.Fatal(err)
		}
		pBody, _ := io.ReadAll(pr.Body)
		_ = pr.Body.Close()
		if pr.StatusCode != http.StatusOK || !strings.Contains(string(pBody), Version) {
			t.Fatalf("%s status=%d body=%s", probe, pr.StatusCode, pBody)
		}
	}

	entries, err := os.ReadDir(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("store entries = %v, want one delivery", entries)
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serveWebhook() = %d, stderr = %q", code, stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serveWebhook did not shut down")
	}
	if !strings.Contains(stderr.String(), "webhook ingress stopped") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if strings.Contains(stderr.String(), secret) {
		t.Fatalf("stderr leaked secret: %q", stderr.String())
	}
}

type handlerResponseForTest struct {
	Status     string `json:"status"`
	DeliveryID string `json:"deliveryId"`
}
