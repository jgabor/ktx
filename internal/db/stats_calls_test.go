package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type statsTurnFixture struct {
	path      string
	owner     *DB
	sessionID string
	ids       []string
	from, to  time.Time
}

// newStatsTurnFixture records more calls than one page holds, each with a
// passthrough decision, so that a read needs several turns.
func newStatsTurnFixture(t *testing.T) statsTurnFixture {
	t.Helper()
	f := statsTurnFixture{path: filepath.Join(t.TempDir(), "stats.db"), from: time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)}
	f.to = f.from.Add(time.Minute)
	owner, err := Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	assertRollbackJournal(t, owner.db)
	f.owner = owner
	at := f.from.Format(time.RFC3339Nano)
	seed := seedSessionAndCalls(t, owner, []callFixture{{id: "calla00000000000", tool: "bash", output: "original output", timestamp: at}})
	call, err := owner.GetToolCall(seed[0])
	if err != nil {
		t.Fatal(err)
	}
	f.sessionID = call.SessionID
	if _, err := owner.db.Exec(`
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO tool_calls (id, session_id, tool, input, output, timestamp, timestamp_unix_nano)
		SELECT printf('calla%011d', i), ?, 'bash', '', 'original output', ?, ? FROM n`,
		2*statsPageCalls, f.sessionID, at, f.from.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.db.Exec(`INSERT INTO compression_dispositions (source_id, profile, disposition, observed_at)
		SELECT id, 'before', 'intentional_passthrough', ? FROM tool_calls`, at); err != nil {
		t.Fatal(err)
	}
	for i := range 2*statsPageCalls + 1 {
		f.ids = append(f.ids, fmt.Sprintf("calla%011d", i))
	}
	return f
}

// read returns the calls while writes run after the given turn, once.
func (f statsTurnFixture) read(t *testing.T, window *statsRange, turn int, writes func()) ([]statsCall, int) {
	t.Helper()
	reader, err := OpenQuery(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	turns := 0
	reader.turnEnded = func() {
		if turns++; turns == turn {
			writes()
		}
	}
	calls, err := reader.readStatsCalls(window)
	if err != nil {
		t.Fatal(err)
	}
	return calls, turns
}

func (f statsTurnFixture) promote(t *testing.T, id, artifact string) {
	t.Helper()
	at := f.from.Format(time.RFC3339Nano)
	if err := f.owner.InsertCompressed(&Compressed{ID: artifact, SourceID: id, Output: "short", ContentHash: ContentHash("short"), Pipeline: "[]", Timestamp: at}); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.RecordCompressionDisposition(&CompressionDisposition{SourceID: id, Profile: "after", Disposition: CompressionDispositionArtifactPersisted, ArtifactID: artifact, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
}

// Writers run between the turns of a stats read. What they add must not reach a
// report that has fixed its state, or its figures would mix two states.
func TestStatsReadsKeepOneStateWhileWritersRun(t *testing.T) {
	f := newStatsTurnFixture(t)
	window := &statsRange{f.from.UnixNano(), f.to.UnixNano()}
	last := f.ids[len(f.ids)-1]
	if _, err := f.owner.db.Exec(`DELETE FROM compression_dispositions WHERE source_id = ?`, last); err != nil {
		t.Fatal(err)
	}
	before, _ := f.read(t, window, 0, nil)
	if len(before) != len(f.ids) || before[0].row.Profile != "before" || before[len(before)-1].row.Disposition != CompressionDispositionUnobserved {
		t.Fatalf("calls before the writes = %d, first %+v", len(before), before[0])
	}
	during, turns := f.read(t, window, 1, func() {
		started := time.Now()
		if err := f.owner.IdentifySession(f.sessionID, "agent"); err != nil {
			t.Fatal(err)
		}
		// A call without a decision gets one, with an artifact.
		f.promote(t, last, "artifactlateaaaa")
		if err := f.owner.PersistToolCall(&ToolCall{ID: "latecallinwindow", SessionID: f.sessionID, Tool: "bash", Output: "late", Timestamp: f.from.Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Errorf("writers waited %s between turns", elapsed)
		}
	})
	if turns < 4 {
		t.Errorf("turns = %d, want the state and several pages", turns)
	}
	if !reflect.DeepEqual(during, before) {
		t.Errorf("report mixes database states: last call %+v, want %+v", during[len(during)-1], before[len(before)-1])
	}
	after, _ := f.read(t, window, 0, nil)
	if len(after) != len(f.ids)+1 || after[0].row.AgentAttributionAuthority != AgentAttributionIdentified || after[len(f.ids)-1].row.Profile != "after" {
		t.Errorf("the next report misses the writes: %d calls", len(after))
	}
	all, _ := f.read(t, nil, 0, nil)
	if !reflect.DeepEqual(all, after) {
		t.Errorf("all history = %d calls, want the same %d calls as the window", len(all), len(after))
	}
}

func TestRefetchCallsKeepOneStateWhileWritersRun(t *testing.T) {
	f := newStatsTurnFixture(t)
	last := f.ids[len(f.ids)-1]
	list := func(during func()) []RefetchCall {
		t.Helper()
		reader, err := OpenQuery(f.path)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		turns := 0
		reader.turnEnded = func() {
			if turns++; turns == 1 {
				during()
			}
		}
		calls, err := reader.RefetchCalls(f.from, f.to)
		if err != nil {
			t.Fatal(err)
		}
		return calls
	}
	at := f.from.Format(time.RFC3339Nano)
	before := list(func() {})
	during := list(func() {
		if err := f.owner.PersistToolCall(&ToolCall{ID: "latecallinwindow", SessionID: f.sessionID, Tool: "bash", Output: "late", Timestamp: at}); err != nil {
			t.Fatal(err)
		}
		if err := f.owner.InsertCompressed(&Compressed{ID: "artifactlateaaaa", SourceID: last, Output: "short", ContentHash: ContentHash("short"), Pipeline: "[]", Timestamp: at}); err != nil {
			t.Fatal(err)
		}
	})
	if len(before) != len(f.ids) || !reflect.DeepEqual(during, before) {
		t.Errorf("list mixes database states: %d calls, want %d", len(during), len(before))
	}
	f.promote(t, f.ids[0], "artifactfirstaaa")
	restarted := list(func() { f.promote(t, f.ids[1], "artifactsecondaa") })
	if len(restarted) != len(f.ids)+1 || !restarted[1].Compressed() {
		t.Errorf("list does not describe the state after a changed decision: %d calls, %+v", len(restarted), restarted[1])
	}
}

// A changed decision overwrites what it said before, so the report starts over
// and describes the state after the change.
func TestStatsReadsStartOverWhenADecisionChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		before func(statsTurnFixture)
		during func(statsTurnFixture, string)
	}{
		{name: "new artifact", during: func(f statsTurnFixture, id string) { f.promote(t, id, "artifactlateaaaa") }},
		{name: "older artifact", before: func(f statsTurnFixture) {
			seedCompressedWithID(t, f.owner, "artifactolderaaa", f.ids[len(f.ids)-1], "short", f.from.Format(time.RFC3339Nano))
		}, during: func(f statsTurnFixture, id string) {
			if err := f.owner.RecordCompressionDisposition(&CompressionDisposition{SourceID: id, Profile: "after", Disposition: CompressionDispositionArtifactPersisted, ArtifactID: "artifactolderaaa", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newStatsTurnFixture(t)
			last := f.ids[len(f.ids)-1]
			if test.before != nil {
				test.before(f)
			}
			got, _ := f.read(t, nil, 1, func() {
				test.during(f, last)
				if err := f.owner.IdentifySession(f.sessionID, "agent"); err != nil {
					t.Fatal(err)
				}
			})
			want, _ := f.read(t, nil, 0, nil)
			if !reflect.DeepEqual(got, want) || got[len(got)-1].row.Profile != "after" || got[0].row.AgentAttributionAuthority != AgentAttributionIdentified {
				t.Errorf("report does not describe the state after the change: first %+v, last %+v", got[0], got[len(got)-1])
			}
		})
	}
}

func TestStatsReadsAcceptDecisionsDatedInTheFuture(t *testing.T) {
	f := newStatsTurnFixture(t)
	f.promote(t, f.ids[0], "artifactlateaaaa")
	if _, err := f.owner.db.Exec(`UPDATE compression_dispositions SET observed_at = '2999-01-01T00:00:00Z' WHERE artifact_id IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if calls, _ := f.read(t, nil, 0, nil); len(calls) != len(f.ids) || calls[0].row.Profile != "after" {
		t.Errorf("calls = %d, first %+v", len(calls), calls[0])
	}
}

func TestStatsReadsGiveUpWhenDecisionsKeepChanging(t *testing.T) {
	f := newStatsTurnFixture(t)
	reader, err := OpenQuery(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	turns := 0
	reader.turnEnded = func() {
		turns++
		f.promote(t, f.ids[turns], fmt.Sprintf("artifact%08d", turns))
	}
	if calls, err := reader.readStatsCalls(nil); !errors.Is(err, errStatsStateChanged) || calls != nil {
		t.Errorf("calls = %d, %v; want an error and no calls", len(calls), err)
	}
}

// A report that has started waits for its next turn longer than a new command
// waits to start.
func TestReadTurnWaitsForAnotherReader(t *testing.T) {
	f := newStatsTurnFixture(t)
	blocker, err := newWriterCoordinator(f.path)
	if err != nil {
		t.Fatal(err)
	}
	const hold = startupRetryDeadline + 500*time.Millisecond
	calls, _ := f.read(t, nil, 1, func() {
		lease, err := blocker.acquire(context.Background(), false, coordinationExclusive)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(hold, func() { _ = lease.Close() })
	})
	if len(calls) != len(f.ids) {
		t.Errorf("calls = %d, want %d", len(calls), len(f.ids))
	}
}

// With no time left, every turn still makes progress by one row.
func TestReadTurnEndsAfterItsTime(t *testing.T) {
	limit := readTurnTime
	readTurnTime = 0
	t.Cleanup(func() { readTurnTime = limit })

	path := filepath.Join(t.TempDir(), "slow.db")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	at := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	const calls = 5
	fixtures := make([]callFixture, calls)
	for i := range fixtures {
		fixtures[i] = callFixture{id: fmt.Sprintf("call%012d", i), output: "output", timestamp: at.Format(time.RFC3339Nano)}
	}
	seedSessionAndCalls(t, owner, fixtures)

	for name, test := range map[string]struct {
		read  func(*DB) (int, error)
		turns int
	}{
		"stats": {turns: 1 + calls + 1, read: func(d *DB) (int, error) {
			rows, err := d.StatsRows()
			return len(rows), err
		}},
		"refetch": {turns: 1 + 2*calls + 1, read: func(d *DB) (int, error) {
			listed, err := d.RefetchCalls(at, at)
			if err != nil {
				return 0, err
			}
			read := 0
			err = d.RefetchTexts(listed, func(RefetchCall, RefetchText) { read++ })
			return read, err
		}},
		"copy": {turns: 1 + calls, read: func(d *DB) (int, error) {
			copied, err := d.CopyWithoutText(TextFreeCopy{Tables: []CopiedTable{{Name: "tool_calls"}}})
			if err != nil {
				return 0, err
			}
			defer copied.Close()
			return len(dumpCopy(t, copied, "tool_calls")), nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			reader, err := OpenQuery(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			turns := 0
			reader.turnEnded = func() { turns++ }
			read, err := test.read(reader)
			if err != nil || read != calls {
				t.Fatalf("read %d calls, %v", read, err)
			}
			if turns != test.turns {
				t.Errorf("turns = %d, want %d", turns, test.turns)
			}
		})
	}
}

// Several waiting writers cannot all enter between two turns that follow each
// other directly, so the file stays free for as long as the turn held it.
func TestReadTurnLeavesTheFileFree(t *testing.T) {
	f := newStatsTurnFixture(t)
	reader, err := OpenQuery(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	const hold = 60 * time.Millisecond
	var released time.Time
	reader.turnEnded = func() { released = time.Now() }
	if err := reader.readTurn(func(*sql.DB) error { time.Sleep(hold); return nil }); err != nil {
		t.Fatal(err)
	}
	first := released
	if err := reader.readTurn(func(*sql.DB) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if free := released.Sub(first); free < hold {
		t.Errorf("file was free for %s after a turn of %s", free, hold)
	}
}
