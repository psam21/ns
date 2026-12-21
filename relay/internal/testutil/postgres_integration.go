//go:build integration

package testutil

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	nostr "github.com/nbd-wtf/go-nostr"
)

// Postgres creates only a test-owned schema; it never resets an existing database.
func Postgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TLDR_TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("integration tests require TLDR_TEST_DATABASE_URL pointing to an isolated local PostgreSQL instance")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	host := cfg.ConnConfig.Host
	if host != "127.0.0.1" && host != "::1" && !strings.HasPrefix(host, "/") {
		t.Fatal("integration tests refuse non-local PostgreSQL hosts")
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{"tldr_test_" + nostr.GeneratePrivateKey()[:16]}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("clean up test schema: %v", err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
