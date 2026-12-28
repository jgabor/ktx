// Residual-waste discovery: raw rows for the stats command.
//
// Calls without a compressed row surface with delivered bytes equal to raw
// bytes. When multiple compressed rows exist for the same source,
// the first by timestamp and ID is authoritative. The binary name is
// extracted in the CLI layer (reusing router.BinaryFromInput) so
// the extraction logic stays in one place.
package db

import (
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/jgabor/ktx/internal/telemetry"
)

// StatsRow is one tool_call row from the stats query. The
// CLI layer groups these by (Tool, extracted binary name) to
// produce the final ranked output.
type StatsRow struct {
	Tool           string
	Input          string
	RawBytes       int
	DeliveredBytes int
}

// StatsRows returns one row per tool_call with the raw output
// length and the delivered (compressed) output length. When no
// compressed row exists, delivered equals raw. When multiple
// compressed rows exist for the same source, the first by timestamp
// and ID is authoritative. Calls whose output the runtime replaced are left
// out because their delivered size is unknown.
func (d *DB) StatsRows() ([]StatsRow, error) {
	var result []StatsRow
	if err := d.readStatsCalls(`TRUE`, nil, func(call statsCall) {
		if row := call.row; !row.ReplacedByRuntime {
			result = append(result, StatsRow{Tool: row.Tool, Input: row.Input, RawBytes: row.RawChars, DeliveredBytes: row.DeliveredChars})
		}
	}); err != nil {
		return nil, fmt.Errorf("db: stats: %w", err)
	}
	return result, nil
}

// StatsSummaryRow is one source call in a bounded stats summary. SQLite LENGTH
// counts characters rather than UTF-8 bytes, matching the existing stats token
// estimate. HasCompressedArtifact reports retained-artifact coverage even when
// the selected artifact output is NULL. ReplacedByRuntime marks a call whose
// output the runtime replaced; its DeliveredChars is not what the model saw.
type StatsSummaryRow struct {
	Tool                      string
	Input                     string
	Timestamp                 string
	Profile                   string
	Route                     string
	Disposition               string
	IsError                   *bool
	RawChars                  int
	DeliveredChars            int
	HasCompressedArtifact     bool
	ReplacedByRuntime         bool
	LatencyMs                 *int64
	LatencyState              string
	LatencyAuthority          string
	AgentAttributionAuthority string
}

// StatsSummaryCacheRow is one accepted runtime model-step observation in a
// bounded stats summary. Numeric fields preserve their measured, unknown, or
// malformed state so callers cannot mistake a partial sum for a complete one.
type StatsSummaryCacheRow struct {
	UncachedInput IntegerMeasurement
	CacheRead     IntegerMeasurement
	CacheWrite    IntegerMeasurement
}

// StatsSummaryRows returns source calls with non-NULL output and an RFC3339
// timestamp in the inclusive [from, to] interval. Each source contributes at
// most one artifact: earliest compressed timestamp, then smallest ID. A missing
// artifact (or an anomalous artifact with NULL output) delivers the raw output.
func (d *DB) StatsSummaryRows(from, to time.Time) ([]StatsSummaryRow, error) {
	var calls []statsCall
	if err := d.readStatsCalls(`tc.timestamp_unix_nano BETWEEN ? AND ?`, []any{from.UTC().UnixNano(), to.UTC().UnixNano()}, func(call statsCall) {
		calls = append(calls, call)
	}); err != nil {
		return nil, fmt.Errorf("db: stats summary: %w", err)
	}
	sort.Slice(calls, func(i, j int) bool { return calls[i].id < calls[j].id })
	rows := make([]StatsSummaryRow, len(calls))
	for i, call := range calls {
		rows[i] = call.row
	}
	return rows, nil
}

// StatsSummaryCacheRows returns accepted runtime model-step observations from
// current trusted collection sources whose capture timestamp is in the inclusive
// [from, to] interval, whose runtime matches, and whose runtime version
// supported accepts as following the requested accounting contract.
func (d *DB) StatsSummaryCacheRows(from, to time.Time, runtime string, supported func(version string) bool) ([]StatsSummaryCacheRow, error) {
	if d == nil {
		return nil, fmt.Errorf("db: stats summary cache: database is nil")
	}
	var result []StatsSummaryCacheRow
	err := d.readTurn(func(database *sql.DB) (err error) {
		result, err = statsSummaryCacheRows(database, from.UTC(), to.UTC(), runtime, supported)
		return err
	})
	return result, err
}

func statsSummaryCacheRows(database *sql.DB, from, to time.Time, runtime string, supported func(version string) bool) ([]StatsSummaryCacheRow, error) {
	rows, err := database.Query(`SELECT runtime_version, tokens_input, cache_read, cache_write,
			tokens_input_state, cache_read_state, cache_write_state
		FROM session_telemetry
		WHERE captured_at_unix_nano BETWEEN ? AND ?
			AND runtime = ?
			AND source IN (?, ?)`, from.UnixNano(), to.UnixNano(), runtime, telemetry.SourceEventHook, telemetry.SourceWrapperStream)
	if err != nil {
		return nil, fmt.Errorf("db: stats summary cache query: %w", err)
	}
	defer rows.Close()

	result := make([]StatsSummaryCacheRow, 0)
	for rows.Next() {
		var version, inputState, cacheReadState, cacheWriteState string
		var input, cacheRead, cacheWrite sql.NullInt64
		if err := rows.Scan(
			&version,
			&input, &cacheRead, &cacheWrite,
			&inputState, &cacheReadState, &cacheWriteState,
		); err != nil {
			return nil, fmt.Errorf("db: stats summary cache scan: %w", err)
		}
		if !supported(version) {
			continue
		}
		row := StatsSummaryCacheRow{
			UncachedInput: databaseIntegerMeasurement(inputState, input),
			CacheRead:     databaseIntegerMeasurement(cacheReadState, cacheRead),
			CacheWrite:    databaseIntegerMeasurement(cacheWriteState, cacheWrite),
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: stats summary cache iterate: %w", err)
	}
	return result, nil
}
