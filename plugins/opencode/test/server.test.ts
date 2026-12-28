// Tests for the server target. A fake ktx on PATH stands in for the binary, so
// no test opens a ktx database or reaches a provider.
import assert from "node:assert/strict"
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { delimiter, join } from "node:path"
import { afterEach, beforeEach, test, type TestContext } from "node:test"
import plugin from "../server.ts"

// The fake answers `db path`, `hook`, and `telemetry record --ack` the way ktx
// does, and logs each call with its stdin payload.
const fakeKtx = `#!${process.execPath}
const fs = require("node:fs")
const args = process.argv.slice(2)
const payload = args[0] === "db" ? "" : fs.readFileSync(0, "utf8")
fs.appendFileSync(process.env.FAKE_KTX_LOG, JSON.stringify({ args, payload }) + "\\n")
const reply = () => {
  if (args.join(" ") === "db path") return console.log(process.env.FAKE_KTX_DB)
  if (args.join(" ") === "hook") {
    if (process.env.FAKE_KTX_HOOK === "fail") {
      console.error("hook failed")
      return 3
    }
    const call = JSON.parse(payload).input
    return console.log(JSON.stringify({
      output: "compressed", compressed_id: "abcdefghabcdefgh", source_id: "sourceabcdefghij",
      ktx_session_id: process.env.KTX_SESSION_ID, runtime_session_id: call.sessionID, call_id: call.callID,
      recovery_cue: process.env.FAKE_KTX_HOOK === "cue",
    }))
  }
  if (args.join(" ") === "telemetry cue-delivered") {
    const cue = JSON.parse(payload)
    return console.log(JSON.stringify({ ok: true, collection_id: process.env.KTX_COLLECTION_ID, session_id: cue.session_id, source_id: cue.source_id, artifact_id: cue.artifact_id }))
  }
  if (args.join(" ") === "telemetry record --ack") {
    const observation = JSON.parse(payload)
    observation.provider ??= null
    observation.model ??= null
    observation.runtime = "opencode"
    observation.runtime_version = process.env.FAKE_KTX_RUNTIME_VERSION || observation.opencode_version
    observation.source = "event_hook"
    return console.log(JSON.stringify({ schema: "ktx.telemetry-ack.v1", ok: true, durable: true, observation }))
  }
  return 9
}
process.exitCode = reply() ?? 0
`

const ownedVariables = [
  "PATH", "KTX_DB", "KTX_SESSION_ID", "KTX_COLLECTION_ID",
  "FAKE_KTX_LOG", "FAKE_KTX_DB", "FAKE_KTX_HOOK", "FAKE_KTX_RUNTIME_VERSION",
]
let saved: Record<string, string | undefined> = {}
let directory = ""
let log = ""

beforeEach(() => {
  saved = Object.fromEntries(ownedVariables.map((name) => [name, process.env[name]]))
  for (const name of ownedVariables) if (name !== "PATH") delete process.env[name]
  directory = mkdtempSync(join(tmpdir(), "ktx-opencode-server-"))
  writeFileSync(join(directory, "package.json"), '{"type":"commonjs"}\n')
  writeFileSync(join(directory, "ktx"), fakeKtx, { mode: 0o755 })
  writeFileSync(join(directory, "ktx.db"), "")
  log = join(directory, "calls.jsonl")
  process.env.PATH = directory + delimiter + (saved.PATH ?? "")
  process.env.FAKE_KTX_LOG = log
  process.env.FAKE_KTX_DB = join(directory, "ktx.db")
})

afterEach(() => {
  for (const [name, value] of Object.entries(saved)) {
    if (value === undefined) delete process.env[name]
    else process.env[name] = value
  }
  rmSync(directory, { recursive: true, force: true })
})

const calls = (command: string): { args: string[]; payload: string }[] => {
  let text = ""
  try { text = readFileSync(log, "utf8") } catch { return [] }
  return text.trim().split("\n").filter(Boolean).map((line) => JSON.parse(line))
    .filter((call) => call.args.join(" ") === command)
}

const quiet = (t: TestContext) => ({
  error: t.mock.method(console, "error", () => {}),
  warn: t.mock.method(console, "warn", () => {}),
})

const messages = (mock: { mock: { calls: { arguments: unknown[] }[] } }): string[] =>
  mock.mock.calls.map((call) => call.arguments.map(String).join(" "))

interface Host {
  after: (event: any) => Promise<any>
  emit: (...events: any[]) => Promise<void>
  subscribed: () => any
  cleanup?: () => Promise<void>
}

// Runs the plugin's setup against the parts of OpenCode's plugin context it
// uses: the app version, its location, the event stream, and the tool hook.
const load = async (version = "2.6.7"): Promise<Host> => {
  let hook: ((event: any) => Promise<void>) | undefined
  let options: any
  const pending: any[] = []
  let wake = () => {}
  const context = {
    app: { version, channel: "latest" },
    location: { directory: "/project" },
    event: { subscribe: (input: any) => {
      options = input
      input.signal.addEventListener("abort", () => wake())
      return (async function* () {
        while (true) {
          while (pending.length) yield pending.shift()
          if (input.signal.aborted) return
          await new Promise<void>((resolve) => { wake = resolve })
        }
      })()
    } },
    tool: { hook: async (name: string, callback: any) => {
      assert.equal(name, "execute.after")
      hook = callback
      return { dispose: async () => {} }
    } },
  }
  const cleanup = await plugin.setup(context as never) as (() => Promise<void>) | undefined
  return {
    after: async (event) => { await hook?.(event); return event },
    emit: async (...events) => { pending.push(...events); wake(); await new Promise((resolve) => setTimeout(resolve, 5)) },
    subscribed: () => options,
    cleanup,
  }
}

const call = (tool: string, content: unknown, extra: object = {}): any => ({
  tool, sessionID: "ses_1", messageID: "msg_1", id: "call_1", agent: "build", codemode: false,
  input: { command: "make" }, status: "completed", result: { content, metadata: { exit: 1 } }, ...extra,
})
const text = (value: string) => ({ type: "text", text: value })

const event = (type: string, data: object, directory = "/project"): any =>
  ({ id: "evt_" + type.split(".").at(-1), created: 1, type, location: { directory }, data: { sessionID: "ses_1", assistantMessageID: "msg_1", ...data } })
const started = event("session.step.started", { model: { providerID: "openai", id: "gpt-test", variant: "high" } })
const ended = event("session.step.ended", {
  finish: "stop", cost: 0.25, tokens: { input: 10, output: 5, reasoning: 0, cache: { read: 2, write: 1 } },
})

test("without ktx on PATH the plugin registers nothing and says so", async (t) => {
  const logged = quiet(t)
  process.env.PATH = directory + "-missing"
  const host = await load()
  assert.equal(host.cleanup, undefined)
  assert.equal(host.subscribed(), undefined)
  assert.match(messages(logged.warn).join("\n"), /\[ktx\] ktx candidate verification failed; plugin disabled/)
})

test("compresses a shell command's output and keeps OpenCode's own notice", async (t) => {
  quiet(t)
  const host = await load()
  const notice = text("Exit code: 1")
  const result = (await host.after(call("shell", [text("long output"), notice]))).result
  assert.deepEqual(result, { content: [text("compressed"), notice], metadata: { exit: 1 } })
  const [hook] = calls("hook")
  assert.deepEqual(JSON.parse(hook.payload), {
    runtime: "opencode", opencode_version: "2.6.7",
    input: { tool: "shell", sessionID: "ses_1", callID: "call_1", args: { command: "make" } },
    output: { output: "long output", metadata: { exit: 1 } },
  })
  await host.cleanup?.()
})

test("compresses every text part of another tool as one and keeps its files in place", async (t) => {
  quiet(t)
  const host = await load()
  const file = { type: "file", uri: "file:///a.png", mime: "image/png" }
  const result = (await host.after(call("mcp_tool", [file, text("one"), file, text("two")]))).result
  assert.deepEqual(result.content, [file, text("compressed"), file])
  assert.equal(JSON.parse(calls("hook")[0].payload).output.output, "one\ntwo")
  assert.equal((await host.after(call("webfetch", "plain"))).result.content, "compressed")
  await host.cleanup?.()
})

test("leaves failed calls, Code Mode calls and results without text alone", async (t) => {
  quiet(t)
  const host = await load()
  const failed = { ...call("shell", []), status: "error", result: undefined, error: { message: "no" } }
  await host.after(failed)
  assert.deepEqual(failed.error, { message: "no" })
  await host.after(call("shell", [text("x")], { codemode: true }))
  await host.after(call("read", [{ type: "file", uri: "file:///a.png", mime: "image/png" }]))
  await host.after(call("read", undefined))
  assert.equal(calls("hook").length, 0)
  await host.cleanup?.()
})

test("leaves the result unchanged when ktx hook fails", async (t) => {
  const logged = quiet(t)
  process.env.FAKE_KTX_HOOK = "fail"
  const host = await load()
  const original = call("shell", [text("original output")])
  const { result } = original
  await host.after(original)
  assert.equal(original.result, result)
  assert.match(messages(logged.error).join("\n"), /\[ktx\] hook failed \(exit 3\): hook failed/)
  await host.cleanup?.()
})

test("records each model step with its model, its version and the part ID opencode run prints", async (t) => {
  const logged = quiet(t)
  const host = await load("2.5.1")
  assert.deepEqual(host.subscribed().types, ["session.step.started", "session.step.ended"])
  await host.emit(started, ended)
  // Cleanup waits for the step that arrived last.
  await host.cleanup?.()
  const records = calls("telemetry record --ack")
  assert.equal(records.length, 1)
  const { captured_at, ...observation } = JSON.parse(records[0].payload)
  assert.ok(Date.parse(captured_at) > 0)
  assert.deepEqual(observation, {
    opencode_version: "2.5.1", session_id: "ses_1", message_id: "msg_1", part_id: "prt_ended", ordinal: 1, reason: "stop",
    cost: { state: "measured", value: 0.25 },
    tokens: {
      input: { state: "measured", value: 10 }, output: { state: "measured", value: 5 },
      reasoning: { state: "measured", value: 0 }, cache_read: { state: "measured", value: 2 },
      cache_write: { state: "measured", value: 1 },
    },
    provider: "openai", model: "gpt-test",
  })
  assert.deepEqual(messages(logged.error), [])
})

test("records unknown and malformed usage as such and ignores other locations", async (t) => {
  quiet(t)
  const host = await load()
  await host.emit(
    event("session.step.ended", { finish: "stop", cost: -1, tokens: { input: 1.5, output: 5, cache: null } }),
    event("session.step.ended", { finish: "stop", cost: 0, tokens: {} }, "/other"),
  )
  await host.cleanup?.()
  const records = calls("telemetry record --ack")
  assert.equal(records.length, 1)
  const { cost, tokens, provider } = JSON.parse(records[0].payload)
  assert.equal(provider, undefined)
  assert.deepEqual([cost.state, tokens.input.state, tokens.output.state, tokens.reasoning.state, tokens.cache_read.state],
    ["malformed", "malformed", "measured", "unknown", "unknown"])
})

test("reports a telemetry acknowledgement for another version", async (t) => {
  const logged = quiet(t)
  process.env.FAKE_KTX_RUNTIME_VERSION = "1.18.5"
  const host = await load()
  await host.emit(ended)
  await host.cleanup?.()
  assert.match(messages(logged.error).join("\n"), /\[ktx\] telemetry persistence not acknowledged/)
})

test("an ordinary wrapper session owns evidence, so the plugin calls no ktx", async (t) => {
  quiet(t)
  process.env.KTX_SESSION_ID = "aaaaaaaaaaaaaaaa"
  const host = await load()
  const { result } = await host.after(call("shell", [text("original output")]))
  await host.emit(started, ended)
  await host.cleanup?.()
  assert.deepEqual(result.content, [text("original output")])
  assert.equal(calls("hook").length + calls("telemetry record --ack").length, 0)
})

test("a collection run requires its own envelope and acknowledges a recovery cue", async (t) => {
  quiet(t)
  process.env.KTX_SESSION_ID = "aaaaaaaaaaaaaaaa"
  process.env.KTX_COLLECTION_ID = "bbbbbbbbbbbbbbbb"
  process.env.FAKE_KTX_HOOK = "cue"
  const host = await load()
  assert.deepEqual((await host.after(call("shell", [text("original output")]))).result.content, [text("compressed")])
  assert.deepEqual(JSON.parse(calls("telemetry cue-delivered")[0].payload), {
    source_id: "sourceabcdefghij", artifact_id: "abcdefghabcdefgh", session_id: "aaaaaaaaaaaaaaaa",
    runtime_session_id: "ses_1", call_id: "call_1",
  })
  process.env.FAKE_KTX_HOOK = "fail"
  await assert.rejects(host.after(call("shell", [text("original output")])), /ktx command exited 3/)
  // The wrapper records the run's model steps from its stream.
  await host.emit(started, ended)
  await host.cleanup?.()
  assert.equal(calls("telemetry record --ack").length, 0)
})
