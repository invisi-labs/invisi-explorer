// Package testdb runs Explorer tests against isolated SQLite and PostgreSQL stores.
package testdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invisi-labs/invisi-explorer/internal/readmodel"
)

type Database struct {
	Dialect string
	URL     string
	path    string
}

func Run(t *testing.T, check func(*testing.T, Database)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { check(t, SQLite(t)) })
	t.Run("postgres", func(t *testing.T) { check(t, Postgres(t)) })
}

func SQLite(t *testing.T) Database {
	t.Helper()
	return Database{Dialect: "sqlite", path: filepath.Join(t.TempDir(), "explorer.sqlite")}
}

func Postgres(t *testing.T) Database {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	t.Cleanup(func() { admin.Close() })
	// A session-local schema would lose staged data when a test reopens the store.
	schema := fmt.Sprintf("explorer_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return Database{Dialect: "postgres", URL: u.String()}
}

func (db Database) Open(t *testing.T) *readmodel.Store {
	t.Helper()
	var s *readmodel.Store
	var err error
	if db.Dialect == "postgres" {
		// Parallel test packages share the database-wide writer lock across schemas.
		deadline := time.Now().Add(10 * time.Second)
		for {
			s, err = readmodel.OpenPostgres(t.Context(), db.URL)
			if err == nil || !strings.Contains(err.Error(), "already in use") || time.Now().After(deadline) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	} else {
		s, err = readmodel.Open(db.path)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
