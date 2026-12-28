// Bounded reads for `ktx stats refetch`, which compares the stored text of many
// calls. Output lengths come from the record header, so no output is loaded
// before it is needed, and every read runs in a short turn that lets waiting
// writers in afterwards.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const refetchPageSize = 1000

// RefetchCall describes one output-bearing call without its text.
type RefetchCall struct {
	ID        string
	SessionID string
	// ArtifactID names the first compressed artifact by timestamp, then ID. It
	// is empty when the call has none.
	ArtifactID string
	// ReplacedByRuntime marks a call whose delivered output is unknown.
	ReplacedByRuntime bool

	outputBytes    int64
	deliveredBytes int64
	artifactOutput bool
}

// Compressed reports whether the agent received an artifact instead of the
// original output.
func (c RefetchCall) Compressed() bool { return c.artifactOutput && !c.ReplacedByRuntime }

// textBytes is how much text RefetchTexts loads for the call.
func (c RefetchCall) textBytes() int64 {
	if c.artifactOutput {
		return c.outputBytes + c.deliveredBytes
	}
	return c.outputBytes
}

// RefetchText is the stored text of one call. The labels, Original, and the
// character counts are set only for a compressed call. Character counts use
// ktx_text_length, like every other stats view.
type RefetchText struct {
	Tool           string
	Input          string
	Profile        string
	Original       string
	Delivered      string
	RawChars       int
	DeliveredChars int
}

// RefetchCalls returns the calls with non-NULL output and an RFC3339 timestamp
// in the inclusive [from, to] interval, in recorded order.
func (d *DB) RefetchCalls(from, to time.Time) ([]RefetchCall, error) {
	if d == nil {
		return nil, errors.New("db: stats refetch: database is nil")
	}
	for range statsStateAttempts {
		calls, err := d.refetchCallsOnce(from, to)
		if err == nil {
			return calls, nil
		}
		if !errors.Is(err, errStatsStateChanged) {
			return nil, fmt.Errorf("db: stats refetch calls: %w", err)
		}
	}
	return nil, fmt.Errorf("db: stats refetch calls: %w", errStatsStateChanged)
}

func (d *DB) refetchCallsOnce(from, to time.Time) ([]RefetchCall, error) {
	var state statsState
	if err := d.readTurn(func(database *sql.DB) (err error) {
		state, err = readTableEnds(database)
		return err
	}); err != nil {
		return nil, err
	}
	var calls []RefetchCall
	after, afterRow := from.UTC().UnixNano(), int64(-1)
	for done := false; !done; {
		rowsRead := 0
		err := d.readTurn(func(database *sql.DB) error {
			rows, err := database.Query(`
				SELECT tc.rowid, tc.timestamp_unix_nano, tc.id, tc.session_id, octet_length(tc.output),
				       COALESCE(cd.passthrough_reason, '') = 'runtime_replaced',
				       COALESCE(c.id, ''), octet_length(c.output),
				       COALESCE(cd.disposition, '') = 'artifact_persisted' AND c.id IS NULL
				FROM tool_calls tc
				LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id AND cd.rowid <= ?
				LEFT JOIN compressed c ON c.id = (
					SELECT first.id FROM compressed first
					WHERE first.source_id = tc.id AND first.rowid <= ?
					ORDER BY COALESCE(first.timestamp_unix_nano, ktx_unix_nano(first.timestamp)) ASC, first.id ASC
					LIMIT 1
				)
				WHERE tc.rowid <= ? AND tc.timestamp_unix_nano BETWEEN ? AND ?
				  AND (tc.timestamp_unix_nano > ? OR tc.rowid > ?)
				ORDER BY tc.timestamp_unix_nano, tc.rowid
				LIMIT ?`, state.lastDecision, state.lastArtifact, state.lastCall, after, to.UTC().UnixNano(), after, afterRow, refetchPageSize)
			if err != nil {
				return err
			}
			defer rows.Close()
			turn := startReadTurn()
			for rows.Next() {
				var call RefetchCall
				var outputBytes, deliveredBytes sql.NullInt64
				var compressedLate bool
				if err := rows.Scan(&afterRow, &after, &call.ID, &call.SessionID, &outputBytes,
					&call.ReplacedByRuntime, &call.ArtifactID, &deliveredBytes, &compressedLate); err != nil {
					return err
				}
				if compressedLate {
					return errStatsStateChanged
				}
				rowsRead++
				if outputBytes.Valid {
					call.outputBytes = outputBytes.Int64
					call.deliveredBytes, call.artifactOutput = deliveredBytes.Int64, deliveredBytes.Valid
					calls = append(calls, call)
				}
				if turn.over() {
					return nil
				}
			}
			done = rowsRead < refetchPageSize
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	return calls, nil
}

// RefetchTexts loads the text of each call and passes it to visit in the given
// order. visit runs between reads, so slow work there delays no writer.
func (d *DB) RefetchTexts(calls []RefetchCall, visit func(RefetchCall, RefetchText)) error {
	if d == nil {
		return errors.New("db: stats refetch: database is nil")
	}
	for len(calls) > 0 {
		batch := calls[:textBatchSize(calls, RefetchCall.textBytes)]
		var texts []RefetchText
		if err := d.readTurn(func(database *sql.DB) (err error) {
			texts, err = refetchTurnTexts(database, batch)
			return err
		}); err != nil {
			return fmt.Errorf("db: stats refetch text: %w", err)
		}
		for i, text := range texts {
			visit(calls[i], text)
		}
		calls = calls[len(texts):]
	}
	return nil
}

// refetchTurnTexts loads calls in order until the turn is over, and at least one.
func refetchTurnTexts(database *sql.DB, calls []RefetchCall) ([]RefetchText, error) {
	compressed, err := database.Prepare(`
		SELECT COALESCE(tc.tool, ''), COALESCE(tc.input, ''), COALESCE(cd.profile, ''),
		       tc.output, c.output, ktx_text_length(tc.output), ktx_text_length(c.output)
		FROM compressed c
		JOIN tool_calls tc ON tc.id = c.source_id
		LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id
		WHERE c.id = ?`)
	if err != nil {
		return nil, err
	}
	defer compressed.Close()
	plain, err := database.Prepare(`SELECT '', '', '', '', output, 0, 0 FROM tool_calls WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer plain.Close()

	turn := startReadTurn()
	texts := make([]RefetchText, 0, len(calls))
	for _, call := range calls {
		statement, id := plain, call.ID
		if call.artifactOutput {
			statement, id = compressed, call.ArtifactID
		}
		var text RefetchText
		if err := statement.QueryRow(id).Scan(&text.Tool, &text.Input, &text.Profile, &text.Original, &text.Delivered, &text.RawChars, &text.DeliveredChars); err != nil {
			return nil, fmt.Errorf("call %q: %w", call.ID, err)
		}
		texts = append(texts, text)
		if turn.over() {
			break
		}
	}
	return texts, nil
}
