// Tests for the benchmark event collector. A fake ktx on PATH stands in for the
// binary, so no test opens a ktx database or reaches a provider.
import assert from "node:assert/strict"
import { copyFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { delimiter, join } from "node:path"
import { afterEach, beforeEach, test, type TestContext } from "node:test"
import { pathToFileURL } from "node:url"
import host from "../../../../internal/testjs/host.ts"

// The fake gives each recorded event the next ordinal, as ktx does.
// FAKE_KTX_BREAK changes one field of the reply to one event.
const fakeKtx = `#!${process.execPath}
const fs = require("node:fs")
const args = process.argv.slice(2).join(" ")
const payload = args === "db path" ? "" : fs.readFileSync(0, "utf8")
fs.appendFileSync(process.env.FAKE_KTX_LOG, JSON.stringify({ args, payload }) + "\\n")
const reply = () => {
  if (args === "hook") {
    const call = JSON.parse(payload).input
    return console.log(JSON.stringify({
      output: "compressed", compressed_id: "abcdefghabcdefgh", source_id: "sourceabcdefghij", recovery_cue: true,
      ktx_session_id: process.env.KTX_BENCH_SESSION_ID, runtime_session_id: call.sessionID, call_id: call.callID,
    }))
  }
  const input = JSON.parse(payload)
  if (args === "telemetry cue-delivered") {
    return console.log(JSON.stringify({ ok: true, collection_id: process.env.KTX_BENCH_EVENT_INTERVAL_ID, ...input }))
  }
  if (args !== "telemetry collector-open" && args !== "telemetry event-record") return 9
  const epochOrdinal = input.epoch_ordinal ?? 0
  const broken = JSON.parse(process.env.FAKE_KTX_BREAK || "{}")
  if (broken.at === epochOrdinal && broken.exit) return broken.exit
  console.log(JSON.stringify({
    ok: true, session_id: process.env.KTX_BENCH_SESSION_ID, interval_id: process.env.KTX_BENCH_EVENT_INTERVAL_ID,
    contract: process.env.KTX_BENCH_EVENT_CONTRACT, epoch_id: input.epoch_id, epoch_ordinal: epochOrdinal,
    ordinal: epochOrdinal + 1, ...(broken.at === epochOrdinal ? broken.reply : {}),
  }))
}
process.exitCode = reply() ?? 0
`

const environment = {
  KTX_BENCH_SESSION_ID: "aaaaaaaaaaaaaaaa", KTX_BENCH_EVENT_INTERVAL_ID: "bbbbbbbbbbbbbbbb", KTX_BENCH_EVENT_CONTRACT: "contract",
}
const ownedVariables = ["PATH", "KTX_SESSION_ID", "KTX_COLLECTION_ID", "FAKE_KTX_LOG", "FAKE_KTX_BREAK", ...Object.keys(environment)]
let saved: Record<string, string | undefined> = {}
let directory = ""

beforeEach(() => {
  saved = Object.fromEntries(ownedVariables.map((name) => [name, process.env[name]]))
  for (const name of ownedVariables) if (name !== "PATH") delete process.env[name]
  directory = mkdtempSync(join(tmpdir(), "ktx-bench-collector-"))
  // The image installs the collector and the published plugin side by side.
  copyFileSync(new URL("../collector.ts", import.meta.url), join(directory, "collector.ts"))
  copyFileSync(new URL("../../../../plugins/opencode/server.ts", import.meta.url), join(directory, "server.ts"))
  writeFileSync(join(directory, "package.json"), '{"type":"module"}\n')
  const bin = mkdtempSync(join(directory, "bin-"))
  writeFileSync(join(bin, "package.json"), '{"type":"commonjs"}\n')
  writeFileSync(join(bin, "ktx"), fakeKtx, { mode: 0o755 })
  Object.assign(process.env, environment, { PATH: bin + delimiter + (saved.PATH ?? ""), FAKE_KTX_LOG: join(directory, "calls.jsonl") })
})

afterEach(() => {
  for (const [name, value] of Object.entries(saved)) {
    if (value === undefined) delete process.env[name]
    else process.env[name] = value
  }
  rmSync(directory, { recursive: true, force: true })
})

const load = async () => host((await import(pathToFileURL(join(directory, "collector.ts")).href)).default)
const calls = (): { args: string; input: any }[] =>
  readFileSync(process.env.FAKE_KTX_LOG!, "utf8").trim().split("\n").map((line) => {
    const { args, payload } = JSON.parse(line)
    return { args, input: payload && JSON.parse(payload) }
  })
const recorded = () => calls().filter((call) => call.args === "telemetry event-record").map((call) => call.input)
const errors = (t: TestContext) => t.mock.method(console, "error", () => {})

const event = (type: string, id: string) => ({ id: "evt_" + id, type, location: { directory: "/project" }, data: { sessionID: "ses_1" } })
const run = [event("session.execution.started", "1"), event("session.step.started", "2"), event("session.step.ended", "3"), event("session.execution.succeeded", "4")]

test("records the run's lifecycle events in order", async (t) => {
  const logged = errors(t)
  const hooks = await load()
  await hooks.emit(run[0], event("session.text.delta", "ignored"), ...run.slice(1))
  await hooks.cleanup()
  assert.equal(calls()[0].args, "telemetry collector-open")
  const events = recorded()
  assert.deepEqual(events.map((input) => input.event), run)
  assert.deepEqual(events.map((input) => [input.epoch_ordinal, input.after_ordinal]), [[1, 1], [2, 2], [3, 3], [4, 4]])
  assert.ok(events.every((input) => input.epoch_id === calls()[0].input.epoch_id && Date.parse(input.captured_at) > 0))
  assert.equal(logged.mock.callCount(), 0)
})

test("runs the published plugin for tool calls, which leaves model steps to the collector", async () => {
  const hooks = await load()
  assert.equal(await hooks.tool("original"), "compressed")
  await hooks.emit(...run)
  await hooks.cleanup()
  const names = calls().map((call) => call.args)
  assert.ok(names.includes("hook") && names.includes("telemetry cue-delivered"))
  assert.ok(!names.includes("telemetry record --ack"))
})

for (const [name, broken] of Object.entries({
  "a failed command": { exit: 8 },
  "another session": { reply: { session_id: "x" } },
  "another interval": { reply: { interval_id: "x" } },
  "another contract": { reply: { contract: "x" } },
  "another epoch": { reply: { epoch_id: "x" } },
  "a refusal": { reply: { ok: false } },
  "a repeated ordinal": { reply: { ordinal: 2 } },
  "a skipped ordinal": { reply: { ordinal: 9 } },
  "a text ordinal": { reply: { ordinal: "3" } },
})) {
  test("stops recording after " + name, async (t) => {
    const logged = errors(t)
    process.env.FAKE_KTX_BREAK = JSON.stringify({ at: 2, ...broken })
    const hooks = await load()
    await hooks.emit(...run)
    await hooks.cleanup()
    assert.equal(recorded().length, 2)
    assert.match(String(logged.mock.calls[0].arguments[0]), /event recording failed/)
  })
  test("does not start after " + name + " when opening", async () => {
    process.env.FAKE_KTX_BREAK = JSON.stringify({ at: 0, ...broken })
    if (name.endsWith("ordinal") && name !== "a text ordinal") return // any first ordinal is valid
    await assert.rejects(load())
  })
}
