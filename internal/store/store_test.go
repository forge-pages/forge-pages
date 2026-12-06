package store

import (
	"context"
	"testing"

	"github.com/git-pages/git-pages/internal/store/db"
)

func TestOpenMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := s.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: "admin", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.GetAccount(ctx, acc.ID)
	if err != nil || got.Name != "alice" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// foreign keys are on
	if _, err := s.CreateIdentity(ctx, db.CreateIdentityParams{AccountID: 999, Forge: "x", ForgeUserID: "1", Username: "u"}); err == nil {
		t.Fatal("expected foreign key violation")
	}
}
