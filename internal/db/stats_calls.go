package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// statsPageCalls bounds one page of calls; readTurnTime usually ends it sooner.
const statsPageCalls = 1000

// statsStateAttempts bounds how often a report starts over because a call it
// covers was compressed late, while it ran.
const statsStateAttempts = 5

var errStatsStateChanged = errors.New("recorded calls kept changing while they were read; run the command again")

// statsCall is one output-bearing call.
type statsCall struct {
	id  string
	row StatsSummaryRow
}

// statsRange selects calls by timestamp, or every call when it is nil.
type statsRange struct{ from, to int64 }

// statsState marks one database state. Sessions are the only rows that change
// in place, so they are copied. Every other table only grows, and its last row
// tells what existed at that moment.
type statsState struct {
	at                                   time.Time
	attribution                          map[string]string
	lastCall, lastArtifact, lastDecision int64
}

// readStatsCalls returns the output-bearing calls in window. They describe the
// database at the first turn; waiting writers run between the turns.
func (d *DB) readStatsCalls(window *statsRange) ([]statsCall, error) {
	if d == nil {
		return nil, errors.New("database is nil")
	}
	// Late decisions already met, by call. One that is still there after a new
	// start is part of the new state, even if its time lies in the future.
	met := map[string]string{}
	for range statsStateAttempts {
		calls, err := d.readStatsCallsOnce(window, met)
		if !errors.Is(err, errStatsStateChanged) {
			return calls, err
		}
	}
	return nil, errStatsStateChanged
}

func (d *DB) readStatsCallsOnce(window *statsRange, met map[string]string) ([]statsCall, error) {
	var state statsState
	if err := d.readTurn(func(database *sql.DB) (err error) {
		state, err = readStatsState(database)
		return err
	}); err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	cursor := statsCursor{}
	if window != nil {
		cursor.time = window.from
	}
	var calls []statsCall
	for done := false; !done; {
		if err := d.readTurn(func(database *sql.DB) (err error) {
			calls, done, err = readStatsPage(database, state, window, met, &cursor, calls)
			return err
		}); err != nil {
			return nil, fmt.Errorf("calls: %w", err)
		}
	}
	return calls, nil
}

func readStatsState(database *sql.DB) (statsState, error) {
	state, err := readTableEnds(database)
	if err != nil {
		return state, err
	}
	state.attribution = map[string]string{}
	rows, err := database.Query(`SELECT id, agent_attribution_authority FROM sessions`)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, authority string
		if err := rows.Scan(&id, &authority); err != nil {
			return state, err
		}
		state.attribution[id] = authority
	}
	return state, rows.Err()
}

// readTableEnds reads the last row of each table that only grows.
func readTableEnds(database *sql.DB) (statsState, error) {
	state := statsState{at: time.Now()}
	err := database.QueryRow(`SELECT
		(SELECT COALESCE(MAX(rowid), 0) FROM tool_calls),
		(SELECT COALESCE(MAX(rowid), 0) FROM compressed),
		(SELECT COALESCE(MAX(rowid), 0) FROM compression_dispositions)`).
		Scan(&state.lastCall, &state.lastArtifact, &state.lastDecision)
	return state, err
}

// statsCursor is the last call read, in timestamp order for a window and in
// recorded order otherwise.
type statsCursor struct{ time, row int64 }

// readStatsPage appends calls after cursor until the page or the turn is over.
// It reports done once no call is left.
func readStatsPage(database *sql.DB, state statsState, window *statsRange, met map[string]string, cursor *statsCursor, calls []statsCall) ([]statsCall, bool, error) {
	where, order := `tc.rowid > ?`, `tc.rowid`
	args := []any{state.lastDecision, state.lastArtifact, state.lastCall, cursor.row}
	if window != nil {
		where = `tc.timestamp_unix_nano BETWEEN ? AND ? AND (tc.timestamp_unix_nano > ? OR tc.rowid > ?)`
		order = `tc.timestamp_unix_nano, tc.rowid`
		args = append(args[:3], cursor.time, window.to, cursor.time, cursor.row)
	}
	rows, err := database.Query(`
		SELECT tc.rowid, COALESCE(tc.timestamp_unix_nano, 0), tc.id, COALESCE(tc.session_id, ''),
		       COALESCE(tc.tool, ''), COALESCE(tc.input, ''), COALESCE(tc.timestamp, ''),
		       CASE WHEN typeof(tc.is_error) = 'integer' AND tc.is_error IN (0, 1) THEN tc.is_error END,
		       tc.latency_ms, tc.latency_state, tc.latency_authority, ktx_text_length(tc.output),
		       COALESCE(cd.profile, ''), COALESCE(cd.route, ''),
		       COALESCE(cd.disposition, '`+CompressionDispositionUnobserved+`'),
		       COALESCE(cd.passthrough_reason, '') = 'runtime_replaced',
		       COALESCE(cd.artifact_id, '') <> COALESCE(c.id, ''), COALESCE(cd.observed_at, ''),
		       c.id IS NOT NULL, ktx_text_length(c.output)
		FROM tool_calls tc
		LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id AND cd.rowid <= ?
		LEFT JOIN compressed c ON c.id = (
			SELECT first.id FROM compressed first
			WHERE first.source_id = tc.id AND first.rowid <= ?
			ORDER BY COALESCE(first.timestamp_unix_nano, ktx_unix_nano(first.timestamp)) ASC, first.id ASC
			LIMIT 1
		)
		WHERE tc.rowid <= ? AND `+where+`
		ORDER BY `+order+` LIMIT `+fmt.Sprint(statsPageCalls), args...)
	if err != nil {
		return calls, false, err
	}
	defer rows.Close()
	turn := startReadTurn()
	for read := 1; rows.Next(); read++ {
		var call statsCall
		var sessionID string
		var otherArtifact bool
		var observedAt string
		var rawChars, deliveredChars, latency, isError sql.NullInt64
		row := &call.row
		if err := rows.Scan(&cursor.row, &cursor.time, &call.id, &sessionID,
			&row.Tool, &row.Input, &row.Timestamp, &isError,
			&latency, &row.LatencyState, &row.LatencyAuthority, &rawChars,
			&row.Profile, &row.Route, &row.Disposition, &row.ReplacedByRuntime,
			&otherArtifact, &observedAt, &row.HasCompressedArtifact, &deliveredChars); err != nil {
			return calls, false, err
		}
		// A decision changes once at most, when its call is compressed late.
		// What it said before is gone, so the report needs a new start.
		if row.Disposition == CompressionDispositionArtifactPersisted && met[call.id] != observedAt {
			observed, err := time.Parse(time.RFC3339Nano, observedAt)
			if otherArtifact || err == nil && observed.After(state.at) {
				met[call.id] = observedAt
				return calls, false, errStatsStateChanged
			}
		}
		if rawChars.Valid {
			row.AgentAttributionAuthority = AgentAttributionUnknown
			if authority, ok := state.attribution[sessionID]; ok {
				row.AgentAttributionAuthority = authority
			}
			row.RawChars, row.DeliveredChars = int(rawChars.Int64), int(rawChars.Int64)
			if deliveredChars.Valid {
				row.DeliveredChars = int(deliveredChars.Int64)
			}
			if isError.Valid {
				failed := isError.Int64 == 1
				row.IsError = &failed
			}
			if latency.Valid {
				row.LatencyMs = &latency.Int64
			}
			calls = append(calls, call)
		}
		if read == statsPageCalls || turn.over() {
			return calls, false, nil
		}
	}
	return calls, true, rows.Err()
}
