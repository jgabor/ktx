package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/cli/testutil"
	dbpkg "github.com/jgabor/ktx/internal/db"
)

func stubOpencodeVersion(t *testing.T, version string) {
	t.Helper()
	original := opencodeVersion
	t.Cleanup(func() { opencodeVersion = original })
	opencodeVersion = func(string) string { return version }
}

func TestPrepareOpencodeRun(t *testing.T) {
	folder := t.TempDir()
	const added = "running OpenCode with --standalone"
	for _, test := range []struct {
		name, version string
		args, want    []string
		label, notice string
	}{
		{"OpenCode 1", "1.18.5", []string{"run", "hi"}, []string{"run", "hi"}, "1.18.5", ""},
		{"later OpenCode 1", "1.19.6", []string{"run", "hi"}, []string{"run", "hi"}, "1.18.5", ""},
		{"no version", "", []string{"run", "hi"}, []string{"run", "hi"}, "1.18.5", ""},
		{"run", "2.6.7", []string{"run", "--format", "json", "hi"}, []string{"run", "--standalone", "--format", "json", "hi"}, "2.6.7", added},
		{"mini", "2.6.7", []string{"mini"}, []string{"mini", "--standalone"}, "2.6.7", added},
		{"interface", "2.6.7", nil, []string{"--standalone"}, "2.6.7", added},
		{"interface with flags", "2.6.7", []string{"--continue"}, []string{"--standalone", "--continue"}, "2.6.7", added},
		{"interface in a folder", "2.6.7", []string{folder}, []string{"--standalone", folder}, "2.6.7", added},
		{"already standalone", "2.6.7", []string{"--standalone", "run", "hi"}, []string{"--standalone", "run", "hi"}, "2.6.7", ""},
		{"message that names the flag", "2.6.7", []string{"run", "--", "--standalone"}, []string{"run", "--standalone", "--", "--standalone"}, "2.6.7", added},
		{"another server", "2.6.7", []string{"run", "--server=http://x", "hi"}, []string{"run", "--server=http://x", "hi"}, "2.6.7", "--server uses an OpenCode server ktx did not start"},
		{"management command", "2.6.7", []string{"service", "status"}, []string{"service", "status"}, "2.6.7", ""},
		{"unsupported OpenCode 2", "2.5.0", []string{"service", "status"}, []string{"service", "status"}, "", "OpenCode 2.5.0 is not supported"},
		{"development build", "0.0.0-dev-1", []string{"run"}, []string{"run", "--standalone"}, "", "OpenCode 0.0.0-dev-1 is not supported"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubOpencodeVersion(t, test.version)
			given := slices.Clone(test.args)
			var stderr bytes.Buffer
			got, label := prepareOpencodeRun("opencode", given, &stderr)
			if !slices.Equal(got, test.want) || label != test.label {
				t.Errorf("args = %q, label = %q; want %q, %q", got, label, test.want, test.label)
			}
			if !slices.Equal(given, test.args) {
				t.Errorf("the caller's arguments changed to %q", given)
			}
			if (test.notice == "") != (stderr.Len() == 0) || !strings.Contains(stderr.String(), test.notice) {
				t.Errorf("stderr = %q, want %q", stderr.String(), test.notice)
			}
		})
	}
}

func TestOpencodeVersionReadsBothFormats(t *testing.T) {
	dir := t.TempDir()
	for output, want := range map[string]string{
		"1.18.5": "1.18.5", "opencode v2.6.7": "2.6.7", "opencode v0.0.0-dev-1": "0.0.0-dev-1", `{"type":"text"}`: "", "": "",
	} {
		agent := filepath.Join(dir, "opencode")
		if err := os.WriteFile(agent, []byte("#!/bin/sh\necho '"+output+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := opencodeVersion(agent); got != want {
			t.Errorf("opencodeVersion for %q = %q, want %q", output, got, want)
		}
	}
	if got := opencodeVersion(filepath.Join(dir, "missing")); got != "" {
		t.Errorf("missing agent = %q", got)
	}
}

func TestExecuteRunRecordsOpenCode2StepsWithTheirVersion(t *testing.T) {
	testutil.WithTempXDG(t)
	stubOpencodeVersion(t, "2.6.7")
	original := runCmd
	t.Cleanup(func() { runCmd = original })
	const step = `{"type":"step_finish","timestamp":1,"sessionID":"ses_1","part":{"id":"prt_1","sessionID":"ses_1","messageID":"msg_1","type":"step-finish","reason":"stop","cost":0,"tokens":{"input":40,"output":7,"reasoning":0,"cache":{"read":60,"write":0}}}}`
	var args []string
	runCmd = func(ctx context.Context, _ string, given ...string) *exec.Cmd {
		args = given
		return exec.CommandContext(ctx, "/bin/echo", step)
	}
	var stdout, stderr bytes.Buffer
	if code := executeRun("opencode", []string{"opencode", "run", "hi"}, runOptions{Format: FormatJSON, Quiet: true}, &stdout, &stderr); code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if want := []string{"run", "--standalone", "hi"}; !slices.Equal(args, want) {
		t.Fatalf("args = %q, want %q", args, want)
	}
	d, err := dbpkg.Open(os.Getenv("KTX_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var version, source string
	if err := d.DB().QueryRow(`SELECT runtime_version, source FROM session_telemetry`).Scan(&version, &source); err != nil {
		t.Fatal(err)
	}
	if version != "2.6.7" || source != "wrapper_stream" {
		t.Fatalf("step = %s from %s", version, source)
	}
}
