// Database inspection helpers for `ktx doctor`.
//
// The doctor command is a read-only health check. The store
// exposes schema and ID-format probes here so the cli layer can render a
// structured report without reaching into the unexported *sql.DB. Each
// probe returns a plain error (or nil) so the cli can format the detail
// without coupling to a specific error type.
//
// These helpers are read-only — they query but never mutate. Doctor opens the
// database through OpenReadOnly and wraps that connection without migration.
//
// Core vs cost-publication schema checks: the core columns are a hard
// requirement for `ktx doctor` (a missing core column means the
// database cannot be loaded), while the cost-publication columns are a
// soft check (a missing cost-publication column means the database has
// not yet been migrated to the cost-publication schema; core records
// still load, the cost-publication fields just stay NULL on insert).
// The split keeps the doctor exit code honest: an
// unmigrated database is a "warning" / "degraded" state, not a hard
// error.
//
// bench_runs table check: the bench_runs table is a soft
// requirement for `ktx doctor` (a missing bench_runs table means the
// database predates the bench_runs schema; core + cost-publication
// records are still queryable). The doctor reports an
// unmigrated database as a normal-severity warning — degraded,
// not error. A partial bench_runs schema (some columns missing) is also a
// warning. After a compatible binary is installed and verified, migrate()
// repairs either state on a deliberate Open-backed invocation.
package db

import (
	"database/sql"
	"fmt"
	"sort"
)

// queryer is the minimal interface satisfied by both *sql.DB and *sql.Tx.
// It lets tableColumns run inside or outside a transaction — the migrate
// path inspects the schema inside the migration transaction (so the
// existence check sees the not-yet-committed state), while the doctor
// path inspects outside any transaction (read-only).
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// SchemaVersion returns PRAGMA user_version without changing the database.
func (d *DB) SchemaVersion() (int, error) {
	var version int
	if err := d.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// expectedSchema mirrors the core two-table schema. Each
// table lists the columns ktx requires for core record I/O to function;
// the doctor schema check verifies every expected column is present.
// Extra columns are tolerated (forward-compatible with cost-publication fields).
//
// The cost-publication columns live in costSchema below; they are checked
// separately by HasCostColumns so an unmigrated database is reported as a
// warning rather than a hard error. See CheckSchema / HasCostColumns.
var expectedSchema = map[string][]string{
	"sessions": {
		"id",
		"agent",
		"agent_attribution_authority",
		"started_at",
		"ended_at",
		"last_seen_at",
		"tool_call_count",
	},
	"tool_calls": {
		"id",
		"session_id",
		"tool",
		"input",
		"output",
		"content_hash",
		"timestamp",
		"timestamp_unix_nano",
		"event_type",
	},
	"compression_dispositions": {
		"source_id",
		"disposition",
		"passthrough_reason",
	},
}

func init() {
	for _, columns := range [][]schemaColumn{costColumns, failureSignalColumns, runtimeColumns, latencyEvidenceColumns, producerColumns} {
		for _, column := range columns {
			expectedSchema["tool_calls"] = append(expectedSchema["tool_calls"], column.Name)
		}
	}
	for _, column := range compressedColumns {
		expectedSchema["compressed"] = append(expectedSchema["compressed"], column.Name)
	}
}

var readableCoreSchema = map[string][]string{
	"sessions":   {"id", "agent", "started_at", "ended_at", "last_seen_at", "tool_call_count"},
	"tool_calls": {"id", "session_id", "tool", "input", "output", "content_hash", "timestamp", "event_type"},
}

// costSchema is the cost-publication column set added to tool_calls by
// the in-place ALTER TABLE migration. HasCostColumns checks for these
// columns specifically so the doctor can report a missing set as a
// soft warning. The order matches costColumns in db.go so doctor
// output is deterministic.
var costSchema = []string{
	"tokens_in",
	"tokens_out",
	"cost",
	"latency_ms",
	"model",
	"provider",
}

// benchRunsSchema is the expected bench_runs column set per the
// reproducibility contract. HasBenchRunsColumns checks for these
// columns specifically so the doctor can report a partial bench_runs
// schema as a soft warning (forward-fix on next open, not a hard
// error). The order matches benchRunsColumns in db.go so doctor
// output is deterministic.
var benchRunsSchema = []string{
	"id",
	"agent",
	"model",
	"task",
	"score",
	"tokens_in",
	"tokens_out",
	"cost",
	"methodology_version",
	"timestamp",
	"cache_read",
	"cache_write",
	"reasoning",
	"estimated_api_cost",
}

// CheckSchema verifies the database schema matches the core schema
// of: the `sessions` and `tool_calls` tables exist and carry the
// expected columns. Extra columns are ignored (forward-compatible with
// cost-publication fields). It returns nil on a healthy schema, or an
// error naming the first missing table or column. Used by `ktx doctor`
// for the hard schema requirement.
//
// Cost-publication columns are intentionally NOT checked here — see
// HasCostColumns for the soft (warning-level) check that the doctor
// invokes separately.
//
// Implementation notes:
//   - PRAGMA table_info(<table>) is the standard SQLite introspection.
//     It returns one row per column: cid, name, type, notnull, dflt_value, pk.
//   - The PRAGMA itself does not error when the table is absent — it
//     returns zero rows. We rely on that: an empty column set triggers
//     the "missing column" branch which is the right user-facing message.
//   - The columns slice is built in a single Scan loop to keep the
//     query footprint small. A 6-column table is 6 rows; iterating once
//     and comparing is O(n*m) at worst, but n and m are tiny and this
//     runs only on doctor invocation.
func (d *DB) CheckSchema() error {
	return checkRequiredColumns(d.db)
}

func checkRequiredColumns(q queryer) error {
	for table, wantCols := range expectedSchema {
		have, err := tableColumns(q, table)
		if err != nil {
			return fmt.Errorf("inspect table %q: %w", table, err)
		}
		for _, want := range wantCols {
			if _, ok := have[want]; !ok {
				return fmt.Errorf("table %q missing column %q (have %v)", table, want, sortedKeys(have))
			}
		}
	}
	return nil
}

// CheckReadableCoreSchema diagnoses damage independently of whether an older
// supported schema still needs explicit migration.
func (d *DB) CheckReadableCoreSchema() error {
	for table, columns := range readableCoreSchema {
		have, err := tableColumns(d.db, table)
		if err != nil {
			return err
		}
		for _, column := range columns {
			if _, ok := have[column]; !ok {
				return fmt.Errorf("table %q missing column %q (have %v)", table, column, sortedKeys(have))
			}
		}
	}
	return nil
}

// HasCostColumns reports whether the tool_calls table carries every
// cost-publication column. Returns (true, nil, nil) when every costSchema
// column is present, (false, [missing], nil) when one or more are
// absent, and a non-nil error only when the table_info query itself
// fails (e.g. the table is missing — which is a separate error from a
// missing column and belongs in the core hard check).
//
// The boolean drives the doctor's m2_columns check status (ok / warning);
// the missing slice drives the detail string (lists the absent columns
// by name so the user can verify the migration ran, or hand-fix a
// partial set before the next open).
func (d *DB) HasCostColumns() (bool, []string, error) {
	have, err := tableColumns(d.db, "tool_calls")
	if err != nil {
		return false, nil, fmt.Errorf("inspect tool_calls: %w", err)
	}
	var missing []string
	for _, want := range costSchema {
		if _, ok := have[want]; !ok {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return false, missing, nil
	}
	return true, nil, nil
}

// HasBenchRunsTable reports whether the `bench_runs` table exists in the
// schema. Returns (true, nil) when sqlite_master lists a table with that
// name, (false, nil) when absent, and (false, err) when the query itself
// fails (a corrupt schema view or an unreadable database).
//
// Unlike HasCostColumns, this is a table-level probe rather than a
// column-level probe. The bench_runs table is created when the
// database is first migrated to include it; a database that has not
// yet been migrated has no such table. The doctor uses this
// probe to distinguish three states:
//
//   - Table present + all 14 columns present → "ok"
//   - Table present + some columns missing → "warning" (upgrade required)
//   - Table absent entirely → "warning" (unmigrated database; core and cost-publication records
//     still queryable, migration creates the table on a deliberate Open-backed invocation)
//
// The split matters because the three states have different remediation
// messages, but both require a deliberate Open-backed invocation after the
// compatible binary has been installed and verified.
func (d *DB) HasBenchRunsTable() (bool, error) {
	var name string
	err := d.db.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name='bench_runs'`,
	).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect sqlite_master for bench_runs: %w", err)
	}
	return name == "bench_runs", nil
}

// HasRecordedStreamsTable reports whether the recorded_streams table
// exists in the database (the recording contract). Mirrors
// HasBenchRunsTable's pattern: a missing table is NOT an error (it
// signals an unmigrated database that will self-heal on the next Open
// via CREATE TABLE IF NOT EXISTS). The caller (runBenchReplay) maps
// false → ExitNotFound with an 'unmigrated database; run any ktx
// command to apply the migration' message.
func (d *DB) HasRecordedStreamsTable() (bool, error) {
	var name string
	err := d.db.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name='recorded_streams'`,
	).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect sqlite_master for recorded_streams: %w", err)
	}
	return name == "recorded_streams", nil
}

// HasBenchRunsColumns reports whether the bench_runs table carries every
// expected column per the reproducibility contract. Returns
// ([], nil) when every benchRunsSchema column is present, ([missing], nil)
// when one or more are absent, and a non-nil error when the table_info
// query fails (e.g. the table is missing — which is a separate signal
// surfaced by HasBenchRunsTable, not conflated here).
//
// The missing slice drives the doctor detail string: it lists the
// absent columns by name so the user can verify the migration ran, or
// hand-fix a partial set before the next open. An empty slice means
// every expected column is present.
func (d *DB) HasBenchRunsColumns() (missing []string, err error) {
	have, err := tableColumns(d.db, "bench_runs")
	if err != nil {
		return nil, fmt.Errorf("inspect bench_runs: %w", err)
	}
	for _, want := range benchRunsSchema {
		if _, ok := have[want]; !ok {
			missing = append(missing, want)
		}
	}
	return missing, nil
}

// SampleIDs returns up to limit IDs from each table, ordered as the
// rows are stored (insertion order in practice). Used by `ktx doctor`
// to validate that persisted IDs use the 16-character lowercase
// alphabetic. Empty databases return empty slices with a nil error —
// the caller treats "no samples" as a vacuously-true ID format check.
//
// Sample size is bounded so the doctor invocation does not scan a large
// production database end-to-end. A 100-row sample catches corruption
// from a manual edit or schema mismatch quickly; the random case where
// only the 101st row is malformed is exceedingly rare and would surface
// on the next doctor invocation once records accumulate.
func (d *DB) SampleIDs(limit int) (sessions, toolCalls []string, err error) {
	sessions, err = selectIDs(d.db, "sessions", limit)
	if err != nil {
		return nil, nil, fmt.Errorf("sample sessions: %w", err)
	}
	toolCalls, err = selectIDs(d.db, "tool_calls", limit)
	if err != nil {
		return nil, nil, fmt.Errorf("sample tool_calls: %w", err)
	}
	return sessions, toolCalls, nil
}

// selectIDs reads up to limit IDs from table. Used by SampleIDs.
func selectIDs(db *sql.DB, table string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := db.Query("SELECT id FROM "+table+" LIMIT ?", limit)
	if err != nil {
		return nil, fmt.Errorf("select ids: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ids: %w", err)
	}
	return ids, nil
}

// sortedKeys returns the keys of m in deterministic order. Used to
// format a clear "expected X, have Y" error message in CheckSchema.
func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
