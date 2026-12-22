package readmodel

import (
	"context"
	"database/sql"
	"database/sql/driver"
	_ "embed"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed schema_postgres.sql
var postgresSchema string

const postgresRoundTripTimeout = 5 * time.Second

type writerConnector struct {
	driver.Connector
	opened atomic.Bool
}

func (c *writerConnector) Connect(ctx context.Context) (driver.Conn, error) {
	// A replacement connection would have no lock and could publish stale work.
	if c.opened.Swap(true) {
		return nil, errors.New("Explorer PostgreSQL session lost")
	}
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return writerConn{conn.(*stdlib.Conn)}, nil
}

type writerConn struct{ *stdlib.Conn }

// pgx may report a cancellation before sending a query as retryable. Let
// IsValid decide whether to discard the session instead of retrying the query.
func queryError(ctx context.Context, err error) error {
	if err == driver.ErrBadConn && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (c writerConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.ExecContext(ctx, query, args)
	return result, queryError(ctx, err)
}

func (c writerConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.QueryContext(ctx, query, args)
	return rows, queryError(ctx, err)
}

func (c writerConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	// database/sql handles cancellation. pgx reuses the BEGIN context for
	// COMMIT and ROLLBACK, so bound each round trip separately.
	txCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	timer := time.AfterFunc(postgresRoundTripTimeout, cancel)
	tx, err := c.Conn.BeginTx(txCtx, opts)
	timer.Stop()
	if err != nil {
		cancel()
		return nil, err
	}
	return writerTx{tx, cancel}, nil
}

type writerTx struct {
	driver.Tx
	cancel context.CancelFunc
}

func (tx writerTx) finish(command func() error) error {
	defer tx.cancel()
	timer := time.AfterFunc(postgresRoundTripTimeout, tx.cancel)
	defer timer.Stop()
	return command()
}

func (tx writerTx) Commit() error   { return tx.finish(tx.Tx.Commit) }
func (tx writerTx) Rollback() error { return tx.finish(tx.Tx.Rollback) }

// database/sql requires a Validator to keep a session after automatic rollback.
func (c writerConn) IsValid() bool {
	conn := c.Conn.Conn()
	return !conn.IsClosed() && conn.PgConn().TxStatus() == 'I'
}

func (s *Store) PingPostgres(ctx context.Context) error {
	// Only time the round trip, not the wait for an active writer to finish.
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, postgresRoundTripTimeout)
	defer cancel()
	return conn.PingContext(ctx)
}

func OpenPostgres(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL database URL")
	}
	// Cancel individual queries without normally closing the lock-owning session.
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: 5 * time.Second}
	}
	// The service heartbeats separately, independent of request deadlines.
	connector := stdlib.GetConnector(*cfg, stdlib.OptionShouldPing(func(context.Context, stdlib.ShouldPingParams) bool { return false }))
	db := sql.OpenDB(&writerConnector{Connector: connector})
	db.SetMaxOpenConns(1)
	var locked bool
	if err := db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1230390616)").Scan(&locked); err != nil {
		db.Close()
		return nil, errors.New("cannot connect to PostgreSQL or acquire Explorer lock")
	}
	if !locked {
		db.Close()
		return nil, errors.New("explorer database is already in use")
	}
	if _, err := db.ExecContext(ctx, schema+postgresSchema); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{DB: db, Postgres: true}
	if err := s.backfillTokenDiscovery(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
