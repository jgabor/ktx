// Read turns for reports that load the stored text of many calls. A query
// handle otherwise keeps shared ownership of the database file until the
// command ends, and every hook waits that long.
//
// Recorded calls and artifacts are never changed or deleted. A report that must
// describe one database state therefore notes the last row of each of those
// tables in its first turn, reads no further in later ones, and copies the
// session rows it needs at once, because those do change. A compression
// decision can change once; a report that meets a late change starts over.
package db

import (
	"database/sql"
	"errors"
	"time"
)

const (
	// A text batch ends at whichever limit it reaches first. One larger call
	// forms its own batch.
	textBatchCalls = 128
	textBatchBytes = 4 << 20
	// A started report waits this long for its next turn before it fails.
	readTurnWait  = 30 * time.Second
	readTurnPause = 25 * time.Millisecond
)

// A turn also ends after this time, checked after every row, so that a slow disk
// makes the report longer and not the wait of a hook. Tests change it.
var readTurnTime = 25 * time.Millisecond

type readTurnClock struct{ started time.Time }

func startReadTurn() readTurnClock { return readTurnClock{time.Now()} }

func (c readTurnClock) over() bool { return time.Since(c.started) >= readTurnTime }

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

// readTurn runs fn and then gives up shared ownership of the database file. It
// leaves the file free for as long as the turn held it, or several waiting
// writers would each have to wait for a turn of their own. Work the report does
// between turns counts toward that time. Each later turn reopens the file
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
		time.Sleep(time.Until(d.nextTurn))
		started := time.Now()
		reopened, err := OpenQuery(d.queryPath)
		for IsDatabaseUnavailable(err) && time.Since(started) < readTurnWait {
			// OpenQuery usually waits itself, but SQLite can also refuse at once.
			time.Sleep(readTurnPause)
			reopened, err = OpenQuery(d.queryPath)
		}
		if err != nil {
			return err
		}
		d.db, d.lease = reopened.db, reopened.lease
	}
	held := time.Now()
	err := fn(d.db)
	closeErr := d.Close()
	d.db, d.lease = nil, nil
	released := time.Now()
	d.nextTurn = released.Add(released.Sub(held))
	if d.turnEnded != nil {
		d.turnEnded()
	}
	return errors.Join(err, closeErr)
}
