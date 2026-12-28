package experiment

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type resourceProbeExecutor struct {
	t     *testing.T
	calls int
}

type noisyBuildExecutor struct {
	t    *testing.T
	fake fakeExecutor
}

func (e *noisyBuildExecutor) Run(ctx context.Context, command Command) (CommandResult, error) {
	if command.Args[1] == "build" {
		if command.Timeout != time.Second || command.Grace != time.Millisecond {
			e.t.Errorf("build did not inherit resource options: %+v", command)
		}
		_, _ = io.WriteString(command.Stdout, strings.Repeat("o", 128<<10))
		_, _ = io.WriteString(command.Stderr, strings.Repeat("e", 128<<10))
		return CommandResult{}, nil
	}
	return e.fake.Run(ctx, command)
}

func TestPreflightNoisyBuildSuccess(t *testing.T) {
	var diagnostics bytes.Buffer
	runner := &Runner{Executor: &noisyBuildExecutor{t: t}, Diagnostics: &diagnostics}
	report, _, err := runner.preflightPrepared(context.Background(), CompareOptions{DockerBin: "docker", Image: "fake", RepoRoot: filepath.Join("..", ".."), BuildImage: true, AttemptTimeout: time.Second, TerminationGrace: time.Millisecond})
	if err != nil || !report.Eligible {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if diagnostics.Len() > 70<<10 || !strings.Contains(diagnostics.String(), "[diagnostics truncated]") {
		t.Fatalf("build diagnostic length=%d", diagnostics.Len())
	}
}

func TestPreflightHungNoisyCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake-docker")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncase \"$1\" in\nimage) printf image-id;;\nrm) exit 0;;\nrun) while :; do printf 'noisy diagnostics................................................................' >&2; done;;\nesac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{Executor: OSExecutor{}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	_, _, err := runner.inspectBenchmarkRuntime(ctx, CompareOptions{DockerBin: path, Image: "fake", AttemptTimeout: 100 * time.Millisecond, TerminationGrace: 10 * time.Millisecond})
	if err == nil || len(err.Error()) > 70<<10 {
		t.Fatalf("err=%v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("probe took %s; configured timeout was not enforced", elapsed)
	}
}

func TestOutputNoisyFailureAndSuccess(t *testing.T) {
	runner := &Runner{Executor: OSExecutor{}}
	for _, exit := range []string{"0", "7"} {
		output, err := runner.output(context.Background(), Command{Args: []string{"sh", "-c", "printf success; i=0; while [ $i -lt 2000 ]; do printf '%0100d' 0 >&2; i=$((i+1)); done; exit " + exit}, Timeout: time.Second, Grace: 10 * time.Millisecond})
		if exit == "0" {
			if err != nil || output != "success" {
				t.Fatalf("output=%q err=%v", output, err)
			}
		} else if err == nil || len(err.Error()) > 70<<10 || !strings.Contains(err.Error(), "[diagnostics truncated]") {
			t.Fatalf("unexpected failure diagnostic: %v", err)
		}
	}
}

func TestDiagnosticLimitConcurrentDrain(t *testing.T) {
	var out bytes.Buffer
	w := newDiagnosticLimit(&out)
	done := make(chan struct{}, 2)
	for range 2 {
		go func() {
			defer func() { done <- struct{}{} }()
			p := bytes.Repeat([]byte("x"), 128<<10)
			if n, err := w.Write(p); n != len(p) || err != nil {
				t.Errorf("n=%d err=%v", n, err)
			}
		}()
	}
	<-done
	<-done
	if out.Len() != (64<<10)+len("\n[diagnostics truncated]\n") || strings.Count(out.String(), "[diagnostics truncated]") != 1 {
		t.Fatalf("diagnostics length=%d", out.Len())
	}
}

func (e *resourceProbeExecutor) Run(_ context.Context, command Command) (CommandResult, error) {
	e.calls++
	if command.Timeout <= 0 || command.Grace <= 0 {
		e.t.Errorf("unbounded command: %v timeout=%s grace=%s", command.Args, command.Timeout, command.Grace)
	}
	if e.calls == 1 {
		_, _ = io.WriteString(command.Stdout, testImageID)
		return CommandResult{}, nil
	}
	if command.Args[1] == "rm" {
		return CommandResult{}, nil
	}
	_, _ = io.WriteString(command.Stderr, strings.Repeat("x", 2<<20))
	return CommandResult{ExitCode: 1}, nil
}

func TestPreflightProbeResources(t *testing.T) {
	executor := &resourceProbeExecutor{t: t}
	runner := &Runner{Executor: executor}
	_, _, err := runner.inspectBenchmarkRuntime(context.Background(), CompareOptions{DockerBin: "fake-docker", Image: "fake", AttemptTimeout: time.Second, TerminationGrace: time.Millisecond})
	if err == nil {
		t.Fatal("expected failed capability probe")
	}
	if len(err.Error()) > 70<<10 {
		t.Fatalf("diagnostic retained %d bytes", len(err.Error()))
	}
	if executor.calls != 3 {
		t.Fatalf("calls=%d", executor.calls)
	}
}

// failingProbe fails one preflight command and lets fakeExecutor answer the rest.
func failingProbe(program, stderr string) CommandExecutor {
	fake := &fakeExecutor{}
	return responseExecutor(func(ctx context.Context, command Command) (CommandResult, error) {
		if command.Args[0] == program {
			_, err := io.WriteString(command.Stderr, stderr)
			return CommandResult{ExitCode: 1}, err
		}
		return fake.Run(ctx, command)
	})
}

func TestPreflightShowsUnavailableCause(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, program, stderr, reason, want string }{
		{"plugin source", "git", "fatal: not a git repository", "plugin_source_unavailable", "fatal: not a git repository"},
		{"image", "docker", "Error: No such image: fake", "image_capability_unavailable", "Error: No such image: fake"},
		{"noisy image", "docker", "\x1b[31mred\r" + strings.Repeat("x", 128<<10), "image_capability_unavailable", "[31mred"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateExecutionIdentityTest(t)
			var diagnostics bytes.Buffer
			runner := &Runner{Executor: failingProbe(tc.program, tc.stderr), Diagnostics: &diagnostics}
			dataDir := filepath.Join(t.TempDir(), "experiments")
			options := CompareOptions{DockerBin: "docker", Image: "fake", RepoRoot: repo, DataDir: dataDir, ExperimentID: "cause", Model: "openai/test", RegisteredInputs: true, MethodologyPath: "prompt-cache-token-hit-rate", Task: Task{ID: "test", Prompt: "test", ExpectedOutput: stringPointer("done")}}

			report, err := runner.Preflight(context.Background(), options)
			if err != nil || report.Eligible || strings.Join(report.Reasons, ",") != tc.reason {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			encoded, err := json.Marshal(report)
			if err != nil || strings.Contains(string(encoded), tc.want) || strings.Contains(string(encoded), "cause") {
				t.Fatalf("report JSON carries the cause: %s %v", encoded, err)
			}
			_, _, code, err := runner.Compare(context.Background(), options)
			if err == nil || code != 2 {
				t.Fatalf("code=%d err=%v", code, err)
			}
			for surface, text := range map[string]string{"preflight diagnostics": diagnostics.String(), "compare error": err.Error()} {
				if !strings.Contains(text, tc.reason+": ") || !strings.Contains(text, tc.want) {
					t.Errorf("%s hides the cause: %.300q", surface, text)
				}
				if len(text) > 5<<10 || strings.ContainsAny(text, "\x1b\r") {
					t.Errorf("%s is unbounded or has control characters: %d bytes", surface, len(text))
				}
			}
			if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
				t.Errorf("failed preflight created experiment data: %v", err)
			}
		})
	}
}

func TestPreflightShowsInputCause(t *testing.T) {
	const secret = "sk-synthetic-credential"
	root := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	valid := write("valid.toml", "")
	pricing := write("pricing.json", `{"provider":"other","model":"test"}`)
	runtimeConfig := func(name, content string) CompareOptions {
		return CompareOptions{RuntimeConfig: write(name, content)}
	}
	for _, tc := range []struct {
		name, reason, want string
		options            CompareOptions
	}{
		{"runtime key", "runtime_config_invalid", "key.json: unsupported or duplicate key", runtimeConfig("key.json", `{"`+secret+`":1}`)},
		{"runtime value type", "runtime_config_invalid", "type.json: a value has the wrong type", runtimeConfig("type.json", `{"provider":"`+secret+`"}`)},
		{"runtime syntax", "runtime_config_invalid", "syntax.json: not valid JSON", runtimeConfig("syntax.json", `{"provider":`+secret)},
		{"runtime truncated", "runtime_config_invalid", "short.json: not valid JSON", runtimeConfig("short.json", `{"provider":{"`+secret+`":`)},
		{"runtime trailing", "runtime_config_invalid", "tail.json: unsupported or duplicate key, or extra content", runtimeConfig("tail.json", `{} "`+secret+`"`)},
		{"runtime reference", "runtime_config_invalid", "ref.json: runtime configuration cannot contain env or file references", runtimeConfig("ref.json", `{"provider":"{env:`+secret+`}"}`)},
		{"runtime missing", "runtime_config_invalid", "absent.json: no such file", CompareOptions{RuntimeConfig: filepath.Join(root, "absent.json")}},
		{"pipeline", "pipeline_config_invalid", "broken.toml: toml: ", CompareOptions{PricingSnapshot: pricing, BaselineConfig: valid, CandidateConfig: write("broken.toml", "[")}},
		{"pricing", "pricing_snapshot_mismatch", "pricing.json: pricing snapshot provider/model does not match", CompareOptions{PricingSnapshot: pricing, BaselineConfig: valid, CandidateConfig: valid}},
		{"build source", "local_source_unavailable", "no such file", CompareOptions{BuildImage: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.options.Model, tc.options.RepoRoot = "openai/test", root
			report, _, err := (&Runner{Executor: &forbiddenExecutor{}}).preflightPrepared(context.Background(), tc.options)
			if err != nil || strings.Join(report.Reasons, ",") != tc.reason {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			if got := report.failure(); !strings.HasPrefix(got, tc.reason+": ") || !strings.Contains(got, tc.want) || strings.Contains(got, secret) || strings.Contains(got, "synthetic") {
				t.Fatalf("failure = %q, want %q and no file content", got, tc.want)
			}
		})
	}
}
