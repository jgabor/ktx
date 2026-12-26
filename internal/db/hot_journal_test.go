package db

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// killWriterMidTransaction leaves path with the rollback journal of a killed
// writer whose uncommitted pages already reached the database file.
func killWriterMidTransaction(t *testing.T, path string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "transaction-open")
	command := exec.Command(os.Args[0], "-test.run=^TestHotJournalProcessHelper$")
	command.Env = append(withoutEnv(os.Environ(), "KTX_DB"), "KTX_HOT_JOURNAL_PATH="+path, "KTX_HOT_JOURNAL_MARKER="+marker)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waitForMigrationMarker(t, marker, command)
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil {
		t.Fatal("killed helper exited successfully")
	}
	// Retained archives rely on the plain open refusing instead of recovering.
	if database, err := OpenReadOnly(path); !isSQLiteRollbackError(err) {
		if database != nil {
			database.Close()
		}
		t.Fatalf("plain read-only open = %v, want a rollback journal it cannot apply", err)
	}
	if _, err := os.Stat(path + "-journal"); err != nil {
		t.Fatalf("journal after a plain read-only open: %v", err)
	}
}

func TestHotJournalProcessHelper(t *testing.T) {
	path := os.Getenv("KTX_HOT_JOURNAL_PATH")
	if path == "" {
		return
	}
	database, err := sql.Open(sqliteDriver, "file:"+path+"?_pragma=cache_size(1)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE tool_calls SET output = 'uncommitted'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE uncommitted_fill (value TEXT)`); err != nil {
		t.Fatal(err)
	}
	// Spill enough pages that the journal is needed to undo them.
	for range 200 {
		if _, err := tx.Exec(`INSERT INTO uncommitted_fill VALUES (?)`, strings.Repeat("x", 4000)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(os.Getenv("KTX_HOT_JOURNAL_MARKER"), []byte("open"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {}
}

func TestQueryRecoversFromKilledWriter(t *testing.T) {
	for _, version := range []int{16, schemaVersion} {
		path := filepath.Join(t.TempDir(), "killed.db")
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		id := seedSessionAndCalls(t, d, []callFixture{{id: "journalsourcexxx", output: "committed"}})[0]
		if version == 16 {
			if _, err := d.db.Exec(`ALTER TABLE compression_dispositions DROP COLUMN passthrough_reason; PRAGMA user_version = 16`); err != nil {
				t.Fatal(err)
			}
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		killWriterMidTransaction(t, path)

		query, err := OpenQuery(path)
		if err != nil {
			t.Fatalf("schema %d: query after killed writer: %v", version, err)
		}
		call, err := query.GetToolCall(id)
		if err != nil || call.Output != "committed" {
			t.Errorf("schema %d: output = %+v, %v; want the committed value", version, call, err)
		}
		if _, err := query.db.Exec(`UPDATE tool_calls SET output = 'changed'`); err == nil {
			t.Errorf("schema %d: recovered query handle accepts writes", version)
		}
		var fill int
		if err := query.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'uncommitted_fill'`).Scan(&fill); err != nil || fill != 0 {
			t.Errorf("schema %d: uncommitted tables = %d, %v; want 0", version, fill, err)
		}
		if err := query.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
