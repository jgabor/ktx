package db

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func refetchCallIDs(calls []RefetchCall) []string {
	ids := make([]string, len(calls))
	for i, call := range calls {
		ids[i] = call.ID
	}
	return ids
}

func TestRefetchCallsPagesInRecordedOrder(t *testing.T) {
	d := openMemoryDB(t)
	from := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	var fixtures []callFixture
	var want []string
	// More calls than two pages, all but the last sharing one timestamp, so the
	// page boundary falls between equal timestamps.
	for i := range 2*refetchPageSize + 1 {
		id := fmt.Sprintf("call%012d", 9999-i)
		fixtures = append(fixtures, callFixture{id: id, tool: "bash", output: "x", timestamp: from.Format(time.RFC3339Nano)})
		want = append(want, id)
	}
	to := from.Add(time.Hour)
	fixtures = append(fixtures,
		callFixture{id: "lastcallinwindow", tool: "bash", output: "x", timestamp: "2026-08-20T03:00:00+02:00"},
		callFixture{id: "beforethewindows", tool: "bash", output: "x", timestamp: from.Add(-time.Nanosecond).Format(time.RFC3339Nano)},
		callFixture{id: "afterthewindowss", tool: "bash", output: "x", timestamp: to.Add(time.Nanosecond).Format(time.RFC3339Nano)},
		callFixture{id: "malformedtimesss", tool: "bash", output: "x", timestamp: "yesterday"},
		callFixture{id: "withoutanoutputt", tool: "bash", output: "x", timestamp: from.Format(time.RFC3339Nano)},
	)
	want = append(want, "lastcallinwindow")
	seedSessionAndCalls(t, d, fixtures)
	if _, err := d.db.Exec(`UPDATE tool_calls SET output = NULL WHERE id = 'withoutanoutputt'`); err != nil {
		t.Fatal(err)
	}

	calls, err := d.RefetchCalls(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got := refetchCallIDs(calls); !reflect.DeepEqual(got, want) {
		t.Errorf("got %d calls, want %d in recorded order; first=%v last=%v", len(got), len(want), got[:1], got[len(got)-1:])
	}
}

func TestRefetchTextsUsesFirstArtifact(t *testing.T) {
	d := openMemoryDB(t)
	from := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	at := from.Format(time.RFC3339Nano)
	seedSessionAndCalls(t, d, []callFixture{
		{id: "compressedcallss", tool: "bash", input: `{"command":"ls"}`, output: "héllo original", timestamp: at},
		{id: "plaincallllllllx", tool: "bash", input: `{"command":"ls"}`, output: "plain output", timestamp: at},
		{id: "nulloutputartifc", tool: "bash", output: "kept as is", timestamp: at},
	})
	seedCompressedWithID(t, d, "laterartifactttt", "compressedcallss", "later", from.Add(2*time.Second).Format(time.RFC3339Nano))
	seedCompressedWithID(t, d, "tiebreakzzzzzzzz", "compressedcallss", "zzz", from.Add(time.Second).Format(time.RFC3339Nano))
	seedCompressedWithID(t, d, "tiebreakaaaaaaaa", "compressedcallss", "hé", from.Add(time.Second).Format(time.RFC3339Nano))
	seedCompressedWithID(t, d, "nulloutputtttttt", "nulloutputartifc", "x", at)
	if _, err := d.db.Exec(`UPDATE compressed SET output = NULL WHERE id = 'nulloutputtttttt'`); err != nil {
		t.Fatal(err)
	}

	calls, err := d.RefetchCalls(from, from)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]RefetchText{}
	var order []string
	if err := d.RefetchTexts(calls, func(call RefetchCall, text RefetchText) {
		got[call.ID] = text
		order = append(order, call.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, refetchCallIDs(calls)) {
		t.Errorf("visit order = %v, want %v", order, refetchCallIDs(calls))
	}
	want := map[string]RefetchText{
		"compressedcallss": {Tool: "bash", Input: `{"command":"ls"}`, Original: "héllo original", Delivered: "hé", RawChars: 14, DeliveredChars: 2},
		"plaincallllllllx": {Delivered: "plain output"},
		"nulloutputartifc": {Delivered: "kept as is"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("texts = %+v\nwant %+v", got, want)
	}
	if !calls[0].Compressed() || calls[1].Compressed() || calls[2].Compressed() || calls[2].ArtifactID == "" {
		t.Errorf("calls = %+v", calls)
	}
}

func TestRefetchBatchSizeBoundsText(t *testing.T) {
	call := func(bytes int64) RefetchCall { return RefetchCall{outputBytes: bytes} }
	small := make([]RefetchCall, refetchBatchCalls+1)
	for _, test := range []struct {
		name  string
		calls []RefetchCall
		want  int
	}{
		{"call limit", small, refetchBatchCalls},
		{"byte limit", []RefetchCall{call(refetchBatchBytes - 1), call(1), call(1)}, 2},
		{"one oversized call", []RefetchCall{call(refetchBatchBytes * 3), call(1)}, 1},
		{"artifact counts too", []RefetchCall{{outputBytes: refetchBatchBytes / 2, deliveredBytes: refetchBatchBytes / 2, artifactOutput: true}, call(1)}, 1},
	} {
		if got := refetchBatchSize(test.calls); got != test.want {
			t.Errorf("%s: batch size = %d, want %d", test.name, got, test.want)
		}
	}
}

// The whole-command lease of a query handle would keep every hook waiting for
// the length of the report.
func TestRefetchReadsLetWritersInBetweenTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "refetch.db")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	seedSessionAndCalls(t, owner, []callFixture{
		{id: "firstlargecallss", tool: "bash", output: strings.Repeat("a", refetchBatchBytes), timestamp: from.Format(time.RFC3339Nano)},
		{id: "secondlargecalls", tool: "bash", output: strings.Repeat("b", refetchBatchBytes), timestamp: from.Add(time.Second).Format(time.RFC3339Nano)},
	})
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}

	writer, err := newWriterCoordinator(path)
	if err != nil {
		t.Fatal(err)
	}
	canWrite := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		lease, err := writer.acquire(ctx, false, coordinationExclusive)
		if err != nil {
			return false
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		return true
	}

	reader, err := OpenQuery(path)
	if err != nil {
		t.Fatal(err)
	}
	if canWrite() {
		t.Fatal("writer entered while the query handle holds its lease; the check below would prove nothing")
	}
	calls, err := reader.RefetchCalls(from, from.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !canWrite() {
		t.Error("writer blocked after the call list was read")
	}
	visits := 0
	if err := reader.RefetchTexts(calls, func(RefetchCall, RefetchText) {
		visits++
		if !canWrite() {
			t.Errorf("writer blocked after text batch %d", visits)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if visits != 2 {
		t.Errorf("visits = %d, want 2", visits)
	}
	if err := reader.Close(); err != nil {
		t.Errorf("close between turns: %v", err)
	}
}

func TestRefetchTurnRechecksSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newer.db")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	reader, err := OpenQuery(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	now := time.Now()
	if _, err := reader.RefetchCalls(now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.RefetchCalls(now, now); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("read after an upgrade by a newer binary = %v, want a newer-schema error", err)
	}
}
