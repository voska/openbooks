// Package store provides the dual-driver (SQLite + PostgreSQL) database engine,
// versioned embedded migrations, and portable query rebinding.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // Register PostgreSQL driver.
	_ "modernc.org/sqlite"             // Register pure-Go SQLite driver (CGO_ENABLED=0).
)

//go:embed migrations/common/*.sql migrations/sqlite/*.sql migrations/postgres/*.sql
var migrationsFS embed.FS

// Dialect identifies the active SQL backend.
type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
)

// ErrUnsupportedDSN indicates an unrecognized database connection string.
var ErrUnsupportedDSN = errors.New("unsupported database DSN")

// DB wraps *sql.DB with dialect awareness and portable placeholder rebinding.
type DB struct {
	SQL     *sql.DB
	Dialect Dialect
	DSN     string
}

// Open opens either a PostgreSQL connection (postgres:// or postgresql://) or a
// local SQLite database file/URI (path, file:..., or :memory:), configuring
// SQLite WAL mode and strict foreign keys automatically.
func Open(ctx context.Context, dsn string) (*DB, error) {
	return open(ctx, dsn, false)
}

// OpenReadOnly connects without creating a database or changing its journal mode.
func OpenReadOnly(ctx context.Context, dsn string) (*DB, error) {
	return open(ctx, dsn, true)
}

func open(ctx context.Context, dsn string, readOnly bool) (*DB, error) {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty DSN", ErrUnsupportedDSN)
	}

	if strings.HasPrefix(trimmed, "postgres://") || strings.HasPrefix(trimmed, "postgresql://") {
		if readOnly {
			u, err := url.Parse(trimmed)
			if err != nil {
				return nil, ErrUnsupportedDSN
			}
			q := u.Query()
			q.Set("default_transaction_read_only", "on")
			u.RawQuery = q.Encode()
			trimmed = u.String()
		}
		sqlDB, err := sql.Open("pgx", trimmed)
		if err != nil {
			return nil, fmt.Errorf("open postgres: %w", err)
		}
		if err := sqlDB.PingContext(ctx); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("ping postgres: %w", err)
		}
		return &DB{SQL: sqlDB, Dialect: DialectPostgres, DSN: trimmed}, nil
	}

	// Local SQLite path or memory DSN.
	if readOnly {
		if trimmed == ":memory:" {
			return nil, ErrUnsupportedDSN
		}
		if strings.HasPrefix(trimmed, "file:") {
			// A caller's mode or connection pragmas can initialize or modify the file.
			if end := strings.IndexAny(trimmed, "?#"); end >= 0 {
				trimmed = trimmed[:end]
			}
		} else {
			path, err := filepath.Abs(trimmed)
			if err != nil {
				return nil, fmt.Errorf("resolve sqlite path: %w", err)
			}
			trimmed = (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
		}
		trimmed += "?mode=ro"
	} else if trimmed != ":memory:" && !strings.HasPrefix(trimmed, "file:") {
		dir := filepath.Dir(trimmed)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create sqlite parent dir: %w", err)
			}
		}
	}

	sqlDB, err := sql.Open("sqlite", trimmed)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Serialize SQLite writes within one connection pool slot to eliminate SQLITE_BUSY races.
	sqlDB.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if !readOnly && trimmed != ":memory:" {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL;", "PRAGMA synchronous = NORMAL;")
	}
	for _, p := range pragmas {
		if _, err := sqlDB.ExecContext(ctx, p); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("apply sqlite pragma %q: %w", p, err)
		}
	}
	return &DB{SQL: sqlDB, Dialect: DialectSQLite, DSN: trimmed}, nil
}

// Close closes the underlying database pool.
func (db *DB) Close() error {
	if db == nil || db.SQL == nil {
		return nil
	}
	if err := db.SQL.Close(); err != nil {
		return fmt.Errorf("close db: %w", err)
	}
	return nil
}

// Rebind converts portable `?` placeholders into `$1, $2, ...` for PostgreSQL.
func (db *DB) Rebind(query string) string {
	if db.Dialect != DialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	argIdx := 1
	inSingle := false
	for i := range len(query) {
		ch := query[i]
		if ch == '\'' {
			inSingle = !inSingle
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(argIdx))
			argIdx++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// Migrate applies all pending common and dialect-specific migrations atomically.
func (db *DB) Migrate(ctx context.Context) error {
	const createTable = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TEXT NOT NULL
);`
	if _, err := db.SQL.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	steps, err := loadMigrations(db.Dialect)
	if err != nil {
		return err
	}

	for _, step := range steps {
		applied, err := db.isMigrationApplied(ctx, step.version)
		if err != nil {
			return err
		}
		if applied {
			continue
		}
		if err := db.applyMigration(ctx, step); err != nil {
			return err
		}
	}
	return nil
}

type migrationStep struct {
	version string
	sqlText string
}

func loadMigrations(dialect Dialect) ([]migrationStep, error) {
	commonFiles, err := fs.Glob(migrationsFS, "migrations/common/*.sql")
	if err != nil {
		return nil, fmt.Errorf("glob common migrations: %w", err)
	}
	dialectDir := fmt.Sprintf("migrations/%s/*.sql", dialect)
	dialectFiles, err := fs.Glob(migrationsFS, dialectDir)
	if err != nil {
		return nil, fmt.Errorf("glob %s migrations: %w", dialect, err)
	}

	// Sort deterministically by filename prefix (0001_...), running common before dialect triggers.
	type rawFile struct {
		sortKey string
		version string
		path    string
	}
	var all []rawFile
	for _, p := range commonFiles {
		base := filepath.Base(p)
		prefix := strings.SplitN(base, "_", 2)[0]
		all = append(all, rawFile{sortKey: prefix + "_0_" + base, version: "common/" + base, path: p})
	}
	for _, p := range dialectFiles {
		base := filepath.Base(p)
		prefix := strings.SplitN(base, "_", 2)[0]
		all = append(all, rawFile{sortKey: prefix + "_1_" + base, version: string(dialect) + "/" + base, path: p})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].sortKey < all[j].sortKey })

	steps := make([]migrationStep, 0, len(all))
	for _, item := range all {
		data, err := migrationsFS.ReadFile(item.path)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", item.path, err)
		}
		steps = append(steps, migrationStep{version: item.version, sqlText: string(data)})
	}
	return steps, nil
}

func (db *DB) isMigrationApplied(ctx context.Context, version string) (bool, error) {
	var count int
	q := db.Rebind("SELECT COUNT(*) FROM schema_migrations WHERE version = ?")
	if err := db.SQL.QueryRowContext(ctx, q, version).Scan(&count); err != nil {
		return false, fmt.Errorf("check migration %s: %w", version, err)
	}
	return count > 0, nil
}

func (db *DB) applyMigration(ctx context.Context, step migrationStep) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", step.version, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, step.sqlText); err != nil {
		return fmt.Errorf("exec migration %s: %w", step.version, err)
	}
	q := db.Rebind("INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)")
	if _, err := tx.ExecContext(ctx, q, step.version, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("record migration %s: %w", step.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", step.version, err)
	}
	return nil
}

// AppliedMigrations lists all applied migration versions in order.
func (db *DB) AppliedMigrations(ctx context.Context) ([]string, error) {
	rows, err := db.SQL.QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY applied_at, version")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var versions []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan migration: %w", err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate migrations: %w", err)
	}
	return versions, nil
}
