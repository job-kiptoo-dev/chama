//go:build integration

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// migrationFiles are applied in order by the integration tests.
var migrationFiles = []string{"0001_create_payments.sql", "0002_members.sql"}

// openIntegration connects to TEST_DATABASE_URL and applies every
// migration twice to prove idempotency.
func openIntegration(t *testing.T) (*Postgres, context.Context) {
	t.Helper()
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
	t.Cleanup(s.Close) // registered before the test's cleanups, so it runs after them

	for _, name := range migrationFiles {
		migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		for i := 0; i < 2; i++ {
			if _, err := s.pool.Exec(ctx, string(migration)); err != nil {
				t.Fatalf("apply migration %s (run %d): %v", name, i+1, err)
			}
		}
	}
	return s, ctx
}

// TestPostgresContract runs the Store contract against a real database.
// Run with: TEST_DATABASE_URL=... go test -tags integration ./pkg/store/...
// Use a disposable database: the migrations are applied and rows with the
// contract prefix are deleted.
func TestPostgresContract(t *testing.T) {
	s, ctx := openIntegration(t)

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

// TestPostgresRegistryContract runs the Registry contract against a real
// database. The chama is a singleton, so it is skipped when one already
// exists: use a disposable database.
func TestPostgresRegistryContract(t *testing.T) {
	s, ctx := openIntegration(t)

	// A chama with the contract short code is a leftover of an earlier run
	// and is cleaned up below; any other chama is real data.
	ch, err := s.GetChama(ctx)
	switch {
	case errors.Is(err, ErrChamaNotFound):
	case err != nil:
		t.Fatalf("GetChama: %v", err)
	case ch.ShortCode != contractShortCode:
		t.Skip("a chama already exists; use a disposable database")
	}

	// Order matters: links reference members (restrict), members reference
	// the chama (restrict), links reference payments (cascade).
	cleanup := func() {
		stmts := []struct {
			sql string
			arg string
		}{
			{"delete from public.payment_links where trans_id like $1", contractIDPrefix + "%"},
			{"delete from public.members where chama_id in (select id from public.chamas where short_code = $1)", contractShortCode},
			{"delete from public.chamas where short_code = $1", contractShortCode},
			{"delete from public.payments where trans_id like $1", contractIDPrefix + "%"},
		}
		for _, st := range stmts {
			if _, err := s.pool.Exec(ctx, st.sql, st.arg); err != nil {
				t.Errorf("cleanup %q: %v", st.sql, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	runRegistryContract(t, s)
}
