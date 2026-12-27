package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestReviewLooksPersistence(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	look := func(ws store.ID, name, appearance string) *store.ReviewLook {
		return &store.ReviewLook{ID: store.NewID("look_"), WorkspaceID: ws, Name: name, Appearance: []byte(appearance), CreatedBy: "alice"}
	}
	first, err := s.SaveReviewLook(ctx, look("w1", "Ours", `{"look":"charts"}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.SaveReviewLook(ctx, look("w1", "Ours", `{"look":"plain"}`))
	if err != nil || second.ID != first.ID || string(second.Appearance) != `{"look": "plain"}` {
		t.Fatalf("saving under the same name must replace: %+v %v", second, err)
	}
	for i := 1; i < store.MaxReviewLooksPerWorkspace; i++ {
		if _, err := s.SaveReviewLook(ctx, look("w1", fmt.Sprintf("Look %02d", i), `{}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveReviewLook(ctx, look("w1", "One too many", `{}`)); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("limit: %v", err)
	}
	if _, err := s.SaveReviewLook(ctx, look("w1", "Ours", `{"note":"still editable"}`)); err != nil {
		t.Errorf("a full workspace must still change its looks: %v", err)
	}
	if err := s.DeleteReviewLook(ctx, "w2", first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete from another workspace: %v", err)
	}
	if err := s.DeleteReviewLook(ctx, "w1", first.ID); err != nil {
		t.Error(err)
	}
	if all, err := s.ListReviewLooks(ctx, "w1"); err != nil || len(all) != store.MaxReviewLooksPerWorkspace-1 {
		t.Errorf("list = %d %v", len(all), err)
	}
}
