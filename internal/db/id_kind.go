package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// IDKind says which kind of record a stored ID names.
type IDKind string

const (
	IDKindUnknown    IDKind = ""
	IDKindToolCall   IDKind = "tool call"
	IDKindSession    IDKind = "session"
	IDKindCompressed IDKind = "compressed output"
)

// FindIDKind reports what id names, or IDKindUnknown when nothing has it.
func (d *DB) FindIDKind(id string) (IDKind, error) {
	var kind IDKind
	err := d.db.QueryRow(`
		SELECT kind FROM (
			SELECT ? AS kind FROM tool_calls WHERE id = ?
			UNION ALL SELECT ? FROM sessions WHERE id = ?
			UNION ALL SELECT ? FROM compressed WHERE id = ?
		) LIMIT 1`, IDKindToolCall, id, IDKindSession, id, IDKindCompressed, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return IDKindUnknown, nil
	}
	if err != nil {
		return IDKindUnknown, fmt.Errorf("db: find what id %q names: %w", id, err)
	}
	return kind, nil
}
