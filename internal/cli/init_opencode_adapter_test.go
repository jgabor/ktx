package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/telemetry"
	telemetryopencode "github.com/jgabor/ktx/internal/telemetry/opencode"
	"github.com/jgabor/ktx/internal/testjs"
)

func TestInitAndTelemetryHelpDocumentOpenCodeIntegration(t *testing.T) {
	var initHelp bytes.Buffer
	printInitHelp(&initHelp)
	for _, want := range []string{
		"`opencode plugin add @jgabor/ktx@<version>`",
		"replaces the older pin",
		"installs the unpinned @jgabor/ktx",
		"If npm has no @jgabor/ktx for this release yet, use `mage install` from a",
		"records finished model steps",
		"compresses tool results",
		"KTX_SESSION_ID",
		"preventing duplicate evidence",
		opencodeTelemetryEvidence,
		opencodeTelemetryClaimBoundary,
		opencodeTroubleshooting,
	} {
		if !strings.Contains(initHelp.String(), want) {
			t.Errorf("init help missing %q", want)
		}
	}

	var telemetryHelp bytes.Buffer
	printTelemetryHelp(&telemetryHelp)
	for _, want := range []string{opencodeTelemetryEvidence, opencodeTelemetryClaimBoundary} {
		if !strings.Contains(telemetryHelp.String(), want) {
			t.Errorf("telemetry help missing %q", want)
		}
	}
}

func TestOpenCodePluginDoesNotKillCallbacks(t *testing.T) {
	plugin := testjs.OpenCodeServer(t)
	// Ordinary callbacks must also avoid binary hashing and identity subprocesses.
	for _, forbidden := range []string{
		"proc.kill()", "child.kill(", "ktx command timed out", "Promise.race",
		"binary-capabilities", "createHash", "readFile(canonical)", "--expect-runtime-sha256",
	} {
		if strings.Contains(plugin, forbidden) {
			t.Errorf("OpenCode plugin contains %q", forbidden)
		}
	}
}

func TestOpencodePluginEventAndToolIntegration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test fixture uses a POSIX shell executable")
	}
	node := testjs.Runtime(t, "node", false)

	dir := t.TempDir()
	testjs.WriteModulePackage(t, dir)
	testjs.WriteOpenCodePlugins(t, dir)
	load := `import plugin from ` + strconv.Quote(filepath.Join(dir, "server.ts")) + `
import host from ` + strconv.Quote(filepath.Join(dir, "host.ts")) + `
`
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeKtx := `#!/bin/sh
if [ "$1 $2" = "db path" ]; then
  [ -z "$KTX_TEST_PATH_LOG" ] || printf 'db-path\n' >> "$KTX_TEST_PATH_LOG"
  printf '%s\n' "${KTX_TEST_DB_PATH:-$PWD/ktx.db}"
  exit 0
fi
IFS= read -r payload || :
printf '%s\t%s\n' "$*" "$payload" >> "$KTX_TEST_LOG"
if [ "$1" = "hook" ] || [ "$1 $2" = "telemetry record" ]; then
  case "$KTX_TEST_SCHEMA_MODE" in
    valid)
      path=$0
      schema_actual=${KTX_TEST_SCHEMA_ACTUAL:-10}
      case "$KTX_TEST_FINGERPRINT_CASE" in
        observed-race)
          marker="$KTX_TEST_LOG.observed-race"
          if [ ! -f "$marker" ]; then
            schema_actual=10
            printf 'changed after schema 10 observation' > "$KTX_TEST_DB_PATH"
            : > "$marker"
          else
            schema_actual=11
          fi ;;
        probe-pre-failure)
          [ -e "$KTX_TEST_DB_PATH" ] || printf 'created during invocation' > "$KTX_TEST_DB_PATH" ;;
        probe-post-failure)
          rm -f "$KTX_TEST_DB_PATH" "$KTX_TEST_DB_PATH-wal" "$KTX_TEST_DB_PATH-shm" ;;
        probe-mismatch)
          printf x >> "$KTX_TEST_DB_PATH" ;;
      esac
      schema_max=${KTX_TEST_SCHEMA_MAX:-9}
      printf '{"error":{"code":"schema-incompatible","message":"schema too new","actual_schema":%s,"maximum_schema":%s,"database_path":"%s","executable_path":"%s","correction":"install a newer binary"}}\n' "$schema_actual" "$schema_max" "$KTX_TEST_DB_PATH" "$path" >&2
      exit 5 ;;
    malformed) printf '{"error":{"code":"schema-incompatible"}}\n' >&2; exit 5 ;;
    unavailable)
      path=$0
      printf '{"error":{"code":"database-unavailable","message":"database unavailable","database_path":"%s","executable_path":"%s","failure_class":"sqlite-lock-exhaustion","operation_phase":"source","elapsed_wait_nanoseconds":123,"correction":"retry","payload":"secret payload","sql":"SELECT secret","driver_text":"database is locked"}}\n' "$KTX_TEST_DB_PATH" "$path" >&2
      exit 4 ;;
    other) printf 'ordinary failure\n' >&2; exit 7 ;;
  esac
fi
if [ "$1" = "telemetry" ] && [ "$KTX_TEST_TELEMETRY_FAIL" = "1" ]; then
  printf 'telemetry unavailable\n' >&2
  exit 8
fi
if [ "$1 $2" = "telemetry record" ]; then
  printf '%s' "$payload" | ` + strconv.Quote(node) + ` ` + testjs.DisableExperimentalWarning + ` --input-type=module -e 'import {text} from "node:stream/consumers"; const o=JSON.parse(await text(process.stdin)); o.provider ??= null; o.model ??= null; o.runtime="opencode"; o.runtime_version=o.opencode_version; o.source="event_hook"; console.log(JSON.stringify({schema:"ktx.telemetry-ack.v1",ok:true,durable:true,observation:o}))'
  exit $?
fi
if [ "$1" = "hook" ]; then
  if [ -n "$KTX_TEST_ENVELOPE" ]; then printf '%s\n' "$KTX_TEST_ENVELOPE"; exit 0; fi
  if [ "$KTX_TEST_HOOK_FAIL" = "1" ]; then
    printf 'hook unavailable\n' >&2
    exit 7
  fi
  printf '{"output":"compressed tool output","compressed_id":"artifactabcdefgh","source_id":"sourceabcdefghij","ktx_session_id":"aaaaaaaaaaaaaaaa","runtime_session_id":"ses_1","call_id":"call_1"}\n'
fi
`
	if err := os.WriteFile(filepath.Join(binDir, "ktx"), []byte(fakeKtx), 0o755); err != nil {
		t.Fatal(err)
	}

	driverPath := filepath.Join(dir, "driver.ts")
	driver := load + `
const hooks = await host(plugin)
if (process.env.KTX_TEST_PATH_AFTER_LOAD) process.env.PATH = process.env.KTX_TEST_PATH_AFTER_LOAD
if (process.env.KTX_TEST_ENVELOPE) {
  let output = "original tool output", rejected = false
  try { output = await hooks.tool(output) } catch (e) { rejected = true; console.error(String(e)) }
  console.log(JSON.stringify({output, rejected}))
  process.exit(0)
}
const ended = (n: number, measurements: object) => ({id:"evt_"+n,type:"session.step.ended",location:{directory:"/project"},data:{sessionID:"ses_1",assistantMessageID:"msg_"+n,finish:"stop",...measurements}})
const steps = [
  ended(1, {cost:0,tokens:{input:116,output:3,reasoning:2,cache:{read:15232,write:0}}}),
  ended(2, {cost:1.25,tokens:{input:8,output:5,reasoning:0,cache:{read:0,write:4}}}),
  ended(3, {cost:null,tokens:{input:0,output:"bad",cache:{read:null,write:4}}}),
  ended(4, {cost:0,tokens:[]}),
  ended(5, {cost:0,tokens:{input:1,output:2,reasoning:3,cache:[]}}),
  ended(6, {cost:Number.POSITIVE_INFINITY,tokens:{input:-1,output:1.5,reasoning:0,cache:{read:"bad",write:0}}}),
  {id:"evt_7",type:"session.step.ended",data:{}},
]
const before = JSON.stringify(steps)
await hooks.emit({id:"evt_0",type:"session.step.started",data:{sessionID:"ses_1",assistantMessageID:"msg_1",model:{providerID:"openai",id:"gpt-5"}}}, ...steps)
if (JSON.stringify(steps) !== before) throw new Error("the plugin changed the events")
const output = await hooks.tool("original tool output")
await hooks.cleanup()
console.log(JSON.stringify({output}))
`
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(t *testing.T, extraEnv ...string) (map[string]any, []string, string) {
		t.Helper()
		logPath := filepath.Join(t.TempDir(), "calls.log")
		cmd := exec.Command(node, testjs.DisableExperimentalWarning, driverPath)
		cmd.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "KTX_TEST_LOG="+logPath)
		cmd.Env = append(cmd.Env, extraEnv...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("node adapter driver: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
		var output map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &output); err != nil {
			t.Fatalf("driver output: %v: %q", err, stdout.String())
		}
		data, err := os.ReadFile(logPath)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		var calls []string
		if len(data) > 0 {
			calls = strings.Split(strings.TrimSpace(string(data)), "\n")
		}
		return output, calls, stderr.String()
	}

	t.Run("response envelopes", func(t *testing.T) {
		environment := func(t *testing.T, required bool, response string) []string {
			t.Helper()
			root := t.TempDir()
			env := []string{"KTX_TEST_ENVELOPE=" + response, "KTX_SESSION_ID=", "KTX_COLLECTION_ID=", "KTX_BENCH_SESSION_ID=", "KTX_BENCH_EVENT_INTERVAL_ID="}
			for _, key := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "TMPDIR"} {
				path := filepath.Join(root, key)
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				env = append(env, key+"="+path)
			}
			if required {
				env = append(env, "KTX_BENCH_SESSION_ID=aaaaaaaaaaaaaaaa", "KTX_BENCH_EVENT_INTERVAL_ID=bbbbbbbbbbbbbbbb")
			}
			return env
		}
		valid := map[string]any{"output": "replacement", "source_id": "sourceabcdefghij", "compressed_id": "artifactabcdefgh", "ktx_session_id": "aaaaaaaaaaaaaaaa", "runtime_session_id": "ses_1", "call_id": "call_1"}
		cases := map[string]string{"invalid-json": "{", "null": "null", "array": "[]", "object": "{}", "scalar": "true"}
		for _, field := range []string{"output", "source_id", "compressed_id", "ktx_session_id", "runtime_session_id", "call_id", "recovery_cue"} {
			for _, value := range []any{nil, false, 7, []any{}, map[string]any{}} {
				if field == "compressed_id" && value == nil || field == "recovery_cue" && value == false {
					continue
				}
				candidate := make(map[string]any)
				for k, v := range valid {
					candidate[k] = v
				}
				candidate[field] = value
				data, _ := json.Marshal(candidate)
				cases[fmt.Sprintf("%s-%T", field, value)] = string(data)
			}
		}
		for _, field := range []string{"output", "source_id", "compressed_id"} {
			candidate := make(map[string]any)
			for k, v := range valid {
				if k != field {
					candidate[k] = v
				}
			}
			data, _ := json.Marshal(candidate)
			cases["missing-"+field] = string(data)
		}
		for _, field := range []string{"source_id", "compressed_id", "ktx_session_id"} {
			for _, id := range []string{"", "short", "AAAAAAAAAAAAAAAA", "aaaaaaaaaaaaaaa1", "aaaaaaaaaaaaaaaa\n"} {
				candidate := make(map[string]any)
				for k, v := range valid {
					candidate[k] = v
				}
				candidate[field] = id
				data, _ := json.Marshal(candidate)
				cases[field+"-"+strconv.Quote(id)] = string(data)
			}
		}
		cases["cue-without-artifact"] = `{"output":"replacement","source_id":"sourceabcdefghij","compressed_id":null,"ktx_session_id":"aaaaaaaaaaaaaaaa","runtime_session_id":"ses_1","call_id":"call_1","recovery_cue":true}`
		for _, required := range []bool{false, true} {
			for name, response := range cases {
				t.Run(fmt.Sprintf("required=%t/%s", required, name), func(t *testing.T) {
					env := environment(t, required, response)
					output, calls, stderr := run(t, env...)
					if output["output"] != "original tool output" || output["rejected"] != required || stderr == "" {
						t.Fatalf("output=%#v stderr=%q", output, stderr)
					}
					for _, call := range calls {
						if strings.HasPrefix(call, "telemetry cue-delivered") {
							t.Fatal("malformed envelope acknowledged a cue")
						}
					}
				})
			}
			for _, replacement := range []string{"", "replacement"} {
				for _, compressed := range []any{nil, "artifactabcdefgh"} {
					t.Run(fmt.Sprintf("valid/required=%t/output=%q/compressed=%v", required, replacement, compressed), func(t *testing.T) {
						candidate := make(map[string]any)
						for k, v := range valid {
							candidate[k] = v
						}
						candidate["output"], candidate["compressed_id"], candidate["future_field"] = replacement, compressed, map[string]any{"ignored": true}
						if !required {
							delete(candidate, "ktx_session_id")
							delete(candidate, "runtime_session_id")
							delete(candidate, "call_id")
						}
						data, _ := json.Marshal(candidate)
						env := environment(t, required, string(data))
						output, _, stderr := run(t, env...)
						if output["output"] != replacement || output["rejected"] != false || stderr != "" {
							t.Fatalf("output=%#v stderr=%q", output, stderr)
						}
					})
				}
			}
		}
	})

	t.Run("unwrapped session records accepted events and preserves hook behavior", func(t *testing.T) {
		output, calls, _ := run(t)
		if output["output"] != "compressed tool output" {
			t.Fatalf("tool output = %#v", output)
		}
		if len(calls) != 7 {
			t.Fatalf("calls = %q, want six telemetry records and one tool hook", calls)
		}
		var observations []map[string]any
		for ordinal, call := range calls[:6] {
			fields := strings.SplitN(call, "\t", 2)
			if len(fields) != 2 || fields[0] != "telemetry record --ack" {
				t.Fatalf("telemetry call = %q", call)
			}
			var observation map[string]any
			if err := json.Unmarshal([]byte(fields[1]), &observation); err != nil {
				t.Fatalf("telemetry payload: %v", err)
			}
			if observation["ordinal"] != float64(ordinal+1) {
				t.Fatalf("ordinal = %#v, want %d", observation["ordinal"], ordinal+1)
			}
			observations = append(observations, observation)
		}
		assertGeneratedMeasurementStates(t, observations[2], map[string]string{
			"cost": "unknown", "input": "measured", "output": "malformed", "reasoning": "unknown", "cache_read": "unknown", "cache_write": "measured",
		})
		assertGeneratedMeasurementStates(t, observations[3], map[string]string{
			"cost": "measured", "input": "malformed", "output": "malformed", "reasoning": "malformed", "cache_read": "malformed", "cache_write": "malformed",
		})
		assertGeneratedMeasurementStates(t, observations[4], map[string]string{
			"cost": "measured", "input": "measured", "output": "measured", "reasoning": "measured", "cache_read": "malformed", "cache_write": "malformed",
		})
		assertGeneratedMeasurementStates(t, observations[5], map[string]string{
			"cost": "malformed", "input": "malformed", "output": "malformed", "reasoning": "measured", "cache_read": "malformed", "cache_write": "measured",
		})
		wrapperCases := []string{
			`{"type":"step_finish","part":{"id":"prt_3","sessionID":"ses_1","messageID":"msg_3","type":"step-finish","reason":"stop","cost":null,"tokens":{"input":0,"output":"bad","cache":{"read":null,"write":4}}}}`,
			`{"type":"step_finish","part":{"id":"prt_4","sessionID":"ses_1","messageID":"msg_4","type":"step-finish","reason":"stop","cost":0,"tokens":[]}}`,
			`{"type":"step_finish","part":{"id":"prt_5","sessionID":"ses_1","messageID":"msg_5","type":"step-finish","reason":"stop","cost":0,"tokens":{"input":1,"output":2,"reasoning":3,"cache":[]}}}`,
			`{"type":"step_finish","part":{"id":"prt_6","sessionID":"ses_1","messageID":"msg_6","type":"step-finish","reason":"stop","cost":"bad","tokens":{"input":-1,"output":1.5,"reasoning":0,"cache":{"read":"bad","write":0}}}}`,
		}
		for i, payload := range wrapperCases {
			canonical, err := telemetryopencode.DecodeStreamModelStep([]byte(payload))
			if err != nil {
				t.Fatalf("canonical wrapper case %d: %v", i, err)
			}
			if got, want := generatedMeasurementStates(observations[i+2]), canonicalMeasurementStates(canonical); !reflect.DeepEqual(got, want) {
				t.Errorf("generated/wrapper states differ for case %d: got %v want %v", i, got, want)
			}
		}
		if !strings.HasPrefix(calls[6], "hook\t") {
			t.Fatalf("tool call = %q", calls[6])
		}
	})

	t.Run("resolved candidate stays pinned after PATH changes", func(t *testing.T) {
		otherBin := t.TempDir()
		if err := os.WriteFile(filepath.Join(otherBin, "ktx"), []byte("#!/bin/sh\nprintf 'PATH drift selected\\n' >&2\nexit 99\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		output, calls, stderr := run(t, "KTX_TEST_PATH_AFTER_LOAD="+otherBin)
		if output["output"] != "compressed tool output" || len(calls) != 7 || strings.Contains(stderr, "PATH drift selected") {
			t.Fatalf("output=%#v calls=%q stderr=%q", output, calls, stderr)
		}
	})

	containmentDriverPath := filepath.Join(dir, "containment-driver.ts")
	containmentDriver := load + `
import {writeFile} from "node:fs/promises"
const invoke = async (hooks: any) => {
  let output = "original tool output", rejected = false, rejection = ""
  try { output = await hooks.tool(output) } catch (error) { rejected = true; rejection = String(error) }
  return {output, rejected, rejection}
}
const load = () => host(plugin)
const scenario = process.env.KTX_TEST_CONTAINMENT
const results: any[] = []
if (scenario === "restart") {
  results.push(await invoke(await load()))
  results.push(await invoke(await load()))
} else {
  const hooks: any = await load()
  if (scenario === "concurrent") {
    results.push(...await Promise.all([invoke(hooks), invoke(hooks)]))
  } else {
    results.push(await invoke(hooks))
    if (scenario === "cross-callback") {
      await hooks.emit({id:"evt_1",type:"session.step.ended",data:{sessionID:"ses_1",assistantMessageID:"msg_1",finish:"stop",cost:0,tokens:{input:1,output:1,reasoning:0,cache:{read:0,write:0}}}})
      await hooks.cleanup()
    } else {
      if (scenario === "distinct") {
        process.env.KTX_TEST_DB_PATH = process.env.KTX_TEST_DB_PATH_2
        process.env.KTX_DB = process.env.KTX_TEST_DB_PATH_2
        process.env.KTX_TEST_SCHEMA_ACTUAL = "10"
      } else if (scenario === "same-path-database") {
        await writeFile(process.env.KTX_TEST_DB_PATH!, "changed database metadata")
        process.env.KTX_TEST_SCHEMA_ACTUAL = "11"
      } else if (scenario === "same-path-symlink") {
        await writeFile(process.env.KTX_TEST_DB_PATH!, "changed symlink target metadata")
        process.env.KTX_TEST_SCHEMA_ACTUAL = "11"
      } else if (scenario === "same-path-wal") {
        await writeFile(process.env.KTX_TEST_DB_PATH! + "-wal", "new wal metadata")
        process.env.KTX_TEST_SCHEMA_ACTUAL = "11"
      } else if (scenario?.startsWith("windows-")) {
        const variable = scenario.slice("windows-".length).toUpperCase()
        process.env[variable] = (process.env[variable] || "") + "-changed"
        process.env.KTX_TEST_DB_PATH = process.env.KTX_TEST_DB_PATH_2
        await writeFile(process.env.KTX_TEST_DB_PATH!, "second database")
      }
      results.push(await invoke(hooks))
      if (scenario === "same-path-database" || scenario === "same-path-symlink" || scenario === "same-path-wal" ||
          scenario === "observed-race" || scenario?.startsWith("probe-")) {
        results.push(await invoke(hooks))
      }
    }
  }
}
console.log(JSON.stringify(results))
`
	if err := os.WriteFile(containmentDriverPath, []byte(containmentDriver), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("schema incompatibility containment", func(t *testing.T) {
		for _, test := range []struct {
			name            string
			scenario        string
			mode            string
			required        bool
			wantCalls       int
			wantPathCalls   int
			wantDiagnostics int
			wantRejected    bool
			wantDeepEqual   bool
		}{
			{name: "identical ordinary callbacks", scenario: "repeat", mode: "valid", wantCalls: 1, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "concurrent ordinary callbacks", scenario: "concurrent", mode: "valid", wantCalls: 1, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "later telemetry callback", scenario: "cross-callback", mode: "valid", wantCalls: 1, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "new plugin instance", scenario: "restart", mode: "valid", wantCalls: 2, wantPathCalls: 2, wantDiagnostics: 2},
			{name: "distinct database and schema", scenario: "distinct", mode: "valid", wantCalls: 2, wantPathCalls: 2, wantDiagnostics: 2},
			{name: "same path database metadata change", scenario: "same-path-database", mode: "valid", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "same path symlink target metadata change", scenario: "same-path-symlink", mode: "valid", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "same path wal metadata change", scenario: "same-path-wal", mode: "valid", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "metadata changes after observed schema", scenario: "observed-race", mode: "valid", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2, wantDeepEqual: true},
			{name: "pre invocation fingerprint failure", scenario: "probe-pre-failure", mode: "valid", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "post invocation fingerprint failure", scenario: "probe-post-failure", mode: "valid", wantCalls: 3, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "pre post fingerprint mismatch", scenario: "probe-mismatch", mode: "valid", wantCalls: 3, wantPathCalls: 1, wantDiagnostics: 1},
			{name: "USERPROFILE path change", scenario: "windows-userprofile", mode: "valid", wantCalls: 2, wantPathCalls: 2, wantDiagnostics: 2},
			{name: "HOMEDRIVE path change", scenario: "windows-homedrive", mode: "valid", wantCalls: 2, wantPathCalls: 2, wantDiagnostics: 2},
			{name: "HOMEPATH path change", scenario: "windows-homepath", mode: "valid", wantCalls: 2, wantPathCalls: 2, wantDiagnostics: 2},
			{name: "malformed exit five", scenario: "repeat", mode: "malformed", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "database unavailable", scenario: "repeat", mode: "unavailable", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "database unavailable surfaces", scenario: "cross-callback", mode: "unavailable", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "non schema errors", scenario: "repeat", mode: "other", wantCalls: 2, wantPathCalls: 1, wantDiagnostics: 2},
			{name: "required benchmark", scenario: "repeat", mode: "valid", required: true, wantCalls: 2, wantPathCalls: 0, wantDiagnostics: 2, wantRejected: true},
		} {
			t.Run(test.name, func(t *testing.T) {
				fixture := t.TempDir()
				logPath := filepath.Join(fixture, "calls.log")
				pathLog := filepath.Join(fixture, "paths.log")
				dbPath := filepath.Join(fixture, "first.db")
				secondDBPath := filepath.Join(fixture, "second.db")
				if test.scenario != "probe-pre-failure" {
					if err := os.WriteFile(dbPath, []byte("first database"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(secondDBPath, []byte("second database"), 0o600); err != nil {
					t.Fatal(err)
				}
				if test.scenario == "same-path-symlink" {
					physical := filepath.Join(fixture, "physical.db")
					if err := os.WriteFile(physical, []byte("physical database"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Remove(dbPath); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(physical, dbPath); err != nil {
						t.Skipf("symlink fixture unavailable: %v", err)
					}
				}
				cmd := exec.Command(node, testjs.DisableExperimentalWarning, containmentDriverPath)
				cmd.Env = append(os.Environ(),
					"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
					"KTX_TEST_LOG="+logPath,
					"KTX_TEST_PATH_LOG="+pathLog,
					"KTX_TEST_DB_PATH="+dbPath,
					"KTX_TEST_DB_PATH_2="+secondDBPath,
					"KTX_DB="+dbPath,
					"USERPROFILE=profile-a",
					"HOMEDRIVE=drive-a",
					"HOMEPATH=path-a",
					"KTX_TEST_SCHEMA_MODE="+test.mode,
					"KTX_TEST_CONTAINMENT="+test.scenario,
					"KTX_TEST_FINGERPRINT_CASE="+test.scenario,
				)
				if test.required {
					cmd.Env = append(cmd.Env,
						"KTX_BENCH_SESSION_ID=aaaaaaaaaaaaaaaa",
						"KTX_BENCH_EVENT_INTERVAL_ID=bbbbbbbbbbbbbbbb",
					)
				}
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := cmd.Run(); err != nil {
					t.Fatalf("containment driver: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
				}
				var results []struct {
					Output    string `json:"output"`
					Rejected  bool   `json:"rejected"`
					Rejection string `json:"rejection"`
				}
				if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &results); err != nil {
					t.Fatalf("decode results: %v: %q", err, stdout.String())
				}
				for _, result := range results {
					if result.Output != "original tool output" || result.Rejected != test.wantRejected {
						t.Fatalf("result=%#v, want original output and rejected=%v", result, test.wantRejected)
					}
					if test.required && (!strings.Contains(result.Rejection, "exited 5") || !strings.Contains(result.Rejection, "schema-incompatible")) {
						t.Errorf("required rejection lost exit or fields: %q", result.Rejection)
					}
				}
				if test.wantDeepEqual {
					for index := 1; index < len(results); index++ {
						if !reflect.DeepEqual(results[index], results[0]) {
							t.Errorf("callback %d result changed: first=%#v current=%#v", index+1, results[0], results[index])
						}
					}
				}
				if got := countFixtureLines(t, logPath); got != test.wantCalls {
					t.Errorf("DB-opening calls = %d, want %d", got, test.wantCalls)
				}
				if got := countFixtureLines(t, pathLog); got != test.wantPathCalls {
					t.Errorf("db path calls = %d, want %d", got, test.wantPathCalls)
				}
				diagnostic := "schema-incompatible"
				switch test.mode {
				case "other":
					diagnostic = "ordinary failure"
				case "unavailable":
					diagnostic = "database-unavailable"
				}
				if got := strings.Count(stderr.String()+stdout.String(), diagnostic); got != test.wantDiagnostics {
					t.Errorf("diagnostics = %d, want %d; stdout=%q stderr=%q", got, test.wantDiagnostics, stdout.String(), stderr.String())
				}
				if test.mode == "unavailable" {
					for _, required := range []string{`"executable_path":"`, `"database_path":"`, `"failure_class":"sqlite-lock-exhaustion"`, `"operation_phase":"source"`, `"elapsed_wait_nanoseconds":123`, `"correction":"retry"`} {
						if !strings.Contains(stderr.String(), required) {
							t.Errorf("database-unavailable diagnostic missing %s: %q", required, stderr.String())
						}
					}
					if test.scenario == "cross-callback" {
						for _, surface := range []string{`"runtime_surface":"opencode-hook"`, `"runtime_surface":"opencode-telemetry"`} {
							if strings.Count(stderr.String(), surface) != 1 {
								t.Errorf("database-unavailable surfaces missing %s: %q", surface, stderr.String())
							}
						}
					}
					for _, forbidden := range []string{"secret payload", "SELECT secret", "database is locked"} {
						if strings.Contains(stderr.String(), forbidden) {
							t.Errorf("database-unavailable diagnostic exposed %q: %q", forbidden, stderr.String())
						}
					}
				} else {
					for _, unavailableOnly := range []string{`"runtime_surface":`, `"failure_class":"sqlite-lock-exhaustion"`, `"operation_phase":`, `"elapsed_wait_nanoseconds":`} {
						if strings.Contains(stderr.String(), unavailableOnly) {
							t.Errorf("non-database-unavailable diagnostic gained %s: %q", unavailableOnly, stderr.String())
						}
					}
				}
				if (strings.HasPrefix(test.scenario, "same-path-") || test.scenario == "observed-race") &&
					(strings.Count(stderr.String(), `"actual_schema":10`) != 1 || strings.Count(stderr.String(), `"actual_schema":11`) != 1) {
					t.Errorf("same-path diagnostics did not expose both exact keys: %q", stderr.String())
				}
			})
		}
	})

	t.Run("actual schema incompatibility envelope is suppressed by state", func(t *testing.T) {
		root := t.TempDir()
		testjs.WriteModulePackage(t, root)
		actualBinDir := filepath.Join(root, "bin")
		if err := os.Mkdir(actualBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		actualKtx := filepath.Join(actualBinDir, "ktx")
		build := exec.Command("go", "build", "-o", actualKtx, "./cmd/ktx")
		build.Dir = filepath.Clean(filepath.Join("..", ".."))
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build current ktx: %v\n%s", err, output)
		}

		firstData := filepath.Join(root, "first-data")
		secondData := filepath.Join(root, "second-data")
		for _, data := range []string{firstData, secondData} {
			if err := os.MkdirAll(filepath.Join(data, "ktx"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		firstDB := filepath.Join(firstData, "ktx", "ktx.db")
		secondDB := filepath.Join(secondData, "ktx", "ktx.db")
		seedSchemaVersion(t, firstDB, dbpkg.MaxSupportedSchema()+1)
		seedSchemaVersion(t, secondDB, dbpkg.MaxSupportedSchema()+2)

		driverPath := filepath.Join(root, "actual-envelope-driver.ts")
		driver := load + `
const hooks = await host(plugin)
const invoke = () => hooks.tool("original tool output")
const results = [await invoke(), await invoke()]
process.env.XDG_DATA_HOME = process.env.KTX_TEST_SECOND_DATA_HOME
results.push(await invoke())
console.log(JSON.stringify(results))
`
		if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
			t.Fatal(err)
		}

		for _, dir := range []string{"home", "config", "cache", "state", "tmp"} {
			if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(node, testjs.DisableExperimentalWarning, driverPath)
		cmd.Env = []string{
			"PATH=" + actualBinDir + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=" + filepath.Join(root, "home"),
			"XDG_DATA_HOME=" + firstData,
			"XDG_CONFIG_HOME=" + filepath.Join(root, "config"),
			"XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
			"XDG_STATE_HOME=" + filepath.Join(root, "state"),
			"TMPDIR=" + filepath.Join(root, "tmp"),
			"KTX_TEST_SECOND_DATA_HOME=" + secondData,
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("actual envelope driver: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
		var results []string
		if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &results); err != nil {
			t.Fatalf("decode results: %v: %q", err, stdout.String())
		}
		if !reflect.DeepEqual(results, []string{"original tool output", "original tool output", "original tool output"}) {
			t.Fatalf("schema rejection changed outputs: %#v", results)
		}

		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if len(lines) != 2 {
			t.Fatalf("diagnostics=%q, want one for repeated state and one for distinct state", lines)
		}
		for index, line := range lines {
			var envelope struct {
				Error map[string]any `json:"error"`
			}
			if err := json.Unmarshal([]byte(line), &envelope); err != nil {
				t.Fatalf("decode diagnostic %d: %v: %q", index+1, err, line)
			}
			if envelope.Error["code"] != "schema-incompatible" ||
				envelope.Error["actual_schema"] != float64(dbpkg.MaxSupportedSchema()+index+1) ||
				envelope.Error["maximum_schema"] != float64(dbpkg.MaxSupportedSchema()) {
				t.Errorf("diagnostic %d=%#v", index+1, envelope.Error)
			}
			if _, exists := envelope.Error["build_version"]; exists {
				t.Errorf("diagnostic %d retained build_version: %#v", index+1, envelope.Error)
			}
		}
	})

	t.Run("plugin factories pin independent candidates and containment state", func(t *testing.T) {
		fixture := t.TempDir()
		testjs.WriteModulePackage(t, fixture)
		binB := filepath.Join(fixture, "bin-b")
		if err := os.Mkdir(binB, 0o755); err != nil {
			t.Fatal(err)
		}
		candidateBBytes := []byte(fakeKtx + "\n# candidate B\n")
		candidateB := filepath.Join(binB, "ktx")
		if err := os.WriteFile(candidateB, candidateBBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		factoryDriverPath := filepath.Join(fixture, "factory-driver.ts")
		factoryDriver := load + `
const invoke = async (hooks: any) => {
  if (await hooks.tool("original tool output") !== "original tool output") throw new Error("schema failure changed output")
}
process.env.PATH = process.env.KTX_TEST_BIN_A!
const factoryA = await host(plugin)
await invoke(factoryA)
process.env.PATH = process.env.KTX_TEST_BIN_B!
const factoryB = await host(plugin)
await invoke(factoryB)
await invoke(factoryA)
console.log("ok")
`
		if err := os.WriteFile(factoryDriverPath, []byte(factoryDriver), 0o644); err != nil {
			t.Fatal(err)
		}
		dbPath := filepath.Join(fixture, "factory.db")
		if err := os.WriteFile(dbPath, []byte("factory database"), 0o600); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(fixture, "calls.log")
		pathLog := filepath.Join(fixture, "paths.log")
		cmd := exec.Command(node, testjs.DisableExperimentalWarning, factoryDriverPath)
		cmd.Env = append(os.Environ(),
			"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"KTX_TEST_BIN_A="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"KTX_TEST_BIN_B="+binB+string(os.PathListSeparator)+os.Getenv("PATH"),
			"KTX_TEST_LOG="+logPath,
			"KTX_TEST_PATH_LOG="+pathLog,
			"KTX_TEST_DB_PATH="+dbPath,
			"KTX_DB="+dbPath,
			"KTX_TEST_SCHEMA_MODE=valid",
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil || strings.TrimSpace(stdout.String()) != "ok" {
			t.Fatalf("factory driver: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		calls := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(calls) != 2 || !strings.HasPrefix(calls[0], "hook\t") || !strings.HasPrefix(calls[1], "hook\t") {
			t.Fatalf("factory calls=%q, want candidate A then B and no third call", calls)
		}
		canonicalA, _ := filepath.Abs(filepath.Join(binDir, "ktx"))
		canonicalB, _ := filepath.Abs(candidateB)
		if got := countFixtureLines(t, pathLog); got != 2 || strings.Count(stderr.String(), "schema-incompatible") != 2 ||
			!strings.Contains(stderr.String(), canonicalA) || !strings.Contains(stderr.String(), canonicalB) {
			t.Fatalf("path calls=%d stderr=%q, want two isolated first failures", got, stderr.String())
		}
	})

	t.Run("telemetry and tool failures remain fail open", func(t *testing.T) {
		output, calls, stderr := run(t, "KTX_TEST_TELEMETRY_FAIL=1", "KTX_TEST_HOOK_FAIL=1")
		if output["output"] != "original tool output" {
			t.Fatalf("tool output changed on failure: %#v", output)
		}
		if len(calls) != 7 || !strings.Contains(stderr, "telemetry unavailable") || !strings.Contains(stderr, "hook failed") {
			t.Fatalf("calls=%q stderr=%q", calls, stderr)
		}
	})
}

func assertGeneratedMeasurementStates(t *testing.T, observation map[string]any, want map[string]string) {
	t.Helper()
	measurements := generatedMeasurementStates(observation)
	for field, state := range want {
		if measurements[field] != state {
			t.Errorf("%s state = %q, want %q", field, measurements[field], state)
		}
	}
}

func generatedMeasurementStates(observation map[string]any) map[string]string {
	tokens := observation["tokens"].(map[string]any)
	measurements := map[string]any{"cost": observation["cost"]}
	for _, field := range []string{"input", "output", "reasoning", "cache_read", "cache_write"} {
		measurements[field] = tokens[field]
	}
	states := make(map[string]string, len(measurements))
	for field, value := range measurements {
		measurement, ok := value.(map[string]any)
		if !ok {
			states[field] = "invalid"
			continue
		}
		states[field], _ = measurement["state"].(string)
	}
	return states
}

func countFixtureLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

func canonicalMeasurementStates(observation telemetry.Observation) map[string]string {
	return map[string]string{
		"cost": string(observation.Cost.State), "input": string(observation.Tokens.Input.State),
		"output": string(observation.Tokens.Output.State), "reasoning": string(observation.Tokens.Reasoning.State),
		"cache_read": string(observation.Tokens.CacheRead.State), "cache_write": string(observation.Tokens.CacheWrite.State),
	}
}
