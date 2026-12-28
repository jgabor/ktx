package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// A copy turn ends at whichever limit it reaches first. One larger row ends
	// its own turn.
	copyTurnRows  = 1000
	copyTurnBytes = 4 << 20
	// Skipping over text without loading it is several times faster.
	copyTurnSkippedBytes = 32 << 20
)

// evidenceTables maps each append-only table to its text columns. ktx never
// updates or deletes their rows, so rowid order is recording order.
var evidenceTables = map[string][]string{
	"tool_calls":       {"input", "output"},
	"compressed":       {"output"},
	"recorded_streams": {"stream_text"},
}

// TextFreeCopy selects what CopyWithoutText reads.
type TextFreeCopy struct {
	// Tables selects the append-only tables to copy besides sessions.
	Tables []CopiedTable
	// State, if set, runs in the turn that fixes the copied database state.
	State func(*sql.DB) error
	// Text, if set, receives the stored hash and the evidence text of every
	// copied row, outside any read turn. The text column is the table's last.
	Text func(table string, storedHash sql.NullString, text []byte)
}

// CopiedTable names an append-only table and the columns to copy, or all of them
// when Columns is empty.
type CopiedTable struct {
	Name    string
	Columns []string
}

// CopyWithoutText copies sessions and the selected tables into memory, with
// every text column replaced by its size in bytes: output becomes output_bytes.
// Reports can then aggregate as long as they need without keeping hooks waiting.
//
// The copy holds one database state. The first turn copies sessions, whose rows
// change, and notes where the append-only tables end. Later turns read exactly
// the rows up to there, and waiting writers run in between.
func (d *DB) CopyWithoutText(selection TextFreeCopy) (_ *DB, err error) {
	if d == nil {
		return nil, errors.New("db: copy: database is nil")
	}
	memory, err := sql.Open(sqliteDriver, ":memory:")
	if err != nil {
		return nil, fmt.Errorf("db: copy: %w", err)
	}
	// Each connection to :memory: is a database of its own.
	memory.SetMaxOpenConns(1)
	defer func() {
		if err != nil {
			_ = memory.Close()
		}
	}()

	tables := make([]evidenceCopy, len(selection.Tables))
	var sessionColumns []string
	var sessions [][]any
	if err := d.readTurn(func(source *sql.DB) error {
		if selection.State != nil {
			if err := selection.State(source); err != nil {
				return err
			}
		}
		if sessionColumns, err = copyColumns(source, "sessions"); err != nil {
			return err
		}
		if sessions, err = copyRows(source, len(sessionColumns), nil,
			"SELECT "+strings.Join(sessionColumns, ", ")+" FROM sessions ORDER BY rowid"); err != nil {
			return err
		}
		for i, table := range selection.Tables {
			if tables[i], err = newEvidenceCopy(source, table, selection.Text != nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("db: copy state: %w", err)
	}
	if err := insertCopy(memory, "sessions", sessionColumns, sessions); err != nil {
		return nil, err
	}
	for _, table := range tables {
		if err := d.copyEvidence(memory, table, selection.Text); err != nil {
			return nil, err
		}
	}
	for _, table := range append([]CopiedTable{{Name: "sessions"}}, selection.Tables...) {
		if len(table.Columns) > 0 && !slices.Contains(table.Columns, "id") {
			continue
		}
		if _, err := memory.Exec("CREATE UNIQUE INDEX " + table.Name + "_copy_id ON " + table.Name + "(id)"); err != nil {
			return nil, fmt.Errorf("db: copy: %w", err)
		}
	}
	if _, err := memory.Exec(`PRAGMA query_only = ON`); err != nil {
		return nil, fmt.Errorf("db: copy: %w", err)
	}
	return &DB{db: memory}, nil
}

// evidenceCopy describes one append-only table as the first turn saw it.
type evidenceCopy struct {
	table    string
	columns  []string // names in the copy
	query    string   // selects the columns, then the size, rowid, hash, and text
	lastRow  int64
	turnSize int64 // text bytes after which a turn ends
	rowCount int
}

// The values that follow the copied columns in each selected row.
const (
	copySize = iota
	copyRowID
	copyHash
	copyText
	copyExtras
)

func newEvidenceCopy(source *sql.DB, selected CopiedTable, withText bool) (evidenceCopy, error) {
	table := selected.Name
	result := evidenceCopy{table: table, turnSize: copyTurnSkippedBytes}
	text, ok := evidenceTables[table]
	if !ok {
		return result, fmt.Errorf("%s is not an append-only evidence table", table)
	}
	stored, err := copyColumns(source, table)
	if err != nil {
		return result, err
	}
	var values, sizes []string
	for _, column := range stored {
		value, name := column, column
		if slices.Contains(text, column) {
			value, name = "octet_length("+column+")", column+"_bytes"
			sizes = append(sizes, "COALESCE("+value+", 0)")
		}
		if len(selected.Columns) == 0 || slices.Contains(selected.Columns, column) {
			values, result.columns = append(values, value), append(result.columns, name)
		}
	}
	extras := []string{strings.Join(sizes, " + "), "rowid", "CAST(content_hash AS TEXT)", "NULL"}
	if withText {
		result.turnSize = copyTurnBytes
		extras[copyText] = "CAST(" + text[len(text)-1] + " AS BLOB)"
	}
	result.query = "SELECT " + strings.Join(append(values, extras...), ", ") + " FROM " + table +
		" WHERE rowid > ? AND rowid <= ? ORDER BY rowid LIMIT ?"
	err = source.QueryRow("SELECT COALESCE(MAX(rowid), 0), COUNT(*) FROM "+table).Scan(&result.lastRow, &result.rowCount)
	return result, err
}

func (d *DB) copyEvidence(memory *sql.DB, table evidenceCopy, visit func(string, sql.NullString, []byte)) error {
	width := len(table.columns)
	if err := insertCopy(memory, table.table, table.columns, nil); err != nil {
		return err
	}
	copied, after := 0, int64(0)
	for copied < table.rowCount {
		var rows [][]any
		if err := d.readTurn(func(source *sql.DB) (err error) {
			size := int64(0)
			rows, err = copyRows(source, width+copyExtras, func(row []any) bool {
				bytes, _ := row[width+copySize].(int64)
				size += bytes
				return size < table.turnSize
			}, table.query, after, table.lastRow, copyTurnRows)
			return err
		}); err != nil {
			return fmt.Errorf("db: copy %s: %w", table.table, err)
		}
		if len(rows) == 0 {
			return fmt.Errorf("db: copy %s: found %d of %d recorded rows", table.table, copied, table.rowCount)
		}
		copied += len(rows)
		after, _ = rows[len(rows)-1][width+copyRowID].(int64)
		for i, row := range rows {
			if visit != nil {
				hash, valid := row[width+copyHash].(string)
				text, _ := row[width+copyText].([]byte)
				visit(table.table, sql.NullString{String: hash, Valid: valid}, text)
			}
			rows[i] = row[:width]
		}
		if err := insertCopy(memory, table.table, nil, rows); err != nil {
			return err
		}
	}
	return nil
}

func copyColumns(source *sql.DB, table string) ([]string, error) {
	rows, err := source.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("required table is missing: %s", table)
	}
	return columns, nil
}

// copyRows reads rows as stored. It stops after a row for which more is false.
func copyRows(source *sql.DB, width int, more func([]any) bool, query string, args ...any) ([][]any, error) {
	rows, err := source.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result [][]any
	for rows.Next() {
		row, pointers := make([]any, width), make([]any, width)
		for i := range row {
			pointers[i] = &row[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		result = append(result, row)
		if more != nil && !more(row) {
			return result, nil
		}
	}
	return result, rows.Err()
}

// insertCopy creates table when columns are given and adds rows to it. Columns
// have no type, so SQLite keeps every value in its stored class.
func insertCopy(memory *sql.DB, table string, columns []string, rows [][]any) error {
	tx, err := memory.Begin()
	if err != nil {
		return fmt.Errorf("db: copy %s: %w", table, err)
	}
	defer func() { _ = tx.Rollback() }()
	if columns != nil {
		if _, err := tx.Exec("CREATE TABLE " + table + " (" + strings.Join(columns, ", ") + ")"); err != nil {
			return fmt.Errorf("db: copy %s: %w", table, err)
		}
	}
	if len(rows) > 0 {
		insert, err := tx.Prepare("INSERT INTO " + table + " VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(rows[0])), ",") + ")")
		if err != nil {
			return fmt.Errorf("db: copy %s: %w", table, err)
		}
		defer insert.Close()
		for _, row := range rows {
			if _, err := insert.Exec(row...); err != nil {
				return fmt.Errorf("db: copy %s: %w", table, err)
			}
		}
	}
	return tx.Commit()
}
