package measurements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrUnavailable is what a reading gets while the file cannot be opened.
var ErrUnavailable = errors.New("the file of the measurements cannot be opened")

// errFormat is about a file made by another version of Marineris.
var errFormat = errors.New("its format is not this version's")

// setAsideSuffix is added to the name of a file that is set aside.
const setAsideSuffix = ".old"

// format marks the files this version can use. It follows from the schema:
// nobody has to remember to change it.
var format = int32(crc32.ChecksumIEEE([]byte(schema))) //nolint:gosec // any 32 bits do

// use calls f with the file, which is opened if it is not yet: whatever was
// wrong with it may be over. One that is damaged, or not of this version, is set
// aside, and f gets an empty one.
func (h *History) use(ctx context.Context, f func(*sql.DB) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.try(ctx, f)
	if !unusable(err) {
		return err
	}
	if h.db != nil {
		h.db.Close()
		h.db = nil
	}
	if e := setAside(h.path); e != nil {
		return fmt.Errorf("%w: %w; it cannot be set aside: %w", ErrUnavailable, err, e)
	}
	h.log.Warn("the file of the measurements could not be used: the history starts again in an empty one",
		"err", err, "set_aside", h.path+setAsideSuffix)
	return h.try(ctx, f)
}

func (h *History) try(ctx context.Context, f func(*sql.DB) error) error {
	if h.closed {
		return ErrUnavailable
	}
	if h.db == nil {
		db, err := open(ctx, h.path)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		h.db = db
	}
	return f(h.db)
}

func unusable(err error) bool {
	if errors.Is(err, errFormat) {
		return true
	}
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	code := e.Code() & 0xff // without the details of an extended code
	return code == sqlite3.SQLITE_CORRUPT || code == sqlite3.SQLITE_NOTADB
}

// setAside renames the file at path, in place of the one set aside before.
func setAside(path string) error {
	// The file first: SQLite drops the journal of a file that is not there.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := os.Rename(path+suffix, path+setAsideSuffix+suffix)
		if errors.Is(err, fs.ErrNotExist) {
			// Nor does the new one keep the journal of the one before.
			err = os.Remove(path + setAsideSuffix + suffix)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// open opens the file at path, and creates it if needed.
func open(ctx context.Context, path string) (*sql.DB, error) {
	// Before SQLite does it: the files it puts next to this one have its mode.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path from process configuration
	if err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // as the main database (internal/store)
	if err := prepare(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// prepare gives an empty file its tables, and refuses one of another format.
func prepare(ctx context.Context, db *sql.DB) error {
	var version int32
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT user_version, (SELECT count(*) FROM sqlite_master) FROM pragma_user_version`).Scan(&version, &tables); err != nil {
		return err
	}
	if tables == 0 && version == 0 {
		return transaction(ctx, db, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, fmt.Sprintf("%sPRAGMA user_version = %d", schema, format))
			return err
		})
	}
	if version != format {
		return errFormat
	}
	return nil
}

func transaction(ctx context.Context, db *sql.DB, f func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // nothing to undo once committed
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}
