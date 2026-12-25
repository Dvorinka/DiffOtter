package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/Dvorinka/DiffOtter/internal/azuredevops"
	"github.com/Dvorinka/DiffOtter/internal/bitbucket"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/gitlab"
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

func TestWebhookServeConfigAcceptsGitLabSecretOnly(t *testing.T) {
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(webhookWebhookSecretEnv, "")
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "gitlab-secret")
	var stderr bytes.Buffer
	cfg, code := parseWebhookServeConfig([]string{"--store", t.TempDir()}, &stderr)
	if code != 0 || cfg == nil {
		t.Fatalf("parseWebhookServeConfig code=%d stderr=%q cfg=%+v", code, stderr.String(), cfg)
	}
	if string(cfg.GitLabSecret) != "gitlab-secret" || len(cfg.Secret) != 0 {
		t.Fatalf("secrets = github=%q gitlab=%q", cfg.Secret, cfg.GitLabSecret)
	}
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "")
	stderr.Reset()
	cfg, code = parseWebhookServeConfig([]string{"--store", t.TempDir()}, &stderr)
	if code != 2 || cfg != nil || !strings.Contains(stderr.String(), webhookWebhookSecretEnv) {
		t.Fatalf("missing both secrets: code=%d cfg=%+v stderr=%q", code, cfg, stderr.String())
	}
}

func TestServeWebhookMountsGitLabEndpoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deliveries")
	fileStore, err := github.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ghHandler := &github.Handler{Secret: []byte("github-secret"), Store: fileStore}
	glHandler := &gitlab.Handler{Secret: []byte("gitlab-secret"), Store: fileStore}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- serveWebhookWithReady(ctx, ln, ghHandler, glHandler, nil, nil, nil, nil, &stderr) }()
	body := []byte(`{"object_kind":"merge_request","project":{"id":7,"path_with_namespace":"group/project"},"object_attributes":{"iid":1,"state":"opened","action":"open","source_branch":"f","target_branch":"m","last_commit":{"id":"2222222222222222222222222222222222222222"}}}`)
	req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/v1/hooks/gitlab", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(gitlab.EventHeader, "Merge Request Hook")
	req.Header.Set(gitlab.DeliveryHeader, "gitlab-mount-1")
	req.Header.Set(gitlab.TokenHeader, "gitlab-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("GitLab endpoint status = %d, want 202", resp.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serveWebhookWithReady code = %d stderr=%q", code, stderr.String())
	}
	list, err := fileStore.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Forge != "gitlab" {
		t.Fatalf("stored GitLab delivery = %+v, err=%v", list, err)
	}
}

func TestWebhookServeConfigAcceptsBitbucketSecretOnly(t *testing.T) {
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(webhookWebhookSecretEnv, "")
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_BITBUCKET_WEBHOOK_SECRET", "bitbucket-secret")
	var stderr bytes.Buffer
	cfg, code := parseWebhookServeConfig([]string{"--store", t.TempDir()}, &stderr)
	if code != 0 || cfg == nil {
		t.Fatalf("parseWebhookServeConfig code=%d stderr=%q cfg=%+v", code, stderr.String(), cfg)
	}
	if string(cfg.BitbucketSecret) != "bitbucket-secret" || len(cfg.Secret) != 0 {
		t.Fatalf("secrets = github=%q bitbucket=%q", cfg.Secret, cfg.BitbucketSecret)
	}
}

func TestServeWebhookMountsBitbucketEndpoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deliveries")
	fileStore, err := github.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ghHandler := &github.Handler{Secret: []byte("github-secret"), Store: fileStore}
	bbHandler := &bitbucket.Handler{Secret: []byte("bitbucket-secret"), Store: fileStore}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- serveWebhookWithReady(ctx, ln, ghHandler, nil, nil, bbHandler, nil, nil, &stderr) }()
	body := []byte(`{"repository":{"uuid":"{12345678-1234-1234-1234-123456789abc}","full_name":"workspace/repo"},"pullrequest":{"id":1,"title":"T","state":"OPEN","source":{"branch":{"name":"f"},"commit":{"hash":"2222222222222222222222222222222222222222"}},"destination":{"branch":{"name":"m"},"commit":{"hash":"1111111111111111111111111111111111111111"}}}}`)
	mac := hmac.New(sha256.New, []byte("bitbucket-secret"))
	_, _ = mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/v1/hooks/bitbucket", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(bitbucket.EventHeader, "pullrequest:created")
	req.Header.Set(bitbucket.DeliveryHeader, "bitbucket-mount-1")
	req.Header.Set(bitbucket.SignatureHeader, sig)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("Bitbucket endpoint status = %d, want 202", resp.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serveWebhookWithReady code = %d stderr=%q", code, stderr.String())
	}
	list, err := fileStore.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Forge != "bitbucket" {
		t.Fatalf("stored Bitbucket delivery = %+v, err=%v", list, err)
	}
}

func TestWebhookServeConfigAcceptsAzureDevOpsSecretOnly(t *testing.T) {
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/config.json")
	for _, key := range []string{
		"DIFFOTTER_GITHUB_WEBHOOK_SECRET", "DIFFOTTER_GITLAB_WEBHOOK_SECRET",
		"DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "DIFFOTTER_BITBUCKET_WEBHOOK_SECRET",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET", "azure-secret")
	var stderr bytes.Buffer
	cfg, code := parseWebhookServeConfig([]string{"--store", t.TempDir()}, &stderr)
	if code != 0 || cfg == nil {
		t.Fatalf("parseWebhookServeConfig code=%d stderr=%q", code, stderr.String())
	}
	if string(cfg.AzureDevOpsSecret) != "azure-secret" || len(cfg.Secret) != 0 {
		t.Fatalf("secrets = github=%q azure=%q", cfg.Secret, cfg.AzureDevOpsSecret)
	}
}

func TestServeWebhookMountsAzureDevOpsEndpoint(t *testing.T) {
	dir := t.TempDir()
	fileStore, err := github.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	var stderr bytes.Buffer
	azHandler := &azuredevops.Handler{Secret: []byte("azure-secret"), Store: fileStore}
	go func() { done <- serveWebhookWithReady(ctx, ln, nil, nil, nil, nil, azHandler, nil, &stderr) }()
	body := []byte(`{"id":"az-evt-mount-1","eventType":"git.pullrequest.created","resource":{"pullRequestId":1}}`)
	req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/v1/hooks/azuredevops", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("user:azure-secret")))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("Azure DevOps endpoint status = %d, want 202", resp.StatusCode)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("webhook serve exit code = %d stderr=%q", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("webhook serve did not stop")
	}
	// Durable store recorded the Azure DevOps forge.
	list, err := fileStore.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Forge != "azuredevops" {
		t.Fatalf("stored Azure DevOps delivery = %+v err=%v", list, err)
	}
}
