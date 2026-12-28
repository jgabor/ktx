// Table-driven tests for `ktx read` (internal/cli/read.go).
//
// Coverage:
//   - tool_call output printed byte for byte (exit 0)
//   - session ID rejected with a pointer to `ktx get` (exit 1)
//   - not-found path (exit 2)
//   - missing id argument (exit 1)
//   - --format rejected (read is I/O; no --format at subcommand level)
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	dbpkg "github.com/jgabor/ktx/internal/db"
)

// seedToolCall inserts a session and a tool_call row so the test can
// read them back. IDs use the stored 16-character lowercase format.
func seedToolCall(t *testing.T, d *dbpkg.DB, toolCallID, sessionID string) {
	t.Helper()
	if err := d.InsertSession(&dbpkg.Session{
		ID:         sessionID,
		Agent:      "test-agent",
		StartedAt:  "2026-06-18T12:00:00Z",
		LastSeenAt: "2026-06-18T12:00:00Z",
	}); err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	if err := d.PersistToolCall(&dbpkg.ToolCall{
		ID:          toolCallID,
		SessionID:   sessionID,
		Tool:        "read",
		Input:       "README.md",
		Output:      "ktx\n",
		ContentHash: dbpkg.ContentHash("ktx\n"),
		Timestamp:   "2026-06-18T12:00:00Z",
		EventType:   "tool_call",
	}); err != nil {
		t.Fatalf("PersistToolCall: %v", err)
	}
}

// readTestDB opens a per-test KTX_DB database. Mirrors writeTestDB.
func readTestDB(t *testing.T) *dbpkg.DB {
	t.Helper()
	path := os.Getenv("KTX_DB")
	if path == "" {
		t.Fatal("readTestDB requires KTX_DB to be set")
	}
	d, err := dbpkg.Open(path)
	if err != nil {
		t.Fatalf("dbpkg.Open(%q): %v", path, err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestRunReadWith(t *testing.T) {
	for name, output := range map[string]string{
		"one line":            "ktx\n",
		"empty":               "",
		"multi-line":          "first\n\n  indented\r\n\tlast\n",
		"no trailing newline": "first\nlast",
		"only newlines":       "\n\n",
		"JSON-looking":        `{"id":"x","output":"<b>\n&"}`,
		"unicode":             "界 \u2028 é\n",
		"invalid UTF-8":       "a\xff\xfe\x80b\n\xc3",
		"control bytes":       "nul\x00 bell\x07 \x1b[31mred\x1b[0m",
	} {
		t.Run("prints the original output: "+name, func(t *testing.T) {
			t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
			d := readTestDB(t)
			seedToolCall(t, d, "seededcallaaaaaa", "zyxwvutsrqponmlk")
			if err := d.PersistToolCall(&dbpkg.ToolCall{
				ID: "abcdefghijklmnop", SessionID: "zyxwvutsrqponmlk", Tool: "bash", Input: `{"command":"make"}`,
				Output: output, ContentHash: dbpkg.ContentHash(output), Timestamp: "2026-06-18T12:00:01Z", EventType: "tool_call",
			}); err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer
			code := runReadWith([]string{"abcdefghijklmnop"}, Options{Format: FormatJSON}, &stdout, &stderr)
			if code != ExitOK || stderr.Len() != 0 {
				t.Fatalf("exit code = %d, want %d (stderr=%q)", code, ExitOK, stderr.String())
			}
			if stdout.String() != output {
				t.Fatalf("stdout = %q, want the original %q", stdout.String(), output)
			}
		})
	}

	t.Run("session id exits 1 and names ktx get", func(t *testing.T) {
		t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
		d := readTestDB(t)
		seedToolCall(t, d, "abcdefghijklmnop", "zyxwvutsrqponmlk")

		var stdout, stderr bytes.Buffer
		code := runReadWith([]string{"zyxwvutsrqponmlk"}, Options{Format: FormatJSON}, &stdout, &stderr)
		if code != ExitUsage || stdout.Len() != 0 {
			t.Fatalf("exit code = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), `"code":"usage"`) || !strings.Contains(stderr.String(), "ktx get zyxwvutsrqponmlk") {
			t.Errorf("stderr = %q, want a usage error naming ktx get", stderr.String())
		}
	})

	t.Run("read missing id exits 2 (not-found)", func(t *testing.T) {
		t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
		readTestDB(t)

		var stdout, stderr bytes.Buffer
		code := runReadWith([]string{"abcdefghijklmnop"}, Options{Format: FormatJSON}, &stdout, &stderr)
		if code != ExitNotFound {
			t.Fatalf("exit code = %d, want %d (stderr=%q)", code, ExitNotFound, stderr.String())
		}
		if !strings.Contains(stderr.String(), `"code":"not-found"`) {
			t.Errorf("stderr missing not-found envelope: %q", stderr.String())
		}
	})

	t.Run("read with no id argument exits 1 (usage)", func(t *testing.T) {
		t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
		readTestDB(t)

		var stdout, stderr bytes.Buffer
		code := runReadWith(nil, Options{Format: FormatJSON}, &stdout, &stderr)
		if code != ExitUsage {
			t.Fatalf("exit code = %d, want %d (stderr=%q)", code, ExitUsage, stderr.String())
		}
		if !strings.Contains(stderr.String(), "missing required argument") {
			t.Errorf("stderr missing missing-argument message: %q", stderr.String())
		}
	})

	t.Run("read with --format flag exits 1 (I/O primitive)", func(t *testing.T) {
		// ktx read is a raw I/O primitive: it has no
		// --format flag at the subcommand level. The global --format
		// from the dispatcher is parsed but the subcommand does not
		// accept it; passing it as a subcommand arg is a usage
		// error. (The dispatcher's --format still routes correctly
		// for query commands; the test of that contract lives in
		// the read --format-text call path which is rejected.)
		t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
		readTestDB(t)

		var stdout, stderr bytes.Buffer
		code := runReadWith([]string{"--format", "text", "abcdefghijklmnop"}, Options{Format: FormatJSON}, &stdout, &stderr)
		if code != ExitUsage {
			t.Fatalf("exit code = %d, want %d (stderr=%q)", code, ExitUsage, stderr.String())
		}
	})
}

type persistThenFailWriter struct {
	database *dbpkg.DB
	record   *dbpkg.ToolCall
	writes   int
}

func (writer *persistThenFailWriter) Write(_ []byte) (int, error) {
	writer.writes++
	if err := writer.database.PersistToolCall(writer.record); err != nil {
		return 0, fmt.Errorf("persist while read output is being written: %w", err)
	}
	return 0, errors.New("injected read output failure")
}

func TestRunReadWithReleasesDatabaseBeforeOutputFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ktx.db")
	t.Setenv("KTX_DB", path)
	database := readTestDB(t)
	seedToolCall(t, database, "outputreadsrcaaa", "outputfailsessaa")

	writerDatabase, err := dbpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writerDatabase.Close()
	failing := &persistThenFailWriter{
		database: writerDatabase,
		record: &dbpkg.ToolCall{
			ID: "outputfailsrcaaa", SessionID: "outputfailsessaa", Tool: "bash",
			Input: "true", Output: "accepted", ContentHash: dbpkg.ContentHash("accepted"),
			Timestamp: "2026-08-11T00:00:00Z", EventType: "tool_call",
		},
	}
	var stderr bytes.Buffer
	if code := runReadWith([]string{"outputreadsrcaaa"}, Options{Format: FormatJSON}, failing, &stderr); code != ExitInternal {
		t.Fatalf("exit = %d, want %d; stderr=%q", code, ExitInternal, stderr.String())
	}
	if failing.writes != 1 {
		t.Fatalf("output writes = %d, want 1", failing.writes)
	}
	stored, err := writerDatabase.GetToolCall("outputfailsrcaaa")
	if err != nil {
		t.Fatalf("writer did not proceed during failed output: %v", err)
	}
	if stored.Output != "accepted" {
		t.Fatalf("stored output = %q, want accepted", stored.Output)
	}
}

func TestRunWithReadPreparesOlderAndRejectsNewerSchema(t *testing.T) {
	for _, test := range []struct {
		name        string
		version     int
		failureCode ErrorCode
		wantExit    int
	}{
		{name: "older schema is prepared", version: dbpkg.MaxSupportedSchema() - 1, failureCode: CodeNotFound, wantExit: ExitNotFound},
		{name: "newer schema requires a newer binary", version: dbpkg.MaxSupportedSchema() + 1, failureCode: CodeSchemaIncompatible, wantExit: ExitSchemaIncompatible},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "ktx.db")
			if test.version < dbpkg.MaxSupportedSchema() {
				seedDoctorDatabase(t, path, func(database *dbpkg.DB) {
					if _, err := database.DB().Exec(fmt.Sprintf("PRAGMA user_version = %d", test.version)); err != nil {
						t.Fatal(err)
					}
				})
			} else {
				seedSchemaVersion(t, path, test.version)
			}
			t.Setenv("KTX_DB", path)
			before := directorySnapshot(t, directory)

			var stdout, stderr bytes.Buffer
			if code := runWith([]string{"read", "abcdefghijklmnop"}, &stdout, &stderr); code != test.wantExit {
				t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, test.wantExit, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			var envelope struct {
				Error struct {
					Code ErrorCode `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
				t.Fatalf("decode error: %v\nstderr=%s", err, stderr.String())
			}
			if envelope.Error.Code != test.failureCode {
				t.Fatalf("error code = %q, want %q", envelope.Error.Code, test.failureCode)
			}
			if after := directorySnapshot(t, directory); test.version > dbpkg.MaxSupportedSchema() && !reflect.DeepEqual(after, before) {
				t.Fatalf("read changed schema storage:\nbefore=%#v\nafter=%#v", before, after)
			}
		})
	}
}
