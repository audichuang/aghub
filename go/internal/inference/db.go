package inference

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// FileName is the database file under the app data directory.
const FileName = "inference_providers.db"

const (
	busyTimeout = 5 * time.Second
	sqliteBusy  = 5 // the primary result code
)

// Byte copies of crates/inference/migrations (a test compares them): their
// SHA-384 is what both builds record in _sqlx_migrations.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// sqlx's own statements, verbatim: sqlite_master keeps the first one, and -v
// prints them all.
const (
	migrationsTable = `
CREATE TABLE IF NOT EXISTS _sqlx_migrations (
    version BIGINT PRIMARY KEY,
    description TEXT NOT NULL,
    installed_on TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    success BOOLEAN NOT NULL,
    checksum BLOB NOT NULL,
    execution_time BIGINT NOT NULL
);
                `
	recordMigration = `
    INSERT INTO _sqlx_migrations ( version, description, success, checksum, execution_time )
    VALUES ( ?1, ?2, TRUE, ?3, -1 )
        `
	timeMigration = `
    UPDATE _sqlx_migrations
    SET execution_time = ?1
    WHERE version = ?2
                `
)

// open is one connection set up as sqlx does it, with the schema migrated. A
// newer or modified schema is refused.
func (s Store) open() (*conn, error) {
	path := paths.Join(s.Dir, FileName)
	if err := lock.MkdirAll(s.Dir); err != nil {
		return nil, fmt.Errorf("IO error: %s", model.IOMessage(err))
	}
	pool, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, dbError(err)
	}
	single, err := pool.Conn(context.Background()) // the pragmas are per connection
	if err != nil {
		pool.Close()
		// sqlx reports the extended code, which this driver only enables once
		// the open succeeded: SQLITE_CANTOPEN_ISDIR, a Windows-only answer.
		if info, statErr := os.Stat(path); runtime.GOOS == "windows" && statErr == nil && info.IsDir() {
			return nil, errors.New("database error: error returned from database: (code: 526) unable to open database file")
		}
		return nil, dbError(err)
	}
	c := &conn{pool: pool, Conn: single, log: s.Warn, verbose: s.Verbose}
	err = c.exec(fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeout.Milliseconds())) // an API call in sqlx, hence not traced
	for _, pragma := range []string{
		"PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA synchronous = NORMAL; ",
		"PRAGMA foreign_keys = ON",
	} {
		if err == nil {
			err = retryBusy(func() error { _, err := c.query(pragma); return err })
		}
	}
	if err != nil {
		err = dbError(err)
	} else {
		err = migrate(c)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// retryBusy repeats f while SQLite answers SQLITE_BUSY without consulting the
// busy timeout, as the switch of a new database to WAL does when another process
// makes it too. A call that already waited out the timeout is not repeated.
func retryBusy(f func() error) error {
	deadline := time.Now().Add(busyTimeout)
	for {
		err := f()
		var failure *sqlite.Error
		if !errors.As(err, &failure) || failure.Code()&0xff != sqliteBusy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dsn is path with the driver's options. SQLite reads a "file:" path as a URI,
// as it does in the Rust build; any other path is only a file name.
func dsn(path string) string {
	separator := "?"
	if strings.HasPrefix(path, "file:") {
		if strings.Contains(path, "?") {
			separator = "&"
		}
	} else if strings.Contains(path, "?") { // the driver would cut it there
		path = strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(filepath.ToSlash(path))
		if strings.HasPrefix(path, "//") {
			path = "//" + path // an empty URI authority
		}
		path = "file:" + path
	}
	// _error_rc: a failed open reports its own code, not a stale message.
	return path + separator + "_error_rc=1"
}

// sqlxMessage renders a driver error as sqlx's Display does.
func sqlxMessage(err error) string {
	var failure *sqlite.Error
	if !errors.As(err, &failure) {
		return err.Error()
	}
	// The driver's text is "<errstr>: <errmsg> (<code>)", or without errmsg
	// when it only repeats errstr.
	text := failure.Error()
	if i := strings.LastIndex(text, " ("+strconv.Itoa(failure.Code())+")"); i >= 0 {
		text = text[:i]
	}
	if _, message, found := strings.Cut(text, ": "); found {
		text = message
	}
	return fmt.Sprintf("error returned from database: (code: %d) %s", failure.Code(), text)
}

func dbError(err error) error { return errors.New("database error: " + sqlxMessage(err)) }

func migrationError(err error) error {
	return fmt.Errorf("database error: while executing migrations: %s", sqlxMessage(err))
}

type migration struct {
	version     int64
	description string
	sql         string
}

func migrations() []migration {
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		panic(err)
	}
	out := make([]migration, len(names))
	for i, name := range names { // Glob sorts, and versions are zero-padded
		number, description, _ := strings.Cut(strings.TrimSuffix(name[len("migrations/"):], ".sql"), "_")
		version, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			panic(err)
		}
		text, err := migrationFiles.ReadFile(name)
		if err != nil {
			panic(err)
		}
		out[i] = migration{version, strings.ReplaceAll(description, "_", " "), string(text)}
	}
	return out
}

// migrate is sqlx's Migrator::run, in its order of checks.
func migrate(c *conn) error {
	if _, err := c.query(migrationsTable); err != nil {
		return migrationError(err)
	}
	dirty, err := c.first("SELECT version FROM _sqlx_migrations WHERE success = false ORDER BY version LIMIT 1")
	if err != nil {
		return migrationError(err)
	}
	if dirty != nil {
		version, err := decodeInt("0", dirty[0])
		if err != nil {
			return migrationError(err)
		}
		return fmt.Errorf("database error: migration %d is partially applied; fix and remove row from `_sqlx_migrations` table", version)
	}

	rows, err := c.query("SELECT version, checksum FROM _sqlx_migrations ORDER BY version")
	if err != nil {
		return migrationError(err)
	}
	applied := map[int64][]byte{}
	var versions []int64
	for _, row := range rows {
		version, err := decodeInt("0", row[0])
		if err != nil {
			return migrationError(err)
		}
		if applied[version], err = decodeBlob("1", row[1]); err != nil {
			return migrationError(err)
		}
		versions = append(versions, version)
	}

	known := migrations()
	for _, version := range versions {
		if !slices.ContainsFunc(known, func(m migration) bool { return m.version == version }) {
			return fmt.Errorf("database error: migration %d was previously applied but is missing in the resolved migrations", version)
		}
	}
	for _, m := range known {
		checksum := sha512.Sum384([]byte(m.sql))
		if recorded, ok := applied[m.version]; ok {
			if !bytes.Equal(recorded, checksum[:]) {
				return fmt.Errorf("database error: migration %d was previously applied but has been modified", m.version)
			}
			continue
		}
		if err := apply(c, m, checksum[:]); err != nil {
			return err
		}
	}
	return nil
}

func apply(c *conn, m migration, checksum []byte) error {
	start := time.Now()
	// Unlike sqlx, take the write lock first and look again: another process may
	// be migrating the same new data directory.
	if err := c.exec("BEGIN IMMEDIATE"); err != nil {
		return migrationError(err)
	}
	defer c.exec("ROLLBACK") // fails, harmlessly, after the commit
	var done bool
	if err := c.QueryRowContext(context.Background(),
		"SELECT EXISTS (SELECT 1 FROM _sqlx_migrations WHERE version = ?1)", m.version).Scan(&done); err != nil {
		return migrationError(err)
	}
	if done {
		return nil
	}
	if _, err := c.query(m.sql); err != nil {
		return fmt.Errorf("database error: while executing migration %d: %s", m.version, sqlxMessage(err))
	}
	if _, err := c.query(recordMigration, m.version, m.description, checksum); err != nil {
		return migrationError(err)
	}
	if err := c.exec("COMMIT"); err != nil {
		return migrationError(err)
	}
	if _, err := c.query(timeMigration, time.Since(start).Nanoseconds(), m.version); err != nil {
		return migrationError(err)
	}
	return nil
}
