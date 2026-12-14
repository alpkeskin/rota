package repository

import (
	"context"
	"testing"
)

func TestResetFromEnvChangesPassword(t *testing.T) {
	r := NewAdminRepository(migratedDB(t))
	ctx := context.Background()
	if _, err := r.Seed(ctx, "admin", "old-pass"); err != nil {
		t.Fatal(err)
	}
	changed, err := r.ResetFromEnv(ctx, "admin", "new-pass")
	if err != nil || !changed {
		t.Fatalf("ResetFromEnv = %v, %v; want true, nil", changed, err)
	}
	if err := r.Authenticate(ctx, "admin", "new-pass"); err != nil {
		t.Fatalf("new password rejected: %v", err)
	}
	if err := r.Authenticate(ctx, "admin", "old-pass"); err == nil {
		t.Fatal("old password still accepted")
	}
}

func TestResetFromEnvNoop(t *testing.T) {
	r := NewAdminRepository(migratedDB(t))
	ctx := context.Background()
	if _, err := r.Seed(ctx, "admin", "same-pass"); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.ResetFromEnv(ctx, "admin", "same-pass"); err != nil || changed {
		t.Fatalf("ResetFromEnv = %v, %v; want false, nil", changed, err)
	}
}

func TestResetFromEnvRenamedAdmin(t *testing.T) {
	r := NewAdminRepository(migratedDB(t))
	ctx := context.Background()
	if _, err := r.Seed(ctx, "admin", "x-pass"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChangeUsername(ctx, "admin", "boss", "x-pass"); err != nil {
		t.Fatal(err)
	}
	changed, err := r.ResetFromEnv(ctx, "admin", "y-pass")
	if err != nil || !changed {
		t.Fatalf("ResetFromEnv = %v, %v; want true, nil", changed, err)
	}
	if err := r.Authenticate(ctx, "admin", "y-pass"); err != nil {
		t.Fatalf("login after reset: %v", err)
	}
}

func TestResetFromEnvEmptyTable(t *testing.T) {
	r := NewAdminRepository(migratedDB(t))
	if changed, err := r.ResetFromEnv(context.Background(), "admin", "p"); err != nil || changed {
		t.Fatalf("ResetFromEnv on empty table = %v, %v; want false, nil", changed, err)
	}
}
