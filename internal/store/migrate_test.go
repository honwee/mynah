package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const epochMigration = "0012_admin_token_epoch.sql"

func migrationNames(t *testing.T) []string {
	t.Helper()
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 12 {
		t.Fatalf("embedded migrations = %d, want 0001 through 0012", len(entries))
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	if names[11] != epochMigration {
		t.Fatalf("last migration = %q, want %q", names[11], epochMigration)
	}
	return names
}

func TestEmbeddedMigrations(t *testing.T) {
	format := regexp.MustCompile(`^[0-9]{4}_[a-z][a-z0-9_]*\.sql$`)
	for i, name := range migrationNames(t) {
		// ReadDir returns names in lexical order. Matching each position
		// to its version catches duplicates, gaps and out-of-order versions.
		if !format.MatchString(name) || !strings.HasPrefix(name, fmt.Sprintf("%04d_", i+1)) {
			t.Errorf("migration %q, want %04d_<name>.sql", name, i+1)
		}
		sql, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if len(bytes.TrimSpace(sql)) == 0 {
			t.Errorf("%s is empty", name)
		}
	}
}

func TestMigrateAcquireFailure(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://127.0.0.1:1/test?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("connection refused by test")
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error { return want }
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{Pool: pool}
	t.Cleanup(s.Close)
	if err := s.migrate(t.Context()); !errors.Is(err, want) {
		t.Fatalf("migrate error = %v, want %v", err, want)
	}
}

func migrationDB(t *testing.T, ctx context.Context) *Store {
	t.Helper()
	dsn := os.Getenv("MYNAH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MYNAH_TEST_DATABASE_URL to a PostgreSQL database with CREATE SCHEMA privileges")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_migrate_" + strings.ToLower(rand.Text())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	// Mark 0001–0011 as applied so plain PostgreSQL can exercise the real
	// runner without installing pgvector or creating unrelated tables.
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (
		version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		t.Fatal(err)
	}
	prior := migrationNames(t)[:11]
	if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (version) SELECT unnest($1::text[])", prior); err != nil {
		t.Fatal(err)
	}
	return &Store{Pool: pool}
}

func checkEpochRecorded(t *testing.T, ctx context.Context, s *Store, want bool) {
	t.Helper()
	var recorded bool
	const query = "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)"
	err := s.Pool.QueryRow(ctx, query, epochMigration).Scan(&recorded)
	if err != nil || recorded != want {
		t.Fatalf("%s recorded = %v, want %v, err = %v", epochMigration, recorded, want, err)
	}
}

func checkDefaultEpoch(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	var epoch int64
	err := s.Pool.QueryRow(ctx, "INSERT INTO admins (id) VALUES (2) RETURNING token_epoch").Scan(&epoch)
	if err != nil || epoch != 0 {
		t.Fatalf("new admin epoch = %d, want 0, err = %v", epoch, err)
	}
}

func TestMigrateAdminTokenEpoch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s := migrationDB(t, ctx)
	if _, err := s.Pool.Exec(ctx, "CREATE TABLE admins (id bigint PRIMARY KEY); INSERT INTO admins VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	checkEpochRecorded(t, ctx, s, true)
	checkDefaultEpoch(t, ctx, s)
	var epoch int64
	const query = "SELECT token_epoch FROM admins WHERE id = 1"
	if err := s.Pool.QueryRow(ctx, query).Scan(&epoch); err != nil || epoch != 0 {
		t.Fatalf("existing admin epoch = %d, want 0, err = %v", epoch, err)
	}

	if _, err := s.Pool.Exec(ctx, "UPDATE admins SET token_epoch = 7 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	checkEpochRecorded(t, ctx, s, true)
	if err := s.Pool.QueryRow(ctx, query).Scan(&epoch); err != nil || epoch != 7 {
		t.Fatalf("epoch after rerun = %d, want 7, err = %v", epoch, err)
	}
}

func TestMigrateRetryAfterMissingAdmins(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s := migrationDB(t, ctx)
	err := s.migrate(ctx)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42P01" || !strings.Contains(err.Error(), epochMigration) {
		t.Fatalf("migrate error = %v, want undefined table applying %s", err, epochMigration)
	}
	checkEpochRecorded(t, ctx, s, false)
	if _, err := s.Pool.Exec(ctx, "CREATE TABLE admins (id bigint PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatalf("retry: %v", err)
	}
	checkEpochRecorded(t, ctx, s, true)
	checkDefaultEpoch(t, ctx, s)
}
