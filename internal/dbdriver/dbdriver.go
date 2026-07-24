// Package dbdriver is a tiny helper over database/sql that works with both
// SQLite (pure-Go modernc driver) and Postgres. It intentionally does NOT run
// any migrations — the schema is expected to already exist.
package dbdriver

import (
	"database/sql"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

// DB wraps a single SQL database connection plus its dialect.
type DB struct {
	Conn    *sql.DB
	Dialect string // "sqlite" or "postgres"
}

// Open opens a database from an environment variable, falling back to a default
// SQLite file URL when it is unset.
func Open(envVar, defaultURL string) (*DB, error) {
	url := os.Getenv(envVar)
	if url == "" {
		url = defaultURL
	}

	var driver, dsn, dialect string
	if strings.HasPrefix(url, "postgres") {
		driver, dsn, dialect = "postgres", url, "postgres"
	} else {
		driver, dialect = "sqlite", "sqlite"
		dsn = strings.TrimPrefix(strings.TrimPrefix(url, "sqlite:///"), "sqlite://")
	}

	conn, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if dialect == "sqlite" {
		conn.SetMaxOpenConns(1) // avoid "database is locked"
	}

	// Wait for the database to become reachable. On managed platforms (e.g.
	// Render) the service can start before Postgres is accepting connections;
	// a single Ping would then fail and crash the process ("exited early").
	// The per-attempt log also surfaces the real error (SSL, auth, etc.).
	var pingErr error
	for attempt := 1; attempt <= 30; attempt++ {
		if pingErr = conn.Ping(); pingErr == nil {
			return &DB{Conn: conn, Dialect: dialect}, nil
		}
		log.Printf("[dbdriver] waiting for %s database (attempt %d/30): %v", dialect, attempt, pingErr)
		time.Sleep(2 * time.Second)
	}
	return nil, pingErr
}

// Rebind converts ? placeholders to $N for Postgres.
func (d *DB) Rebind(query string) string {
	if d.Dialect != "postgres" {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// InsertIgnore runs an INSERT that silently skips rows whose primary key
// already exists (idempotent inserts). Pass a plain
// `INSERT INTO ... VALUES (...)` statement.
func (d *DB) InsertIgnore(base string, args ...any) error {
	var query string
	if d.Dialect == "sqlite" {
		query = strings.Replace(base, "INSERT INTO", "INSERT OR IGNORE INTO", 1)
	} else {
		query = base + " ON CONFLICT DO NOTHING"
	}
	_, err := d.Conn.Exec(d.Rebind(query), args...)
	return err
}
