// Package sqlite is firehose's cache, in SQLite without cgo. It remembers items,
// and how fetching each feed went. It is safe to delete: the next run rebuilds it
// from what the feeds still list.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	osuser "os/user"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mwyvr/firehose"

	_ "modernc.org/sqlite"
)

//go:embed migration/*.sql
var migrationFS embed.FS

// driverName is what modernc.org/sqlite registers itself as.
const driverName = "sqlite"

// DB is the cache database. Times are stored in UTC and read back in loc.
type DB struct {
	*sql.DB
	dsn string
	loc *time.Location
}

// NewDB returns a DB for the file dsn. Call Open before using it.
func NewDB(dsn string, loc *time.Location) *DB {
	if loc == nil {
		loc = time.UTC
	}
	return &DB{dsn: dsn, loc: loc}
}

// Open connects to the database and brings its schema up to date.
func (db *DB) Open(ctx context.Context) error {
	if db.dsn == "" {
		return firehose.Errorf(firehose.EINVALID, "sqlite: empty dsn")
	}

	// Only the "file:" form takes the parameters added below.
	dsn := db.dsn
	if !strings.HasPrefix(dsn, "file:") {
		// A plain path: keep these from being read as URI syntax.
		dsn = "file:" + strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(dsn)
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	// Without immediate, a transaction that reads and then writes fails at once if
	// another run is writing, whatever the timeout.
	dsn += sep + "_txlock=immediate" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(on)" +
		"&_pragma=synchronous(NORMAL)"

	sqlDB, err := sql.Open(driverName, dsn)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: open: %v", err)
	}
	db.DB = sqlDB

	// One connection is enough, and avoids lock contention. Keeping it open also
	// keeps a ":memory:" database, which vanishes with its last connection.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)

	if err := db.PingContext(ctx); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: open %s: %v%s",
			db.dsn, err, explainOpenError(db.dsn, err))
	}
	if err := db.migrate(ctx); err != nil {
		return err
	}
	return nil
}

// migrate applies the migrations not yet recorded in schema_migrations, in order.
func (db *DB) migrate(ctx context.Context) error {
	if _, err := db.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (
			name    TEXT PRIMARY KEY,
			applied TIMESTAMP NOT NULL
		)`); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: create schema_migrations: %v", err)
	}

	names, err := migrationNames()
	if err != nil {
		return err
	}

	for _, name := range names {
		var exists int
		if err := db.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM schema_migrations WHERE name = ?`, name,
		).Scan(&exists); err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: check migration %s: %v", name, err)
		}
		if exists > 0 {
			continue
		}

		body, err := migrationFS.ReadFile("migration/" + name)
		if err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: read migration %s: %v", name, err)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: begin migration %s: %v", name, err)
		}
		// Recording it first leaves it alone if another run has just applied it.
		res, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO schema_migrations (name, applied) VALUES (?, ?)`,
			name, time.Now().UTC(),
		)
		if err != nil {
			_ = tx.Rollback()
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: record migration %s: %v", name, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			_ = tx.Rollback()
			continue
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: apply migration %s: %v", name, err)
		}
		if err := tx.Commit(); err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: commit migration %s: %v", name, err)
		}
	}
	return nil
}

// migrationNames lists the migrations in the order to apply them.
func migrationNames() ([]string, error) {
	entries, err := fs.ReadDir(migrationFS, "migration")
	if err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: list migrations: %v", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// nullTime is t in UTC, or NULL.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

// explainOpenError adds a hint to the common failures.
func explainOpenError(dsn string, err error) string {
	msg := err.Error()
	if !strings.Contains(msg, "unable to open database file") &&
		!strings.Contains(msg, "out of memory (14)") {
		return ""
	}
	user := "unknown"
	if u, uerr := osuser.Current(); uerr == nil {
		user = u.Username
	}
	dir := filepath.Dir(strings.TrimPrefix(dsn, "file:"))
	return fmt.Sprintf(
		"\n  hint: running as user %q; is %s missing, or owned by the service user?"+
			"\n  the cache directory is deliberately private to the service account —"+
			"\n  manual passes: sudo -u firehose firehose -config /etc/firehose/config.toml [-force]",
		user, dir)
}

// scanTime is a stored time in the display zone, or zero for NULL.
func (db *DB) scanTime(src sql.NullTime) time.Time {
	if !src.Valid {
		return time.Time{}
	}
	return src.Time.In(db.loc)
}
