package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestOpenMalformedDSN(t *testing.T) {
	s, err := Open(t.Context(), "postgres://127.0.0.1:bad-port/test")
	if s != nil {
		s.Close()
		t.Fatal("Open returned a store for a malformed DSN")
	}
	var parseErr *pgconn.ParseConfigError
	if !errors.As(err, &parseErr) || !strings.HasPrefix(err.Error(), "parse dsn: ") {
		t.Fatalf("Open error = %v, want wrapped DSN parse error", err)
	}
}

func TestOpenCanceled(t *testing.T) {
	// A canceled ping needs no server. synctest also catches a leaked
	// pool health-check goroutine if Open forgets to close the pool.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		s, err := Open(ctx, "postgres://127.0.0.1:1/test?sslmode=disable")
		if s != nil {
			s.Close()
			t.Fatal("Open returned a store after cancellation")
		}
		if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "ping: ") {
			t.Fatalf("Open error = %v, want ping wrapping context.Canceled", err)
		}
	})
}
