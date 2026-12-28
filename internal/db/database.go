// Package db owns database lifecycle, persistence, and schema evolution.
// the on-disk SQLite schema.
//
// The database is a single SQLite file with core, benchmark, reversible
// artifact, compression-disposition, recorded-stream, optional
// session-telemetry, runtime-event, and collection-continuity tables:
// sessions (aggregate, INSERT on open + UPDATE roll-up),
// tool_calls (append-only, INSERT only), bench_runs (the benchmark
// headline store; one row per `ktx bench run` invocation; same
// nanoid-keyed shape as the other tables), compressed (the
// reversibility layer; one row per `ktx compress` invocation;
// references tool_calls.id via source_id FK), compression_dispositions (the
// monotonic hook-outcome projection keyed by source_id), and recorded_streams (the
// recording contract; one row per `ktx bench run` invocation, or per
// opt-in `ktx run --record-stream`; holds the verbatim JSONL stream the
// agent emitted — the authoritative cost evidence; references
// sessions.id via a NOT NULL FK and bench_runs.id via a NULLABLE FK so a
// ktx-run-captured stream can carry no bench parent). session_telemetry keeps
// accepted model-step observations separate from those evidence families and
// associates them to sessions by foreign key. runtime_event_intervals and
// runtime_events retain normalized fail-closed benchmark callback order without
// retaining raw callback bodies. collection_intervals records the exact target
// and ingress scope; ingress_continuity retains only lifecycle metadata. IDs are 16-char lowercase alpha
// nanoids where a table has a standalone ID.
// Content hashes are SHA-256 of the output field, stored as a separate
// column for verification without being the primary key.
//
// The compressed table is the reversibility layer: it
// holds compressed artifacts SEPARATE from tool_calls (which the bench
// cost-aggregates — injecting zero-cost non-evidence rows would
// corrupt the cost-summed evidence set). compressed.source_id
// REFERENCES tool_calls(id); with foreign_keys=1 enforced by Open's
// DSN, a compressed row cannot point at a non-existent tool_call.
// `ktx decompress <id>` resolves source_id and returns the source's
// original output bytes verbatim — reversal via retained originals at
// the pipeline boundary, not per-stage inversion.
//
// Dependencies are pinned here so the choice is explicit:
//
//   - github.com/matoous/go-nanoid/v2 — 16-char lowercase alpha IDs
//   - modernc.org/sqlite              — pure-Go SQLite driver, no CGO
package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	// Register the pure-Go SQLite driver used by database/sql.
	"modernc.org/sqlite"
)

func init() {
	if err := sqlite.RegisterDeterministicScalarFunction("ktx_unix_nano", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, ok := args[0].(string)
		if !ok {
			return nil, nil
		}
		return sortableTimestamp(text), nil
	}); err != nil {
		panic(err)
	}
}

// IDs use 16 lowercase letters, providing roughly 75 bits of entropy without
// ambiguous numeric characters.
const (
	idAlphabet = "abcdefghijklmnopqrstuvwxyz"
	idLength   = 16

	// A hook opens its database before its configured pipeline timeout starts.
	// Two one-second driver busy waits keep startup bounded near the default
	// two-second critical-path budget while allowing a lock that outlives one
	// busy wait to clear. The attempt limit also bounds context-unaware driver
	// waits.
	startupRetryDeadline    = 2 * time.Second
	startupRetryMaxAttempts = 2
	// A write-capable DB is process-local. One connection prevents concurrent
	// internal operations from opening competing SQLite write transactions.
	processLocalMaxOpenConns = 1
)

// sqliteDriver is the registered name of the modernc.org/sqlite driver.
const sqliteDriver = "sqlite"

func DefaultPath() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "ktx", "ktx.db"), nil
}

// Target preserves whether a database path was selected explicitly. Only the
// ambient default requires runtime proof at the CLI boundary.
type Target struct {
	Path     string
	Explicit bool
}

func (t Target) RequiresRuntimeProof() bool { return !t.Explicit }

// ResolveTarget applies path precedence without discarding ownership
// provenance.
func ResolveTarget(override string) (Target, error) {
	target := Target{Path: override, Explicit: override != ""}
	if target.Path == "" {
		target.Path = os.Getenv("KTX_DB")
		target.Explicit = target.Path != ""
	}
	if target.Path == "" {
		var err error
		target.Path, err = DefaultPath()
		if err != nil {
			return Target{}, err
		}
	}
	if err := auditDatabaseAccess("resolve", target.Path); err != nil {
		return Target{}, err
	}
	return target, nil
}

// ResolvePath applies the database path precedence:
//
//  1. override (the --path flag value, empty when absent)
//  2. KTX_DB environment variable
//  3. DefaultPath ($XDG_DATA_HOME/ktx/ktx.db)
//
// The --path flag is per-invocation only; nothing is persisted.
func ResolvePath(override string) (string, error) {
	target, err := ResolveTarget(override)
	if err != nil {
		return "", err
	}
	return target.Path, nil
}

// CanonicalPath returns the absolute, cleaned spelling of a database path.
// It is lexical and DB-free: it does not inspect the target or resolve
// filesystem symlinks.
func CanonicalPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("db: target path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("db: canonicalize target path: %w", err)
	}
	return filepath.Clean(absolute), nil
}

// IDPattern is the canonical regex for ktx IDs. Exported so
// the cli layer can validate sampled IDs without re-encoding the
// alphabet/length contract. Lives next to the schema / open helpers
// because the pattern is the on-the-wire contract for the IDs the
// schema and the open path produce together.
var IDPattern = regexp.MustCompile(`^[a-z]{16}$`)

// Open opens (or creates) the ktx database at path and ensures the schema is
// migrated. The parent directory is created if missing. Foreign
// keys are enforced so the tool_calls.session_id REFERENCES clause is
// meaningful, not decorative.
//
// PRAGMA user_version gates migration so a current-schema open performs no
// write transaction. Stale schemas are migrated and versioned atomically.
func Open(path string) (*DB, error) {
	started := time.Now()
	if path == "" {
		return nil, errors.New("db: open: path is empty")
	}
	if err := auditDatabaseAccess("open", path); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("db: open: create directory for %q: %w", path, err)
	}
	writer, err := newWriterCoordinator(path)
	if err != nil {
		return nil, fmt.Errorf("db: open: coordinate %q: %w", path, err)
	}

	var database *sql.DB
	var migrationCtx context.Context
	var migrationCancel context.CancelFunc
	migrationDone := false
	ctx, cancel := context.WithTimeout(context.Background(), startupRetryDeadline)
	err = writer.withLock(ctx, true, func() error {
		// modernc.org/sqlite reads _pragma query params and applies them per
		// connection. foreign_keys(1) enforces the tool_calls -> sessions FK on
		// every pooled connection, not just the first.
		dsn := (&url.URL{Scheme: "file", Path: writer.path}).String() + fmt.Sprintf("?_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_txlock=immediate", sqliteBusyTimeoutMS)
		var openErr error
		openStarted := time.Now()
		database, openErr = openSQLiteWithRetry(dsn, processLocalMaxOpenConns, startupLockRetryPolicy())
		openErr = AttributeDeadline(TimeoutRuntimeStartup, OperationOpen, openStarted,
			AttributeDatabaseUnavailable(OperationOpen, openStarted, openErr))
		if openErr != nil {
			return openErr
		}
		migrationCtx, migrationCancel = writeContext()
		migrationStarted := time.Now()
		migrationDone, openErr = migrateStep(migrationCtx, database, migrateTx)
		return AttributeDeadline(TimeoutMigration, OperationMigration, migrationStarted,
			AttributeDatabaseUnavailable(OperationMigration, migrationStarted, openErr))
	})
	cancel()
	if err != nil {
		if migrationCancel != nil {
			migrationCancel()
		}
		if database != nil {
			_ = database.Close()
		}
		return nil, fmt.Errorf("db: open %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	err = migrateWithCoordinator(migrationCtx, writer, database, migrationDone)
	migrationCancel()
	if err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("db: open %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}

	return &DB{db: database, writer: writer}, nil
}

// OpenExisting opens and migrates an existing database without create
// capability. SQLite mode=rw keeps an absent or concurrently removed target
// absent while retaining the normal transactional migration behavior.
func OpenExisting(path string) (*DB, error) {
	started := time.Now()
	if path == "" {
		return nil, errors.New("db: open existing: path is empty")
	}
	if err := auditDatabaseAccess("open", path); err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("db: open existing: canonicalize %q: %w", path, err)
	}
	writer, err := newWriterCoordinator(path)
	if err != nil {
		return nil, fmt.Errorf("db: open existing: coordinate %q: %w", path, err)
	}
	var database *sql.DB
	var migrationCtx context.Context
	var migrationCancel context.CancelFunc
	migrationDone := false
	ctx, cancel := context.WithTimeout(context.Background(), startupRetryDeadline)
	err = writer.withLock(ctx, false, func() error {
		dsn := (&url.URL{Scheme: "file", Path: absolute}).String() + fmt.Sprintf("?mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_txlock=immediate", sqliteBusyTimeoutMS)
		var openErr error
		openStarted := time.Now()
		database, openErr = openSQLiteWithRetry(dsn, processLocalMaxOpenConns, startupLockRetryPolicy())
		openErr = AttributeDeadline(TimeoutRuntimeStartup, OperationOpen, openStarted,
			AttributeDatabaseUnavailable(OperationOpen, openStarted, openErr))
		if openErr != nil {
			return openErr
		}
		migrationCtx, migrationCancel = writeContext()
		migrationStarted := time.Now()
		migrationDone, openErr = migrateStep(migrationCtx, database, migrateTx)
		return AttributeDeadline(TimeoutMigration, OperationMigration, migrationStarted,
			AttributeDatabaseUnavailable(OperationMigration, migrationStarted, openErr))
	})
	cancel()
	if err != nil {
		if migrationCancel != nil {
			migrationCancel()
		}
		if database != nil {
			_ = database.Close()
		}
		return nil, fmt.Errorf("db: open existing %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	err = migrateWithCoordinator(migrationCtx, writer, database, migrationDone)
	migrationCancel()
	if err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("db: open existing %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	return &DB{db: database, writer: writer}, nil
}

func migrateWithCoordinator(ctx context.Context, writer *writerCoordinator, database *sql.DB, done bool) error {
	migrationStarted := time.Now()
	for !done {
		if err := ctx.Err(); err != nil {
			return AttributeDeadline(TimeoutMigration, OperationMigration, migrationStarted, err)
		}
		coordinationCtx, coordinationCancel := context.WithTimeout(ctx, startupRetryDeadline)
		err := writer.withLock(coordinationCtx, false, func() error {
			var err error
			done, err = migrateStep(ctx, database, migrateTx)
			return err
		})
		coordinationCancel()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return AttributeDeadline(TimeoutMigration, OperationMigration, migrationStarted, ctxErr)
			}
			return AttributeDeadline(TimeoutMigration, OperationMigration, migrationStarted,
				AttributeDatabaseUnavailable(OperationMigration, migrationStarted, err))
		}
	}
	return nil
}

// OpenHook opens a current-schema database without creation, migration, or
// exclusive coordination. Missing and older supported databases fall back to
// Open, which rechecks and updates the schema under exclusive coordination.
//
// SQLite refuses to read while another hook commits, which on a slow disk can
// take longer than the startup budget. When the file header already names the
// current schema, OpenHook therefore leaves the first SQLite read to
// WithHookPreflight, which waits its turn among the other ktx processes.
func OpenHook(path string) (*DB, error) {
	if path == "" {
		return nil, errors.New("db: open hook: path is empty")
	}
	if err := auditDatabaseAccess("open", path); err != nil {
		return nil, err
	}
	if version, ok := headerSchemaVersion(path); ok && version == schemaVersion {
		dsn, err := hookDSN(path)
		if err != nil {
			return nil, err
		}
		writer, err := newWriterCoordinator(path)
		if err != nil {
			return nil, fmt.Errorf("db: open hook: coordinate %q: %w", path, err)
		}
		// sql.Open does not touch the file.
		database, err := sql.Open(sqliteDriver, dsn)
		if err != nil {
			return nil, fmt.Errorf("db: open hook %q: %w", path, err)
		}
		database.SetMaxOpenConns(processLocalMaxOpenConns)
		return &DB{db: database, writer: writer, unconfirmedPath: path}, nil
	}
	return openHookChecked(path)
}

// openHookChecked is OpenHook without the header shortcut: it reads the schema
// version through SQLite and creates or migrates the database when needed.
func openHookChecked(path string) (*DB, error) {
	started := time.Now()
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Open(path)
		}
		return nil, fmt.Errorf("db: inspect hook target %q: %w", path, err)
	}

	dsn, err := hookDSN(path)
	if err != nil {
		return nil, err
	}
	writer, err := newWriterCoordinator(path)
	if err != nil {
		return nil, fmt.Errorf("db: open hook: coordinate %q: %w", path, err)
	}
	database, err := openSQLiteWithRetry(dsn, processLocalMaxOpenConns, startupLockRetryPolicy())
	if err != nil {
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			return Open(path)
		}
		return nil, fmt.Errorf("db: open hook %q: %w", path,
			AttributeDeadline(TimeoutRuntimeStartup, OperationOpen, started,
				AttributeDatabaseUnavailable(OperationOpen, started, err)))
	}
	version, err := readSchemaVersionWithRetry(database, startupLockRetryPolicy())
	if err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("db: read hook schema version %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	if version == schemaVersion {
		return &DB{db: database, writer: writer}, nil
	}
	if closeErr := database.Close(); closeErr != nil {
		return nil, fmt.Errorf("db: close hook database %q: %w", path, closeErr)
	}
	if version > schemaVersion {
		return nil, newerSchemaError(version)
	}
	return Open(path)
}

func hookDSN(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("db: open hook: canonicalize %q: %w", path, err)
	}
	return (&url.URL{Scheme: "file", Path: absolute}).String() + fmt.Sprintf("?mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_txlock=immediate", sqliteBusyTimeoutMS), nil
}

// headerSchemaVersion reads user_version from the SQLite file header, without a
// lock. The value can be out of date or belong to an unfinished migration, so
// it only decides how to open the database, never whether to write to it.
func headerSchemaVersion(path string) (int, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	var header [100]byte
	if _, err := io.ReadFull(file, header[:]); err != nil || string(header[:16]) != "SQLite format 3\x00" {
		return 0, false
	}
	return int(int32(binary.BigEndian.Uint32(header[60:64]))), true
}

// OpenReadOnly opens an existing SQLite database with a single connection.
// SQLite's mode=ro is the write-enforcement boundary; query_only adds defense
// in depth. The returned handle holds shared supported-access ownership until
// Close, so supported writers cannot overlap its SQLite reads or change the
// schema after OpenQuery validates it.
func OpenReadOnly(path string) (*DB, error) {
	started := time.Now()
	if err := auditDatabaseAccess("open_read_only", path); err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	reader, err := newWriterCoordinator(path)
	if err != nil {
		return nil, fmt.Errorf("db: open read-only: coordinate %q: %w", path, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), startupRetryDeadline)
	defer cancel()
	lease, err := reader.acquire(ctx, false, coordinationShared)
	if err != nil {
		return nil, AttributeDatabaseUnavailable(OperationOpen, started, err)
	}
	uri := (&url.URL{Scheme: "file", Path: absolute}).String() + fmt.Sprintf("?mode=ro&_pragma=busy_timeout(%d)", sqliteBusyTimeoutMS)
	database, err := openSQLiteWithRetry(uri, 1, startupLockRetryPolicy())
	if err != nil {
		_ = lease.Close()
		return nil, AttributeDeadline(TimeoutRuntimeStartup, OperationOpen, started,
			AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	if _, err := database.Exec("PRAGMA query_only = ON"); err != nil {
		_ = database.Close()
		_ = lease.Close()
		return nil, AttributeDatabaseUnavailable(OperationOpen, started, err)
	}
	return &DB{db: database, lease: lease}, nil
}

// OpenReadOnlyRecovered is OpenReadOnly for a database ktx owns. When a killed
// writer left a rollback journal, a read-only connection cannot apply it, so
// this first rolls the unfinished transaction back and then opens read-only.
// Retained archives must use OpenReadOnly, which never writes.
func OpenReadOnlyRecovered(path string) (*DB, error) {
	database, err := OpenReadOnly(path)
	if !isSQLiteRollbackError(err) {
		return database, err
	}
	if err := rollBackAbandonedJournal(path); err != nil {
		return nil, fmt.Errorf("db: roll back interrupted write in %q: %w", path, err)
	}
	return OpenReadOnly(path)
}

// rollBackAbandonedJournal lets SQLite undo an interrupted transaction. The
// exclusive lease keeps every ktx process out, and SQLite itself leaves a
// journal alone while its writer still holds a lock. Nothing else is changed:
// the database is neither created nor migrated.
func rollBackAbandonedJournal(path string) error {
	started := time.Now()
	if err := auditDatabaseAccess("open", path); err != nil {
		return err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	writer, err := newWriterCoordinator(path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), startupRetryDeadline)
	defer cancel()
	err = writer.withLock(ctx, false, func() error {
		dsn := (&url.URL{Scheme: "file", Path: absolute}).String() + fmt.Sprintf("?mode=rw&_pragma=busy_timeout(%d)", sqliteBusyTimeoutMS)
		database, err := openSQLiteWithRetry(dsn, 1, startupLockRetryPolicy())
		if err != nil {
			return err
		}
		// Any read applies the journal before it returns.
		_, err = readSchemaVersionWithRetry(database, startupLockRetryPolicy())
		return errors.Join(err, database.Close())
	})
	return AttributeDatabaseUnavailable(OperationOpen, started, err)
}

// OpenQuery returns a current-schema *DB that cannot modify persistent state.
// An absent database is represented by an ephemeral empty current schema so
// query commands preserve their empty/not-found results without creating a file.
func OpenQuery(path string) (*DB, error) {
	started := time.Now()
	if path == "" {
		return nil, errors.New("db: open query: path is empty")
	}
	if err := auditDatabaseAccess("inspect", path); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return openEmptyQuery()
		}
		return nil, fmt.Errorf("db: inspect query target %q: %w", path, err)
	}

	database, err := OpenReadOnlyRecovered(path)
	if err != nil {
		return nil, fmt.Errorf("db: open query %q: %w", path, err)
	}
	version, err := readSchemaVersionWithRetry(database.db, startupLockRetryPolicy())
	if err != nil {
		database.Close()
		return nil, fmt.Errorf("db: read query schema version %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
	}
	if version < schemaVersion {
		if err := database.CheckReadableCoreSchema(); err != nil {
			database.Close()
			return nil, err
		}
		if err := database.Close(); err != nil {
			return nil, fmt.Errorf("db: close query database before readiness %q: %w", path, err)
		}
		prepared, err := OpenExisting(path)
		if err != nil {
			return nil, fmt.Errorf("db: prepare query database %q: %w", path, err)
		}
		if err := prepared.Close(); err != nil {
			return nil, fmt.Errorf("db: close prepared query database %q: %w", path, err)
		}
		database, err = OpenReadOnlyRecovered(path)
		if err != nil {
			return nil, fmt.Errorf("db: reopen prepared query database %q: %w", path, err)
		}
		// Readiness released its exclusive lease. A queued newer writer may
		// have upgraded before this fresh shared lease was acquired.
		version, err = readSchemaVersionWithRetry(database.db, startupLockRetryPolicy())
		if err != nil {
			database.Close()
			return nil, fmt.Errorf("db: recheck prepared query schema version %q: %w", path, AttributeDatabaseUnavailable(OperationOpen, started, err))
		}
	}
	if version > schemaVersion {
		database.Close()
		return nil, newerSchemaError(version)
	}
	if version < schemaVersion {
		database.Close()
		return nil, fmt.Errorf("db: query schema changed from prepared version %d to %d", schemaVersion, version)
	}
	if err := checkRequiredColumns(database.db); err != nil {
		database.Close()
		return nil, fmt.Errorf("db: validate current query schema: %w", err)
	}
	database.queryPath = path
	return database, nil
}

func openEmptyQuery() (*DB, error) {
	database, err := OpenMemory()
	if err != nil {
		return nil, err
	}
	database.db.SetMaxOpenConns(1)
	if _, err := database.db.Exec("PRAGMA query_only = ON"); err != nil {
		database.Close()
		return nil, fmt.Errorf("db: configure empty query database: %w", err)
	}
	return database, nil
}

type sqliteLockRetryPolicy struct {
	deadline    time.Duration
	maxAttempts int
	retryDelay  func(int) time.Duration
}

func startupLockRetryPolicy() sqliteLockRetryPolicy {
	return sqliteLockRetryPolicy{
		deadline:    startupRetryDeadline,
		maxAttempts: startupRetryMaxAttempts,
		retryDelay:  func(int) time.Duration { return 0 },
	}
}

// openSQLiteWithRetry retries only physical-connection startup failures caused
// by SQLite's BUSY or LOCKED codes. Each failed pool is closed before another
// connection can be opened, so its connection and any partially applied
// pragmas cannot outlive the retry.
func openSQLiteWithRetry(dsn string, maxOpenConns int, policy sqliteLockRetryPolicy) (*sql.DB, error) {
	if policy.maxAttempts < 1 {
		policy.maxAttempts = 1
	}
	deadline := time.Now().Add(policy.deadline)
	for attempt := 0; attempt < policy.maxAttempts; attempt++ {
		database, err := sql.Open(sqliteDriver, dsn)
		if err != nil {
			if database != nil {
				_ = database.Close()
			}
			return nil, err
		}
		if maxOpenConns > 0 {
			database.SetMaxOpenConns(maxOpenConns)
		}
		err = database.Ping()
		if err == nil {
			return database, nil
		}
		_ = database.Close()
		if !isSQLiteLockError(err) || !waitSQLiteLockRetry(policy, deadline, attempt) {
			return nil, err
		}
	}
	return nil, errors.New("db: sqlite startup retry exhausted without an error")
}

// retrySQLiteLock retries only lock errors and returns the original error when
// no retry is permitted. The deadline prevents another retry from starting
// after the startup budget; maxAttempts bounds driver busy waits that do not
// observe a Go context.
func retrySQLiteLock(policy sqliteLockRetryPolicy, attempt func() error) error {
	if policy.maxAttempts < 1 {
		policy.maxAttempts = 1
	}
	deadline := time.Now().Add(policy.deadline)
	for i := 0; i < policy.maxAttempts; i++ {
		err := attempt()
		if err == nil || !isSQLiteLockError(err) {
			return err
		}
		if !waitSQLiteLockRetry(policy, deadline, i) {
			return err
		}
	}
	return errors.New("db: sqlite lock retry exhausted without an error")
}

func waitSQLiteLockRetry(policy sqliteLockRetryPolicy, deadline time.Time, attempt int) bool {
	if attempt+1 == policy.maxAttempts || time.Now().After(deadline) {
		return false
	}
	delay := policy.retryDelay(attempt)
	if delay <= 0 {
		return true
	}
	if time.Now().Add(delay).After(deadline) {
		return false
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	<-timer.C
	return true
}

// OpenWithoutMigration wraps an existing *sql.DB without changing its schema.
// It applies the same process-local connection ownership as normal writes.
// Callers remain responsible for establishing the schema and pragmas before
// wrapping it.
func OpenWithoutMigration(sqlDB *sql.DB) (*DB, error) {
	if sqlDB == nil {
		return nil, errors.New("db: open without migration: sqlDB is nil")
	}
	sqlDB.SetMaxOpenConns(processLocalMaxOpenConns)
	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("db: open without migration: ping: %w", err)
	}
	return &DB{db: sqlDB}, nil
}

// OpenMemory returns a fresh, migrated in-memory database with foreign-key
// enforcement enabled. The caller must close it.
func OpenMemory() (*DB, error) {
	dsn := "file::memory:?_pragma=foreign_keys(1)"

	db, err := sql.Open(sqliteDriver, dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open memory: %w", err)
	}
	db.SetMaxOpenConns(processLocalMaxOpenConns)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("db: open memory: %w", err)
	}

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("db: migrate memory: %w", err)
	}

	return &DB{db: db}, nil
}

// DB is a handle to the ktx database. The underlying *sql.DB is unexported
// because callers reach the database through methods, not by reaching into
// the handle.
type DB struct {
	db     *sql.DB
	writer *writerCoordinator
	lease  *coordinationLease
	// unconfirmedPath is set while only the file header vouches for the schema.
	unconfirmedPath string
	// queryPath is the file behind a query handle, set by OpenQuery so that a
	// long report can reopen it between reads.
	queryPath string
	// nextTurn is when the next read turn may take the file again.
	nextTurn time.Time
	// turnEnded, when set by a test, runs after each read turn of a file, when
	// writers may enter.
	turnEnded func()
}

// HookWriter keeps a hook's independently committed acceptance phases under
// one process-wide exclusive coordination lease. Its methods do not acquire
// coordination again.
type HookWriter struct{ db *DB }

// WithHookPreflight runs the hook's read-only retry inspection under shared
// coordination, so it cannot overlap a supported writer's SQLite commit. The
// first call also confirms a schema that OpenHook took from the file header. If
// SQLite does not agree, for example because a killed migration left a journal
// to roll back, the database is opened again with the full check, which
// migrates it.
func (d *DB) WithHookPreflight(fn func() error) (err error) {
	if d.writer == nil {
		return fn()
	}
	ctx, cancel := writeContext()
	defer cancel()
	lease, err := d.acquireHookPreflight(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := lease.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("db: release hook preflight coordination: %w", closeErr)
		}
	}()
	return fn()
}

func (d *DB) acquireHookPreflight(ctx context.Context) (*coordinationLease, error) {
	lease, err := d.writer.acquire(ctx, false, coordinationShared)
	if d.unconfirmedPath == "" || errors.Is(err, errCoordinationUnavailable) {
		return lease, err
	}
	if err == nil {
		// Another SQLite client can still hold the file.
		var version int
		version, err = readSchemaVersionWithRetry(d.db, startupLockRetryPolicy())
		if err == nil && version == schemaVersion {
			d.unconfirmedPath = ""
			return lease, nil
		}
		if closeErr := lease.Close(); closeErr != nil || isSQLiteLockError(err) {
			return nil, errors.Join(err, closeErr)
		}
	}
	checked, err := openHookChecked(d.unconfirmedPath)
	if err != nil {
		return nil, err
	}
	closeErr := d.db.Close()
	d.db, d.writer, d.unconfirmedPath = checked.db, checked.writer, ""
	if closeErr != nil {
		return nil, fmt.Errorf("db: close unconfirmed hook database: %w", closeErr)
	}
	return d.writer.acquire(ctx, false, coordinationShared)
}

// WithHookWriter validates the schema and runs fn while holding one exclusive
// coordination lease. Transactions started by HookWriter methods remain
// separate commits.
func (d *DB) WithHookWriter(fn func(*HookWriter) error) error {
	ctx, cancel := writeContext()
	defer cancel()
	started := time.Now()
	err := d.writer.withLock(ctx, false, func() error {
		version, err := readCompatibleSchemaVersion(ctx, d.db)
		if err != nil {
			return err
		}
		if version < schemaVersion {
			return fmt.Errorf("db: hook schema changed from prepared version %d to %d", schemaVersion, version)
		}
		return fn(&HookWriter{db: d})
	})
	return AttributeDeadline(TimeoutOperation, OperationSource, started, err)
}

// PrepareToolCall performs soft-fail cost derivation before hook coordination.
func (d *DB) PrepareToolCall(tc *ToolCall) { d.deriveCost(tc) }

func (d *DB) withWriteTx(ctx context.Context, fn func(*sql.Tx) error) error {
	started := time.Now()
	err := d.writer.withLock(ctx, false, func() error {
		return withWriteTx(ctx, d.db, func(tx *sql.Tx) error {
			// Managed writers must recheck inside both the coordination lease
			// and each retried transaction, before any evidence callback runs.
			// Migration uses the raw transaction helper; memory and explicit
			// unmigrated inspection handles retain their existing contracts.
			if d.writer != nil {
				if _, err := readCompatibleSchemaVersion(ctx, tx); err != nil {
					return err
				}
			}
			return fn(tx)
		})
	})
	return AttributeDeadline(TimeoutOperation, "", started, err)
}

func readCompatibleSchemaVersion(ctx context.Context, database rowQueryer) (int, error) {
	var version int
	if err := database.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("db: recheck prepared schema version: %w", err)
	}
	if version > schemaVersion {
		return version, newerSchemaError(version)
	}
	return version, nil
}

// Close closes the database handle, releasing the underlying SQLite
// connection pool. It is safe to call on a nil *DB.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	var databaseErr error
	if d.db != nil {
		databaseErr = d.db.Close()
	}
	return errors.Join(databaseErr, d.lease.Close())
}

// DB returns the underlying *sql.DB handle. Production callers should
// prefer the typed methods on *DB (GetToolCall, PersistToolCall,
// InsertCompressed, …); this escape hatch exists for failure-mode
// tests that need to simulate out-of-band corruption (e.g. deleting a
// source tool_call row with FKs temporarily disabled to verify the
// compressed-row not-found path — a tool_calls INSERT-only contract violation simulation). The
// returned handle is the live pool; callers must not Close it (use
// Close on the enclosing *DB instead).
func (d *DB) DB() *sql.DB {
	if d == nil {
		return nil
	}
	return d.db
}
