package storage

import (
	"database/sql"
	"fmt"

	_ "github.com/lib/pq" // register the postgres driver
)

// DB wraps a *sql.DB and provides helpers scoped to this project.
type DB struct {
	conn *sql.DB
}

// NewDB opens a connection to PostgreSQL using the provided DSN and verifies
// connectivity with a ping.
func NewDB(dsn string) (*DB, error) {
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}
	return &DB{conn: conn}, nil
}

// Close closes the underlying connection pool.
func (db *DB) Close() error {
	return db.conn.Close()
}

// Conn returns the raw *sql.DB for callers that need it.
func (db *DB) Conn() *sql.DB {
	return db.conn
}

// Migrate creates all required tables if they don't already exist.
// Running Migrate is idempotent.
func (db *DB) Migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS wal_entries (
			id               BIGSERIAL PRIMARY KEY,
			sequence_number  BIGINT      NOT NULL UNIQUE,
			order_id         TEXT        NOT NULL,
			owner            TEXT        NOT NULL,
			market           TEXT        NOT NULL,
			side             TEXT        NOT NULL,
			order_type       TEXT        NOT NULL,
			price            BIGINT      NOT NULL,
			quantity         BIGINT      NOT NULL,
			nonce            BIGINT      NOT NULL,
			signature        TEXT        NOT NULL,
			created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,

		`CREATE INDEX IF NOT EXISTS idx_wal_sequence ON wal_entries(sequence_number)`,

		`CREATE TABLE IF NOT EXISTS trades (
			id               TEXT        PRIMARY KEY,
			market           TEXT        NOT NULL,
			taker_order_id   TEXT        NOT NULL,
			maker_order_id   TEXT        NOT NULL,
			taker_owner      TEXT        NOT NULL,
			maker_owner      TEXT        NOT NULL,
			side             TEXT        NOT NULL,
			price            BIGINT      NOT NULL,
			quantity         BIGINT      NOT NULL,
			sequence_number  BIGINT      NOT NULL,
			executed_at      TIMESTAMPTZ NOT NULL
		)`,

		`CREATE TABLE IF NOT EXISTS balance_snapshots (
			id          BIGSERIAL   PRIMARY KEY,
			address     TEXT        NOT NULL,
			asset       TEXT        NOT NULL,
			amount      BIGINT      NOT NULL,
			snapshot_id BIGINT      NOT NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,

		`CREATE INDEX IF NOT EXISTS idx_balance_snapshot_id ON balance_snapshots(snapshot_id)`,

		`CREATE TABLE IF NOT EXISTS nonce_snapshots (
			id          BIGSERIAL   PRIMARY KEY,
			address     TEXT        NOT NULL,
			nonce       BIGINT      NOT NULL,
			snapshot_id BIGINT      NOT NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,

		`CREATE INDEX IF NOT EXISTS idx_nonce_snapshot_id ON nonce_snapshots(snapshot_id)`,

		`CREATE TABLE IF NOT EXISTS snapshots (
			id                         BIGSERIAL   PRIMARY KEY,
			last_processed_sequence    BIGINT      NOT NULL,
			merkle_root                TEXT        NOT NULL,
			created_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,

		`CREATE TABLE IF NOT EXISTS merkle_roots (
			id          BIGSERIAL   PRIMARY KEY,
			root        TEXT        NOT NULL,
			snapshot_id BIGINT      NOT NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	}

	for _, stmt := range stmts {
		if _, err := db.conn.Exec(stmt); err != nil {
			return fmt.Errorf("migration failed: %w\nSQL: %s", err, stmt)
		}
	}

	return nil
}
