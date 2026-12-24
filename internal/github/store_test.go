package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFileStoreRecordsAndDeduplicates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deliveries")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("store dir not created: %v", err)
	}
	delivery := &Delivery{
		Event:      "pull_request",
		DeliveryID: "delivery-1",
		Body:       []byte(`{"action":"opened"}`),
	}
	duplicate, err := store.Record(context.Background(), delivery)
	if err != nil || duplicate {
		t.Fatalf("Record() = (%v, %v), want (false, nil)", duplicate, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || filepath.Ext(entries[0].Name()) != ".json" {
		t.Fatalf("entries = %v", entries)
	}
	info, err := entries[0].Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("delivery file permissions = %o, want private", info.Mode().Perm())
	}
	raw, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var stored storedDelivery
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("stored file is not JSON: %v", err)
	}
	if stored.Event != delivery.Event || stored.DeliveryID != delivery.DeliveryID ||
		string(stored.Body) != string(delivery.Body) {
		t.Fatalf("stored = %+v", stored)
	}

	duplicate, err = store.Record(context.Background(), delivery)
	if err != nil || !duplicate {
		t.Fatalf("duplicate Record() = (%v, %v), want (true, nil)", duplicate, err)
	}
	// A fresh store over the same directory recognizes the recorded delivery.
	reopened, err := NewFileStore(dir)
	if err != nil {
		t.Fatalf("reopen NewFileStore() error = %v", err)
	}
	duplicate, err = reopened.Record(context.Background(), delivery)
	if err != nil || !duplicate {
		t.Fatalf("reopened Record() = (%v, %v), want (true, nil)", duplicate, err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries after duplicates = %v", entries)
	}

	other := &Delivery{Event: "push", DeliveryID: "delivery-2", Body: []byte(`{"ref":"refs/heads/main"}`)}
	duplicate, err = store.Record(context.Background(), other)
	if err != nil || duplicate {
		t.Fatalf("other Record() = (%v, %v), want (false, nil)", duplicate, err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries after second delivery = %v", entries)
	}
}

func TestFileStoreRejectsInvalidInput(t *testing.T) {
	if _, err := NewFileStore(""); err == nil {
		t.Fatal("NewFileStore(\"\") succeeded")
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileStore(file); err == nil {
		t.Fatal("NewFileStore(file) succeeded")
	}
	var nilStore *FileStore
	if _, err := nilStore.Record(context.Background(), &Delivery{}); err == nil {
		t.Fatal("nil store Record succeeded")
	}

	dir := t.TempDir()
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Record(canceled, &Delivery{Event: "push", DeliveryID: "d", Body: []byte(`{}`)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Record error = %v", err)
	}

	cases := []struct {
		name     string
		delivery *Delivery
		want     error
	}{
		{"nil", nil, nil},
		{"missing event", &Delivery{DeliveryID: "d", Body: []byte(`{}`)}, ErrMissingEvent},
		{"invalid event", &Delivery{Event: "bad event", DeliveryID: "d", Body: []byte(`{}`)}, ErrMissingEvent},
		{"missing delivery", &Delivery{Event: "push", Body: []byte(`{}`)}, ErrMissingDelivery},
		{"invalid delivery", &Delivery{Event: "push", DeliveryID: "bad id", Body: []byte(`{}`)}, ErrMissingDelivery},
		{"empty body", &Delivery{Event: "push", DeliveryID: "d"}, ErrInvalidPayload},
		{"array body", &Delivery{Event: "push", DeliveryID: "d", Body: []byte(`[1]`)}, ErrInvalidPayload},
		{"null body", &Delivery{Event: "push", DeliveryID: "d", Body: []byte(`null`)}, ErrInvalidPayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			duplicate, err := store.Record(context.Background(), tc.delivery)
			if err == nil || duplicate {
				t.Fatalf("Record() = (%v, %v), want error", duplicate, err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid deliveries left files: %v", entries)
	}

	removed := filepath.Join(t.TempDir(), "gone")
	removedStore, err := NewFileStore(removed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(removed); err != nil {
		t.Fatal(err)
	}
	if _, err := removedStore.Record(context.Background(), &Delivery{
		Event: "push", DeliveryID: "d", Body: []byte(`{}`),
	}); err == nil {
		t.Fatal("Record into missing directory succeeded")
	}
}

func TestFileStoreListReturnsSortedDeliveries(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	deliveries, err := store.List(ctx)
	if err != nil || deliveries == nil || len(deliveries) != 0 {
		t.Fatalf("empty List() = (%v, %v), want empty non-nil slice", deliveries, err)
	}
	inputs := []*Delivery{
		{Event: "push", DeliveryID: "z-delivery", Body: []byte(`{"ref":"refs/heads/main"}`)},
		{Event: "pull_request", DeliveryID: "a-delivery", Body: []byte(`{"action":"opened"}`)},
		{Event: "installation", DeliveryID: "m-delivery", Body: []byte(`{"action":"created"}`)},
	}
	for _, d := range inputs {
		if _, err := store.Record(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	// Temp files from interrupted writes are ignored.
	if err := os.WriteFile(filepath.Join(dir, ".delivery-stale.tmp"), []byte(`partial`), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("List() len = %d, want 3", len(got))
	}
	want := []*Delivery{inputs[1], inputs[2], inputs[0]}
	for i := range want {
		if got[i].DeliveryID != want[i].DeliveryID || got[i].Event != want[i].Event ||
			string(got[i].Body) != string(want[i].Body) {
			t.Fatalf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := reopened.List(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled List() error = %v", err)
	}
	var nilStore *FileStore
	if _, err := nilStore.List(ctx); err == nil {
		t.Fatal("nil store List() succeeded")
	}
}

func TestFileStoreListRejectsCorruptEntries(t *testing.T) {
	ctx := context.Background()
	fileNamed := func(id string) string {
		sum := sha256.Sum256([]byte(id))
		return hex.EncodeToString(sum[:]) + ".json"
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{
			name: "invalid json",
			setup: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte(`{`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "not valid JSON",
		},
		{
			name: "unexpected entry",
			setup: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "not a delivery file",
		},
		{
			name: "invalid stored delivery",
			setup: func(t *testing.T, dir string) {
				data, err := json.Marshal(storedDelivery{Event: "", DeliveryID: "bad-id", Body: []byte(`{}`)})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, fileNamed("bad-id")), data, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "missing or invalid X-GitHub-Event",
		},
		{
			name: "misplaced delivery",
			setup: func(t *testing.T, dir string) {
				data, err := json.Marshal(storedDelivery{Event: "push", DeliveryID: "actual-id", Body: []byte(`{}`)})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, fileNamed("other-id")), data, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "does not match delivery ID",
		},
		{
			name: "directory entry",
			setup: func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			want: "not a delivery file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			store, err := NewFileStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.List(ctx)
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("List() = (%v, %v), want error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestFileStoreConcurrentRecordIsUnique(t *testing.T) {
	store, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	delivery := &Delivery{Event: "pull_request", DeliveryID: "same-id", Body: []byte(`{"action":"opened"}`)}
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan bool, workers)
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			duplicate, err := store.Record(context.Background(), delivery)
			if err != nil {
				errs <- err
				return
			}
			results <- duplicate
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("Record() error = %v", err)
	}
	fresh := 0
	for duplicate := range results {
		if !duplicate {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("fresh records = %d, want 1", fresh)
	}
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %v, want one delivery file", entries)
	}
}

func TestFileStorePreservesForge(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deliveries")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := &Delivery{Forge: "gitlab", Event: "Merge Request Hook", DeliveryID: "gitlab-delivery-1", Body: []byte(`{"object_kind":"merge_request"}`)}
	if dup, err := store.Record(context.Background(), d); err != nil || dup {
		t.Fatalf("Record() = (%v, %v)", dup, err)
	}
	list, err := store.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Forge != "gitlab" || list[0].Event != d.Event {
		t.Fatalf("List() = %+v, err=%v", list, err)
	}
	if err := validateDelivery(list[0]); err != nil {
		t.Fatalf("validateDelivery(): %v", err)
	}
}
