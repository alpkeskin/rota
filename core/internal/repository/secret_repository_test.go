package repository

import (
	"context"
	"testing"
)

// TestRotateJWTSecret: rotation must persist a new key, so a restart keeps
// the post-rotation sessions and does not revive the revoked ones.
func TestRotateJWTSecret(t *testing.T) {
	ctx := context.Background()
	r := NewSecretRepository(migratedDB(t))
	first, _, err := r.EnsureJWTSecret(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := r.RotateJWTSecret(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stored, _, err := r.EnsureJWTSecret(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rotated == first || stored != rotated || len(rotated) != 64 {
		t.Fatalf("first=%q rotated=%q stored=%q", first, rotated, stored)
	}
}
