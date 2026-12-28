package db

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Writers run between the turns of a stats read. What they change must not
// reach a report that has already fixed its calls, or its figures would mix two
// database states.
func TestStatsReadsKeepOneStateWhileWritersRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.db")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	assertRollbackJournal(t, owner.db)

	from := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Minute)
	at := from.Format(time.RFC3339Nano)
	// Each output fills a text batch, so writes land between two text turns.
	ids := seedSessionAndCalls(t, owner, []callFixture{
		{id: "firstlargecallss", tool: "bash", output: strings.Repeat("a", textBatchBytes), timestamp: at},
		{id: "secondlargecalls", tool: "bash", output: strings.Repeat("b", textBatchBytes), timestamp: at},
	})
	for _, id := range ids {
		if err := owner.RecordCompressionDisposition(&CompressionDisposition{SourceID: id, Profile: "before", Disposition: CompressionDispositionIntentionalPassthrough, ObservedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	call, err := owner.GetToolCall(ids[0])
	if err != nil {
		t.Fatal(err)
	}

	read := func(betweenTurns func()) []StatsSummaryRow {
		t.Helper()
		reader, err := OpenQuery(path)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		var rows []StatsSummaryRow
		if err := reader.readStatsCalls(`tc.timestamp_unix_nano BETWEEN ? AND ?`, []any{from.UnixNano(), to.UnixNano()}, func(call statsCall) {
			rows = append(rows, call.row)
			if len(rows) == 1 {
				betweenTurns()
			}
		}); err != nil {
			t.Fatal(err)
		}
		return rows
	}

	before := read(func() {})
	during := read(func() {
		started := time.Now()
		if err := owner.IdentifySession(call.SessionID, "agent"); err != nil {
			t.Fatalf("writer between turns: %v", err)
		}
		for i, id := range ids {
			artifact := []string{"artifactfirstaaa", "artifactsecondaa"}[i]
			if err := owner.InsertCompressed(&Compressed{ID: artifact, SourceID: id, Output: "short", ContentHash: ContentHash("short"), Pipeline: "[]", Timestamp: at}); err != nil {
				t.Fatalf("writer between turns: %v", err)
			}
			if err := owner.RecordCompressionDisposition(&CompressionDisposition{SourceID: id, Profile: "after", Disposition: CompressionDispositionArtifactPersisted, ArtifactID: artifact, ObservedAt: at}); err != nil {
				t.Fatalf("writer between turns: %v", err)
			}
		}
		if err := owner.PersistToolCall(&ToolCall{ID: "latecallinwindow", SessionID: call.SessionID, Tool: "bash", Output: "late", Timestamp: at}); err != nil {
			t.Fatalf("writer between turns: %v", err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Errorf("writers waited %s between turns", elapsed)
		}
	})
	if !reflect.DeepEqual(during, before) {
		t.Errorf("report mixes database states:\ngot  %+v\nwant %+v", during, before)
	}
	if len(before) != 2 || before[0].Profile != "before" || before[1].DeliveredChars != textBatchBytes {
		t.Errorf("rows before the writes = %+v", before)
	}

	after := read(func() {})
	if len(after) != 3 {
		t.Fatalf("rows after the writes = %d, want 3", len(after))
	}
	for _, row := range after[:2] {
		if row.Profile != "after" || row.DeliveredChars != len("short") || !row.HasCompressedArtifact || row.AgentAttributionAuthority != AgentAttributionIdentified {
			t.Errorf("next report = %+v, want the new state", row)
		}
	}
}

func TestStatsReadsFailWhenARecordedRowIsGone(t *testing.T) {
	d := openMemoryDB(t)
	at := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	seedSessionAndCalls(t, d, []callFixture{
		{id: "firstlargecallss", output: strings.Repeat("a", textBatchBytes), timestamp: at.Format(time.RFC3339Nano)},
		{id: "secondlargecalls", output: strings.Repeat("b", textBatchBytes), timestamp: at.Format(time.RFC3339Nano)},
	})
	deleted := false
	err := d.readStatsCalls(`TRUE`, nil, func(statsCall) {
		if !deleted {
			deleted = true
			if _, err := d.db.Exec(`DELETE FROM tool_calls WHERE id = 'secondlargecalls'`); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err == nil || !strings.Contains(err.Error(), "found 0 of 1 recorded rows") {
		t.Errorf("missing row error = %v", err)
	}
}
