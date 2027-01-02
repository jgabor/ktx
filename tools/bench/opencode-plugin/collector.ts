// The benchmark event collector. It runs the published ktx plugin unchanged and
// also records the run's lifecycle events, in order, through the ktx binary on
// PATH. The first failure ends recording. The run then has no recorded end, and
// `ktx bench agent` marks its evidence incomplete.
import type { Plugin } from "@opencode/plugin"
import { spawn } from "node:child_process"
import ktx from "./server.ts"

// The events that carry, end, or interrupt model steps.
const eventTypes = [
  "session.execution.started", "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted",
  "session.step.started", "session.step.ended", "session.step.failed",
  "session.retry.scheduled",
  "session.compaction.started", "session.compaction.ended", "session.compaction.failed",
] as const

// OpenCode signals its own process group when it exits, so ktx runs in another
// one and the last event is still stored.
const ktxCommand = (args: string[], payload: unknown): Promise<any> => new Promise((settle, reject) => {
  const child = spawn("ktx", args, { detached: true, stdio: ["pipe", "pipe", "pipe"] })
  let stdout = ""
  let stderr = ""
  child.stdout.on("data", (chunk) => { stdout += chunk })
  child.stderr.on("data", (chunk) => { stderr += chunk })
  child.stdin.on("error", () => {})
  child.on("error", reject)
  child.on("close", (code) => {
    if (code !== 0) return reject(new Error("ktx " + args.join(" ") + " exited " + code + ": " + stderr.trim()))
    try { settle(JSON.parse(stdout)) } catch (error) { reject(error) }
  })
  child.stdin.end(JSON.stringify(payload))
})

const setup = async (ctx: Plugin.Context): Promise<() => Promise<void>> => {
  const epochID = crypto.randomUUID()
  let epochOrdinal = 0
  let ordinal = 0

  // ktx must confirm the owner, the contract, and the next ordinal.
  const confirm = (ack: any, expectedOrdinal: number | undefined): void => {
    if (ack?.ok !== true || ack.session_id !== process.env.KTX_BENCH_SESSION_ID ||
        ack.interval_id !== process.env.KTX_BENCH_EVENT_INTERVAL_ID || ack.contract !== process.env.KTX_BENCH_EVENT_CONTRACT ||
        ack.epoch_id !== epochID || ack.epoch_ordinal !== epochOrdinal || !Number.isSafeInteger(ack.ordinal) || ack.ordinal < 1 ||
        (expectedOrdinal !== undefined && ack.ordinal !== expectedOrdinal)) {
      throw new Error("ktx acknowledgement does not match the recorded event")
    }
    ordinal = ack.ordinal
  }

  confirm(await ktxCommand(["telemetry", "collector-open"], { epoch_id: epochID }), undefined)

  let queue: Promise<void> = Promise.resolve()
  const record = (event: unknown, capturedAt: string): void => {
    queue = queue.then(async () => {
      epochOrdinal++
      const payload = { epoch_id: epochID, epoch_ordinal: epochOrdinal, after_ordinal: ordinal, captured_at: capturedAt, event }
      confirm(await ktxCommand(["telemetry", "event-record"], payload), ordinal + 1)
    })
    queue.catch(() => {})
  }

  const stop = new AbortController()
  const collecting = (async () => {
    for await (const event of ctx.event.subscribe({ types: [...eventTypes], signal: stop.signal })) {
      record(event, new Date().toISOString())
    }
  })().catch((error) => {
    if (!stop.signal.aborted) throw error
  })
  collecting.catch((error) => console.error("[ktx-bench] event stream failed: " + String(error)))

  const dispose = await ktx.setup(ctx)
  return async () => {
    stop.abort()
    await collecting.catch(() => {})
    await queue.catch((error) => console.error("[ktx-bench] event recording failed: " + String(error)))
    await dispose?.()
  }
}

export default { id: "ktx-bench", setup } satisfies Plugin.Plugin
