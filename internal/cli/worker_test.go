package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/github"
)

func TestWorkerCommandInputAndHelp(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name     string
		args     []string
		code     int
		want     string
		toStdout bool
	}{
		{"missing store", []string{"worker"}, 2, "--store or --dsn is required", false},
		{"empty store", []string{"worker", "--store="}, 2, "--store or --dsn is required", false},
		{"empty dsn", []string{"worker", "--dsn="}, 2, "--store or --dsn is required", false},
		{"store and dsn", []string{"worker", "--store", dir, "--dsn", "host=x"}, 2, "--store and --dsn are mutually exclusive", false},
		{"model requires dsn", []string{"worker", "--store", dir, "--model", "m"}, 2, "--model requires --dsn", false},
		{"zero provider timeout", []string{"worker", "--dsn", "host=x", "--provider-timeout", "0"}, 2, "--provider-timeout must be positive", false},
		{"extra argument", []string{"worker", "--store", dir, "extra"}, 2, "unexpected argument", false},
		{"bad flag", []string{"worker", "--nope"}, 2, "flag provided but not defined", false},
		{"help", []string{"worker", "--help"}, 0, "Usage: diffotter worker", false},
		{"help topic", []string{"help", "worker"}, 0, "Usage: diffotter worker", true},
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

	// Store path must be a directory (a file there is rejected).
	writeFile(t, dir, "not-a-dir", "x")
	code, out, errOut := runCLI(t, dir, "worker", "--store", "not-a-dir")
	if code != 2 || out != "" || !strings.Contains(errOut, "not a directory") {
		t.Fatalf("store file: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	badDSN := "host=127.0.0.1 port=1 user=x password=hunter2 dbname=x sslmode=disable connect_timeout=1"
	code, out, errOut = runCLI(t, dir, "worker", "--dsn", badDSN)
	if code != 2 || out != "" || !strings.Contains(errOut, "open postgres store") || strings.Contains(errOut, "hunter2") {
		t.Fatalf("bad dsn: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestWorkerClassifiesDeliveries(t *testing.T) {
	dir := t.TempDir()
	store, err := github.NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	ctx := context.Background()

	prBody := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	if _, err := store.Record(ctx, &github.Delivery{Event: "pull_request", DeliveryID: "del-review", Body: prBody}); err != nil {
		t.Fatalf("Record review: %v", err)
	}
	if _, err := store.Record(ctx, &github.Delivery{Event: "installation", DeliveryID: "del-ignore", Body: []byte(`{"action":"created","installation":{"id":7},"repository_selection":"all","repositories":[]}`)}); err != nil {
		t.Fatalf("Record ignore: %v", err)
	}
	if _, err := store.Record(ctx, &github.Delivery{Event: "push", DeliveryID: "del-unsupported", Body: []byte(`{"action":"push"}`)}); err != nil {
		t.Fatalf("Record unsupported: %v", err)
	}

	code, out, errOut := runCLI(t, dir, "worker", "--store", dir)
	if code != 0 || errOut != "" {
		t.Fatalf("worker: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	for _, want := range []string{
		"delivery del-review event=pull_request action=review",
		"delivery del-ignore event=installation action=install reason=installation created",
		"delivery del-unsupported event=push action=ignore",
		"processed 3 deliveries: 1 review, 2 ignore, 0 cancel, 0 reconcile, 0 deferred",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout=%q missing %q", out, want)
		}
	}
}

func TestWorkerListFailsOnCorruptStore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "bad.json", "not json")
	code, out, errOut := runCLI(t, dir, "worker", "--store", dir)
	if code != 1 || out != "" || !strings.Contains(errOut, "list deliveries") {
		t.Fatalf("worker corrupt store: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
