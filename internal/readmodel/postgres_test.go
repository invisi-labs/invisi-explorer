package readmodel

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresWriterSession(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	// Keep all test tables and views local to the writer session.
	q := u.Query()
	q.Set("search_path", "pg_temp")
	u.RawQuery = q.Encode()
	ctx := t.Context()
	// PostgreSQL can still be dropping temporary objects after the client closes.
	openWriter := func() *Store {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			s, err := OpenPostgres(ctx, u.String())
			if err == nil {
				return s
			}
			if !strings.Contains(err.Error(), "already in use") || time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	s := openWriter()
	defer s.Close()
	if other, err := OpenPostgres(ctx, u.String()); err == nil {
		other.Close()
		t.Fatal("accepted a second writer")
	} else if !strings.Contains(err.Error(), "already in use") {
		t.Fatal(err)
	}

	queryCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	tx, err := s.DB.BeginTx(queryCtx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(queryCtx, "SELECT pg_sleep(10)"); err == nil || queryCtx.Err() == nil {
		t.Fatalf("expected query cancellation, got %v", err)
	}
	var held bool
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND pid=pg_backend_pid())").Scan(&held); err != nil || !held {
		t.Fatalf("lost writer lock after rollback: %v", err)
	}
	checkStagePublicationAndRollback(t, s)

	// Discard the connection and its advisory lock. The old store must not reconnect.
	s.DB.SetMaxIdleConns(0)
	if err := s.DB.PingContext(ctx); err == nil {
		t.Fatal("reconnected without the writer lock")
	}
	openWriter().Close()
}
