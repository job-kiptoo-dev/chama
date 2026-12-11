//go:build integration

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPostgresContract runs the Store contract against a real database.
// Run with: TEST_DATABASE_URL=... go test -tags integration ./pkg/store/...
// Use a disposable database: the migration is applied and rows with the
// contract prefix are deleted.
func TestPostgresContract(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	s, err := NewPostgres(ctx, url)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	t.Cleanup(s.Close) // registered before cleanup, so it runs after it

	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0001_create_payments.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	// Apply twice to prove idempotency.
	for i := 0; i < 2; i++ {
		if _, err := s.pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("apply migration (run %d): %v", i+1, err)
		}
	}

	cleanup := func() {
		if _, err := s.pool.Exec(ctx, "delete from public.payments where trans_id like $1",
			contractIDPrefix+"%"); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	runStoreContract(t, s)
}
