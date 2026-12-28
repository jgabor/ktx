package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// statsCall is one output-bearing call. The state turn fills everything that
// can change after the call was recorded, and the size of its text. A text turn
// fills the rest.
type statsCall struct {
	id             string
	artifactID     string
	artifactOutput bool
	textBytes      int64
	row            StatsSummaryRow
}

// readStatsCalls passes each output-bearing call that matches where to visit.
// The first turn fixes the calls, their artifacts, dispositions, and
// attribution, so the result describes one database state. Later turns load only
// recorded text, which never changes, and waiting writers run in between.
func (d *DB) readStatsCalls(where string, args []any, visit func(statsCall)) error {
	if d == nil {
		return errors.New("database is nil")
	}
	var calls []statsCall
	if err := d.readTurn(func(database *sql.DB) (err error) {
		calls, err = statsCallState(database, where, args)
		return err
	}); err != nil {
		return err
	}
	for len(calls) > 0 {
		size := textBatchSize(calls, func(call statsCall) int64 { return call.textBytes })
		batch := calls[:size]
		calls = calls[size:]
		if err := d.readTurn(func(database *sql.DB) error { return statsCallText(database, batch) }); err != nil {
			return err
		}
		for _, call := range batch {
			visit(call)
		}
	}
	return nil
}

// statsCallState loads no output text: octet_length takes the size from the
// record header.
func statsCallState(database *sql.DB, where string, args []any) ([]statsCall, error) {
	rows, err := database.Query(`
		SELECT tc.id, octet_length(tc.output),
		       COALESCE(s.agent_attribution_authority, 'unknown'),
		       COALESCE(cd.profile, ''), COALESCE(cd.route, ''),
		       COALESCE(cd.disposition, '`+CompressionDispositionUnobserved+`'),
		       COALESCE(cd.passthrough_reason, '') = 'runtime_replaced',
		       COALESCE(c.id, ''), octet_length(c.output)
		FROM tool_calls tc
		LEFT JOIN sessions s ON s.id = tc.session_id
		LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id
		LEFT JOIN compressed c ON c.id = (
			SELECT first.id FROM compressed first
			WHERE first.source_id = tc.id
			ORDER BY COALESCE(first.timestamp_unix_nano, ktx_unix_nano(first.timestamp)) ASC, first.id ASC
			LIMIT 1
		)
		WHERE octet_length(tc.output) IS NOT NULL AND `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("call state query: %w", err)
	}
	defer rows.Close()
	var calls []statsCall
	for rows.Next() {
		var call statsCall
		var artifactBytes sql.NullInt64
		if err := rows.Scan(&call.id, &call.textBytes, &call.row.AgentAttributionAuthority,
			&call.row.Profile, &call.row.Route, &call.row.Disposition, &call.row.ReplacedByRuntime,
			&call.artifactID, &artifactBytes); err != nil {
			return nil, fmt.Errorf("call state scan: %w", err)
		}
		call.row.HasCompressedArtifact = call.artifactID != ""
		call.artifactOutput = artifactBytes.Valid
		call.textBytes += artifactBytes.Int64
		calls = append(calls, call)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("call state iterate: %w", err)
	}
	return calls, nil
}

// statsCallText fills in the recorded fields and character counts of a batch.
func statsCallText(database *sql.DB, batch []statsCall) error {
	byID := make(map[string]*statsCall, len(batch))
	byArtifact := make(map[string]*statsCall, len(batch))
	var callIDs, artifactIDs []any
	for i := range batch {
		call := &batch[i]
		byID[call.id] = call
		callIDs = append(callIDs, call.id)
		if call.artifactOutput {
			byArtifact[call.artifactID] = call
			artifactIDs = append(artifactIDs, call.artifactID)
		}
	}

	if err := scanStatsCallText(database, `
		SELECT id, COALESCE(tool, ''), COALESCE(input, ''), COALESCE(timestamp, ''),
		       CASE WHEN typeof(is_error) = 'integer' AND is_error IN (0, 1) THEN is_error END,
		       latency_ms, latency_state, latency_authority, LENGTH(output)
		FROM tool_calls WHERE id IN (%s)`, callIDs, func(rows *sql.Rows) error {
		var id string
		var recorded StatsSummaryRow
		var isError, latency sql.NullInt64
		if err := rows.Scan(&id, &recorded.Tool, &recorded.Input, &recorded.Timestamp, &isError, &latency,
			&recorded.LatencyState, &recorded.LatencyAuthority, &recorded.RawChars); err != nil {
			return err
		}
		row := &byID[id].row
		row.Tool, row.Input, row.Timestamp = recorded.Tool, recorded.Input, recorded.Timestamp
		row.LatencyState, row.LatencyAuthority = recorded.LatencyState, recorded.LatencyAuthority
		row.RawChars, row.DeliveredChars = recorded.RawChars, recorded.RawChars
		if isError.Valid {
			failed := isError.Int64 == 1
			row.IsError = &failed
		}
		if latency.Valid {
			row.LatencyMs = &latency.Int64
		}
		return nil
	}); err != nil {
		return fmt.Errorf("call text: %w", err)
	}
	if err := scanStatsCallText(database, `SELECT id, LENGTH(output) FROM compressed WHERE id IN (%s)`, artifactIDs, func(rows *sql.Rows) error {
		var id string
		var chars int
		if err := rows.Scan(&id, &chars); err != nil {
			return err
		}
		byArtifact[id].row.DeliveredChars = chars
		return nil
	}); err != nil {
		return fmt.Errorf("artifact text: %w", err)
	}
	return nil
}

// scanStatsCallText runs scan for each row and fails when a recorded row is
// gone, because a partial total would look complete.
func scanStatsCallText(database *sql.DB, query string, ids []any, scan func(*sql.Rows) error) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := database.Query(fmt.Sprintf(query, strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")), ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
		found++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found != len(ids) {
		return fmt.Errorf("found %d of %d recorded rows", found, len(ids))
	}
	return nil
}
