package readmodel_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/invisi-labs/invisi-explorer/internal/readmodel"
	"github.com/invisi-labs/invisi-explorer/internal/testdb"
)

func TestPostgresWriterSession(t *testing.T) {
	db := testdb.Postgres(t)
	ctx := t.Context()
	s := db.Open(t)
	if other, err := readmodel.OpenPostgres(ctx, db.URL); err == nil {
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
	reopened := db.Open(t)
	var canonical int
	if err := reopened.DB.QueryRowContext(ctx, "SELECT canonical FROM operations").Scan(&canonical); err != nil || canonical != 0 {
		t.Fatalf("lost rollback on restart: canonical=%d err=%v", canonical, err)
	}
}
