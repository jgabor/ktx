// Read turns for reports that load the stored text of many calls. A query
// handle otherwise keeps shared ownership of the database file until the
// command ends, and every hook waits that long.
//
// Session attribution, dispositions, and the set of artifacts can change
// between turns, so a report that must describe one database state reads all of
// them in a single turn. Recorded calls and artifact text never change, so they
// can be read in later turns.
package db

import (
	"database/sql"
	"errors"
)

const (
	// A text batch ends at whichever limit it reaches first. One larger call
	// forms its own batch.
	textBatchCalls = 128
	textBatchBytes = 4 << 20
)

// textBatchSize returns how many leading calls form the next batch, given the
// stored text size of each.
func textBatchSize[T any](calls []T, textBytes func(T) int64) int {
	size, bytes := 1, textBytes(calls[0])
	for size < min(len(calls), textBatchCalls) {
		bytes += textBytes(calls[size])
		if bytes > textBatchBytes {
			break
		}
		size++
	}
	return size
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
