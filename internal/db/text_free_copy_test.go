package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func dumpCopy(t *testing.T, d *DB, table string) [][]any {
	t.Helper()
	columns, err := copyColumns(d.db, table)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := copyRows(d.db, len(columns), nil, "SELECT * FROM "+table+" ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCopyWithoutTextKeepsOneStateWhileWritersRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "copy.db")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	at := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	// Each output ends its own turn, so writes land between two turns.
	ids := seedSessionAndCalls(t, owner, []callFixture{
		{id: "firstlargecallss", tool: "bash", input: "é", output: strings.Repeat("é", copyTurnBytes/2), timestamp: at},
		{id: "secondlargecalls", tool: "bash", output: strings.Repeat("b", copyTurnBytes), timestamp: at},
	})
	seedCompressedWithID(t, owner, "artifactfirstaaa", ids[0], "short", at)
	for _, id := range ids {
		call, err := owner.GetToolCall(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := owner.db.Exec(`UPDATE tool_calls SET content_hash = ? WHERE id = ?`, ContentHash(call.Output), id); err != nil {
			t.Fatal(err)
		}
	}
	call, err := owner.GetToolCall(ids[0])
	if err != nil {
		t.Fatal(err)
	}

	tables := []CopiedTable{{Name: "tool_calls"}, {Name: "compressed"}}
	read := func(betweenTurns func()) map[string][][]any {
		t.Helper()
		reader, err := OpenQuery(path)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		seen := 0
		copied, err := reader.CopyWithoutText(TextFreeCopy{Tables: tables, Text: func(table string, hash sql.NullString, text []byte) {
			if hash.String != ContentHash(string(text)) {
				t.Errorf("%s text of %d bytes does not match its hash", table, len(text))
			}
			if seen++; seen == 1 {
				betweenTurns()
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer copied.Close()
		result := map[string][][]any{}
		for _, table := range []string{"sessions", "tool_calls", "compressed"} {
			result[table] = dumpCopy(t, copied, table)
		}
		return result
	}

	before := read(func() {})
	during := read(func() {
		started := time.Now()
		if err := owner.PersistToolCall(&ToolCall{ID: "latecalllatecall", SessionID: call.SessionID, Tool: "bash", Output: "late", ContentHash: ContentHash("late"), Timestamp: at}); err != nil {
			t.Fatalf("writer between turns: %v", err)
		}
		if err := owner.IdentifySession(call.SessionID, "agent"); err != nil {
			t.Fatalf("writer between turns: %v", err)
		}
		if err := owner.InsertCompressed(&Compressed{ID: "artifactsecondaa", SourceID: ids[1], Output: "short", ContentHash: ContentHash("short"), Pipeline: "[]", Timestamp: at}); err != nil {
			t.Fatalf("writer between turns: %v", err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Errorf("writers waited %s between turns", elapsed)
		}
	})
	if !reflect.DeepEqual(during, before) {
		t.Errorf("copy mixes database states:\ngot  %v\nwant %v", during, before)
	}
	after := read(func() {})
	if len(after["tool_calls"]) != 3 || len(after["compressed"]) != 2 || reflect.DeepEqual(after["sessions"], before["sessions"]) {
		t.Errorf("the next copy misses the writes: %v", after)
	}
}

func TestCopyWithoutTextKeepsStoredValues(t *testing.T) {
	d := openMemoryDB(t)
	at := "2026-08-20T00:00:00Z"
	ids := seedSessionAndCalls(t, d, []callFixture{{id: "firstcallfirstca", tool: "bash", input: "éé", output: "", timestamp: at}, {id: "secondcallsecond", tool: "bash", output: "x", timestamp: at}})
	if _, err := d.db.Exec(`UPDATE tool_calls SET is_error = 'odd', cost = 0.1, output = NULL WHERE id = ?`, ids[1]); err != nil {
		t.Fatal(err)
	}
	copied, err := d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "tool_calls"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	rows, err := copyRows(copied.db, 7, nil, `SELECT id, input_bytes, output_bytes, typeof(output_bytes), is_error, typeof(cost), typeof(exit_code) FROM tool_calls ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]any{
		{ids[0], int64(4), int64(0), "integer", nil, "null", "null"},
		{ids[1], int64(0), nil, "null", "odd", "real", "null"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("copied rows = %v, want %v", rows, want)
	}
	some, err := d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "tool_calls", Columns: []string{"session_id", "cost", "output"}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer some.Close()
	if columns, err := copyColumns(some.db, "tool_calls"); err != nil || !reflect.DeepEqual(columns, []string{"session_id", "output_bytes", "cost"}) {
		t.Errorf("selected columns = %v, %v", columns, err)
	}
	if _, err := copied.db.Exec(`DELETE FROM sessions`); err == nil {
		t.Error("the copy accepts writes")
	}
}

func TestCopyWithoutTextReadsEveryPage(t *testing.T) {
	d := openMemoryDB(t)
	var fixtures []callFixture
	for i := range 2*copyTurnRows + 1 {
		fixtures = append(fixtures, callFixture{id: fmt.Sprintf("call%012d", 9999-i), output: "x", timestamp: "2026-08-20T00:00:00Z"})
	}
	seedSessionAndCalls(t, d, fixtures)
	copied, err := d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "tool_calls"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	if rows := dumpCopy(t, copied, "tool_calls"); len(rows) != len(fixtures) || rows[len(rows)-1][0] != fixtures[len(fixtures)-1].id {
		t.Errorf("copied %d calls, want %d in recorded order", len(rows), len(fixtures))
	}

	// A missing row must not turn into a total that looks complete.
	deleted := false
	_, err = d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "tool_calls"}}, Text: func(string, sql.NullString, []byte) {
		if !deleted {
			deleted = true
			if _, err := d.db.Exec(`DELETE FROM tool_calls WHERE id = ?`, fixtures[len(fixtures)-1].id); err != nil {
				t.Fatal(err)
			}
		}
	}})
	if err == nil || !strings.Contains(err.Error(), "found 2000 of 2001 recorded rows") {
		t.Errorf("missing row error = %v", err)
	}
	if _, err := d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "compression_dispositions"}}}); err == nil {
		t.Error("copied a table whose rows can change")
	}
}
