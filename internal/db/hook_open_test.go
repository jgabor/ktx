package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// createHookDatabase writes a database with one committed call. An older one
// has the schema that ktx used before the passthrough reason.
func createHookDatabase(t *testing.T, path string, version int) {
	t.Helper()
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seedSessionAndCalls(t, database, []callFixture{{id: "committedcallaaa", output: "committed"}})
	if version == schemaVersion-1 {
		if _, err := database.db.Exec(`ALTER TABLE compression_dispositions DROP COLUMN passthrough_reason`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
}

func execHookDatabase(t *testing.T, path, statement string) {
	t.Helper()
	database, err := sql.Open(sqliteDriver, "file:"+path+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

// recordHookCall runs the hook's database steps and stores one call.
func recordHookCall(d *DB) error {
	if err := d.WithHookPreflight(func() error { return nil }); err != nil {
		return err
	}
	return d.WithHookWriter(func(w *HookWriter) error {
		at := "2026-08-20T00:00:00Z"
		if err := w.InsertSession(&Session{ID: "hooksessionhooks", Agent: "test", StartedAt: at}); err != nil {
			return err
		}
		if err := w.PersistToolCall(&ToolCall{ID: "hookcallhookcall", SessionID: "hooksessionhooks", Tool: "bash", Output: "hook", Timestamp: at}); err != nil {
			return err
		}
		return w.RecordCompressionDisposition(&CompressionDisposition{SourceID: "hookcallhookcall", Disposition: CompressionDispositionIntentionalPassthrough, PassthroughReason: PassthroughReasonRuntimeReplaced, ObservedAt: at})
	})
}

func requireHookDatabase(t *testing.T, path string, wantCalls ...string) {
	t.Helper()
	database, err := sql.Open(sqliteDriver, "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var version int
	var calls, integrity string
	if err := errors.Join(
		database.QueryRow(`PRAGMA user_version`).Scan(&version),
		database.QueryRow(`SELECT COALESCE(group_concat(id), '') FROM (SELECT id FROM tool_calls ORDER BY id)`).Scan(&calls),
		database.QueryRow(`PRAGMA integrity_check`).Scan(&integrity),
	); err != nil {
		t.Fatal(err)
	}
	if want := strings.Join(wantCalls, ","); version != schemaVersion || calls != want || integrity != "ok" {
		t.Errorf("schema=%d calls=%q integrity=%q, want %d, %q, ok", version, calls, integrity, schemaVersion, want)
	}
}

func TestOpenHookUsesTheHeaderOnlyForTheCurrentSchema(t *testing.T) {
	write := func(contents string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	version := func(version int) func(*testing.T, string) {
		return func(t *testing.T, path string) { createHookDatabase(t, path, version) }
	}
	for _, test := range []struct {
		name      string
		prepare   func(*testing.T, string)
		shortcut  bool
		wantCalls []string
		wantErr   bool
	}{
		{name: "current", prepare: version(schemaVersion), shortcut: true, wantCalls: []string{"committedcallaaa", "hookcallhookcall"}},
		{name: "older", prepare: version(schemaVersion - 1), wantCalls: []string{"committedcallaaa", "hookcallhookcall"}},
		{name: "newer", prepare: version(schemaVersion + 1), wantErr: true},
		{name: "missing", prepare: func(*testing.T, string) {}, wantCalls: []string{"hookcallhookcall"}},
		{name: "empty", prepare: write(""), wantCalls: []string{"hookcallhookcall"}},
		{name: "too short", prepare: write("SQLite format 3\x00"), wantErr: true},
		{name: "not a database", prepare: write(strings.Repeat("not a database ", 20)), wantErr: true},
		{name: "directory", prepare: func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hook.db")
			test.prepare(t, path)
			hook, err := OpenHook(path)
			if (err != nil) != test.wantErr {
				t.Fatalf("OpenHook = %v, want error %v", err, test.wantErr)
			}
			if test.wantErr {
				_, checkedErr := openHookChecked(path)
				if checkedErr == nil || checkedErr.Error() != err.Error() {
					t.Errorf("OpenHook = %v, full check = %v; want the same error", err, checkedErr)
				}
				return
			}
			defer hook.Close()
			if (hook.unconfirmedPath != "") != test.shortcut {
				t.Errorf("shortcut = %v, want %v", hook.unconfirmedPath != "", test.shortcut)
			}
			if err := recordHookCall(hook); err != nil {
				t.Fatal(err)
			}
			requireHookDatabase(t, path, test.wantCalls...)
		})
	}
}

// A slow commit of another hook must not use up the startup budget.
func TestOpenHookDoesNotWaitForAnotherCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.db")
	createHookDatabase(t, path, schemaVersion)
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	const commit = startupRetryDeadline + time.Second
	committing := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- other.WithHookWriter(func(*HookWriter) error {
			if _, err := other.db.Exec(`BEGIN EXCLUSIVE`); err != nil {
				return err
			}
			close(committing)
			time.Sleep(commit)
			_, err := other.db.Exec(`COMMIT`)
			return err
		})
	}()
	<-committing
	started := time.Now()
	hook, err := OpenHook(path)
	if err != nil {
		t.Fatal(err)
	}
	defer hook.Close()
	if elapsed := time.Since(started); elapsed > commit/2 {
		t.Errorf("opening waited %s for a commit", elapsed)
	}
	if err := recordHookCall(hook); err != nil {
		t.Errorf("hook after a commit of %s: %v", commit, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	requireHookDatabase(t, path, "committedcallaaa", "hookcallhookcall")
}

// interruptMigrationCommit leaves path as a process killed in the middle of a
// migration commit does: the new pages are in the file, and the journal that
// undoes them still exists.
func interruptMigrationCommit(t *testing.T, path string) {
	t.Helper()
	database, err := sql.Open(sqliteDriver, "file:"+path+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := addPassthroughReason(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		t.Fatal(err)
	}
	// A second name keeps the complete journal when the commit deletes it.
	kept := path + ".kept"
	if err := os.Link(path+"-journal", kept); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, path+"-journal"); err != nil {
		t.Fatal(err)
	}
}

func TestHookRepairsAMigrationKilledDuringItsCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.db")
	createHookDatabase(t, path, schemaVersion-1)
	interruptMigrationCommit(t, path)
	if version, ok := headerSchemaVersion(path); !ok || version != schemaVersion {
		t.Fatalf("header names schema %d; the case needs a header that is ahead of the database", version)
	}
	// SQLite must see the older schema, or the journal undid nothing.
	copied := filepath.Join(t.TempDir(), "copy.db")
	for _, suffix := range []string{"", "-journal"} {
		contents, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copied+suffix, contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	inspect, err := sql.Open(sqliteDriver, "file:"+copied+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer inspect.Close()
	var version int
	if err := inspect.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != schemaVersion-1 {
		t.Fatalf("recovered schema = %d, %v; want %d", version, err, schemaVersion-1)
	}

	hook, err := OpenHook(path)
	if err != nil {
		t.Fatal(err)
	}
	defer hook.Close()
	if hook.unconfirmedPath == "" {
		t.Fatal("the hook did not take the shortcut this test is about")
	}
	if err := recordHookCall(hook); err != nil {
		t.Fatalf("first hook after the killed migration: %v", err)
	}
	requireHookDatabase(t, path, "committedcallaaa", "hookcallhookcall")
}

func TestHookRecoversFromKilledWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.db")
	createHookDatabase(t, path, schemaVersion)
	killWriterMidTransaction(t, path)
	hook, err := OpenHook(path)
	if err != nil {
		t.Fatal(err)
	}
	defer hook.Close()
	if err := recordHookCall(hook); err != nil {
		t.Fatal(err)
	}
	call, err := hook.GetToolCall("committedcallaaa")
	if err != nil || call.Output != "committed" {
		t.Errorf("call = %+v, %v; want the committed output", call, err)
	}
	requireHookDatabase(t, path, "committedcallaaa", "hookcallhookcall")
}

// The header can be out of date by the time the hook writes. No callback may
// run on a schema that is not the current one.
func TestHookNeverWritesToAnotherSchema(t *testing.T) {
	older := fmt.Sprintf(`ALTER TABLE compression_dispositions DROP COLUMN passthrough_reason; PRAGMA user_version = %d`, schemaVersion-1)
	newer := fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion+1)
	for _, test := range []struct {
		name           string
		change         string
		afterPreflight bool
		migrates       bool
	}{
		{name: "newer before the first read", change: newer},
		{name: "newer after the first read", change: newer, afterPreflight: true},
		{name: "older before the first read", change: older, migrates: true},
		{name: "older after the first read", change: older, afterPreflight: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hook.db")
			createHookDatabase(t, path, schemaVersion)
			hook, err := OpenHook(path)
			if err != nil {
				t.Fatal(err)
			}
			defer hook.Close()
			if hook.unconfirmedPath == "" {
				t.Fatal("the hook did not take the shortcut")
			}
			if test.afterPreflight {
				if err := hook.WithHookPreflight(func() error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			execHookDatabase(t, path, test.change)
			err = recordHookCall(hook)
			if test.migrates {
				if err != nil {
					t.Fatal(err)
				}
				requireHookDatabase(t, path, "committedcallaaa", "hookcallhookcall")
				return
			}
			if err == nil {
				t.Fatal("hook wrote to another schema")
			}
			var tooNew *SchemaTooNewError
			if errors.As(err, &tooNew) != (test.change == newer) {
				t.Errorf("error = %v", err)
			}
			raw, openErr := sql.Open(sqliteDriver, "file:"+path+"?mode=ro")
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer raw.Close()
			var calls int
			if err := raw.QueryRow(`SELECT count(*) FROM tool_calls`).Scan(&calls); err != nil || calls != 1 {
				t.Errorf("calls = %d, %v; want only the earlier one", calls, err)
			}
		})
	}
}

func TestHookFollowsADatabaseReplacedAfterTheHeaderRead(t *testing.T) {
	for _, test := range []struct {
		name      string
		replace   func(*testing.T, string)
		wantCalls []string
	}{
		{name: "by an older one", wantCalls: []string{"committedcallaaa", "hookcallhookcall"}, replace: func(t *testing.T, path string) {
			replacement := path + ".new"
			createHookDatabase(t, replacement, schemaVersion-1)
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "by a new empty file", wantCalls: []string{"hookcallhookcall"}, replace: func(t *testing.T, path string) {
			if err := os.WriteFile(path+".new", nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".new", path); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "by nothing", wantCalls: []string{"hookcallhookcall"}, replace: func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hook.db")
			createHookDatabase(t, path, schemaVersion)
			hook, err := OpenHook(path)
			if err != nil {
				t.Fatal(err)
			}
			defer hook.Close()
			test.replace(t, path)
			if err := recordHookCall(hook); err != nil {
				t.Fatal(err)
			}
			requireHookDatabase(t, path, test.wantCalls...)
		})
	}
}

func TestHeaderVersionIsReadableDuringCommits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.db")
	createHookDatabase(t, path, schemaVersion)
	stop := hookCommitHelper(t, path)
	for range 5000 {
		if version, ok := headerSchemaVersion(path); !ok || version != schemaVersion {
			t.Fatalf("header during commits = %d, %v", version, ok)
		}
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

// hookCommitHelper commits in another process until the returned stop is called.
func hookCommitHelper(t *testing.T, path string) (stop func() error) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "committing")
	command := testHelperCommand("TestHookCommitProcessHelper", "KTX_HOOK_COMMIT_PATH="+path, "KTX_HOOK_COMMIT_MARKER="+marker)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waitForMigrationMarker(t, marker, command)
	return func() error {
		if err := os.Remove(marker); err != nil {
			return err
		}
		return command.Wait()
	}
}

func testHelperCommand(name string, env ...string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^"+name+"$")
	command.Env = append(withoutEnv(os.Environ(), "KTX_DB"), env...)
	return command
}

func TestHookCommitProcessHelper(t *testing.T) {
	path, marker := os.Getenv("KTX_HOOK_COMMIT_PATH"), os.Getenv("KTX_HOOK_COMMIT_MARKER")
	if path == "" {
		return
	}
	database, err := sql.Open(sqliteDriver, "file:"+path+"?mode=rw&_pragma=synchronous(OFF)")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for i := 0; ; i++ {
		if _, err := database.Exec(`UPDATE tool_calls SET output = ?`, strings.Repeat("x", 100+i%5000)); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.WriteFile(marker, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := os.Stat(marker); err != nil {
			return
		}
	}
}
