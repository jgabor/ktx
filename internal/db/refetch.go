// Bounded reads for `ktx stats refetch`, which compares the stored text of many
// calls. Output lengths come from the record header, so no output is loaded
// before it is needed, and every read runs in a short turn that lets waiting
// writers in afterwards.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	refetchPageSize = 1000
	// A text batch ends at whichever limit it reaches first. One larger call
	// forms its own batch.
	refetchBatchCalls = 128
	refetchBatchBytes = 4 << 20
)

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
// SQLite LENGTH, like every other stats view.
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
	var calls []RefetchCall
	after, afterRow := from.UTC().UnixNano(), int64(-1)
	for {
		rowsRead := 0
		err := d.readTurn(func(database *sql.DB) error {
			rows, err := database.Query(`
				SELECT tc.rowid, tc.timestamp_unix_nano, tc.id, tc.session_id, octet_length(tc.output),
				       COALESCE(cd.passthrough_reason, '') = 'runtime_replaced',
				       COALESCE(c.id, ''), octet_length(c.output)
				FROM tool_calls tc
				LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id
				LEFT JOIN compressed c ON c.id = (
					SELECT first.id FROM compressed first
					WHERE first.source_id = tc.id
					ORDER BY COALESCE(first.timestamp_unix_nano, ktx_unix_nano(first.timestamp)) ASC, first.id ASC
					LIMIT 1
				)
				WHERE tc.timestamp_unix_nano BETWEEN ? AND ?
				  AND (tc.timestamp_unix_nano > ? OR tc.rowid > ?)
				ORDER BY tc.timestamp_unix_nano, tc.rowid
				LIMIT ?`, after, to.UTC().UnixNano(), after, afterRow, refetchPageSize)
			if err != nil {
				return fmt.Errorf("db: stats refetch call query: %w", err)
			}
			defer rows.Close()
			for rows.Next() {
				var call RefetchCall
				var outputBytes, deliveredBytes sql.NullInt64
				if err := rows.Scan(&afterRow, &after, &call.ID, &call.SessionID, &outputBytes,
					&call.ReplacedByRuntime, &call.ArtifactID, &deliveredBytes); err != nil {
					return fmt.Errorf("db: stats refetch call scan: %w", err)
				}
				rowsRead++
				if !outputBytes.Valid {
					continue
				}
				call.outputBytes = outputBytes.Int64
				call.deliveredBytes, call.artifactOutput = deliveredBytes.Int64, deliveredBytes.Valid
				calls = append(calls, call)
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
		if rowsRead < refetchPageSize {
			return calls, nil
		}
	}
}

// RefetchTexts loads the text of each call and passes it to visit in the given
// order. visit runs between reads, so slow work there delays no writer.
func (d *DB) RefetchTexts(calls []RefetchCall, visit func(RefetchCall, RefetchText)) error {
	if d == nil {
		return errors.New("db: stats refetch: database is nil")
	}
	for len(calls) > 0 {
		size := refetchBatchSize(calls)
		batch := calls[:size]
		calls = calls[size:]
		texts := make(map[string]RefetchText, size)
		if err := d.readTurn(func(database *sql.DB) error {
			return refetchBatchTexts(database, batch, texts)
		}); err != nil {
			return err
		}
		for _, call := range batch {
			text, ok := texts[call.ID]
			if !ok {
				return fmt.Errorf("db: stats refetch: stored text of call %q is missing", call.ID)
			}
			delete(texts, call.ID)
			visit(call, text)
		}
	}
	return nil
}

func refetchBatchSize(calls []RefetchCall) int {
	size, bytes := 1, calls[0].textBytes()
	for size < min(len(calls), refetchBatchCalls) {
		bytes += calls[size].textBytes()
		if bytes > refetchBatchBytes {
			break
		}
		size++
	}
	return size
}

func refetchBatchTexts(database *sql.DB, batch []RefetchCall, texts map[string]RefetchText) error {
	var compressed, plain []any
	for _, call := range batch {
		if call.artifactOutput {
			compressed = append(compressed, call.ArtifactID)
		} else {
			plain = append(plain, call.ID)
		}
	}
	if err := scanRefetchTexts(database, texts, compressed, `
		SELECT tc.id, COALESCE(tc.tool, ''), COALESCE(tc.input, ''), COALESCE(cd.profile, ''),
		       tc.output, c.output, LENGTH(tc.output), LENGTH(c.output)
		FROM compressed c
		JOIN tool_calls tc ON tc.id = c.source_id
		LEFT JOIN compression_dispositions cd ON cd.source_id = tc.id
		WHERE c.id IN (%s)`); err != nil {
		return err
	}
	return scanRefetchTexts(database, texts, plain, `
		SELECT id, '', '', '', '', output, 0, 0 FROM tool_calls WHERE id IN (%s)`)
}

func scanRefetchTexts(database *sql.DB, texts map[string]RefetchText, ids []any, query string) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := database.Query(fmt.Sprintf(query, strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")), ids...)
	if err != nil {
		return fmt.Errorf("db: stats refetch text query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var text RefetchText
		if err := rows.Scan(&id, &text.Tool, &text.Input, &text.Profile, &text.Original, &text.Delivered, &text.RawChars, &text.DeliveredChars); err != nil {
			return fmt.Errorf("db: stats refetch text scan: %w", err)
		}
		texts[id] = text
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("db: stats refetch text iterate: %w", err)
	}
	return nil
}

// readTurn runs fn and then gives up shared ownership of the database file, so
// a waiting writer goes before the next turn. Each later turn reopens the file
// with the full schema check. The handle has no connection between turns, so
// only turn-based reads may follow the first one. A database without a file has
// no other users and stays open.
func (d *DB) readTurn(fn func(*sql.DB) error) error {
	if d.queryPath == "" {
		if d.db == nil {
			return errors.New("db: read turn: database is nil")
		}
		return fn(d.db)
	}
	if d.db == nil {
		reopened, err := OpenQuery(d.queryPath)
		if err != nil {
			return err
		}
		d.db, d.lease = reopened.db, reopened.lease
	}
	err := fn(d.db)
	closeErr := d.Close()
	d.db, d.lease = nil, nil
	return errors.Join(err, closeErr)
}
