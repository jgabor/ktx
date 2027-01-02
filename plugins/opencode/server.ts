// The server target of the ktx OpenCode package. It compresses tool output
// before the model reads it, and records the token usage of each model step,
// both through the ktx binary on PATH.
import type { Plugin } from "@opencode/plugin"
import childProcess from "node:child_process"
import { access, constants, lstat, realpath, stat } from "node:fs/promises"
import os from "node:os"
import { delimiter, resolve } from "node:path"

interface KtxEnvelope {
  output: string
  compressed_id: string | null
  source_id: string
	ktx_session_id?: string
	runtime_session_id?: string
	call_id?: string
	recovery_cue?: boolean
}

interface KtxSchemaIncompatibility {
  code: "schema-incompatible"
  actual_schema: number
  maximum_schema: number
  database_path: string
  executable_path: string
  message: string
  correction: string
}

interface KtxDatabaseUnavailable {
  code: "database-unavailable"
  database_path: string
  executable_path: string
  failure_class: "coordinator-timeout" | "sqlite-lock-exhaustion"
  operation_phase: "open" | "migration" | "source" | "artifact" | "disposition" | "query"
  elapsed_wait_nanoseconds: number
  message: string
  correction: string
}

interface KtxDeadlineExceeded {
  code: "runtime-startup-timeout" | "operation-timeout" | "migration-timeout"
  database_path: string
  executable_path: string
  operation_phase: "open" | "migration" | "source" | "artifact" | "disposition" | "query"
  elapsed_wait_nanoseconds: number
  message: string
  correction: string
}

interface KtxCommandResult {
  stdout: string
  stderr: string
  exitCode: number
}

// An optional command may exit successfully without storing anything. Only a
// versioned acknowledgement for the submitted evidence retires its retry.
const telemetryAcknowledged = (result: KtxCommandResult | null, expected: any): boolean => {
  if (!result || result.exitCode !== 0) return false
  try {
    const ack = JSON.parse(result.stdout)
    const observation = ack?.observation
    if (ack?.schema !== "ktx.telemetry-ack.v1" || ack.ok !== true || ack.durable !== true ||
        !observation || observation.runtime !== "opencode" || observation.runtime_version !== expected.opencode_version ||
        observation.source !== "event_hook") return false
    for (const key of ["session_id", "message_id", "part_id", "ordinal", "reason"]) {
      if (observation[key] !== expected[key]) return false
    }
    if (observation.provider !== (expected.provider ?? null) || observation.model !== (expected.model ?? null)) return false
    const sameMeasurement = (actual: any, want: any): boolean =>
      actual !== null && typeof actual === "object" && actual.state === want.state && actual.value === want.value
    if (!sameMeasurement(observation.cost, expected.cost)) return false
    for (const key of ["input", "output", "reasoning", "cache_read", "cache_write"]) {
      if (!sameMeasurement(observation.tokens?.[key], expected.tokens[key])) return false
    }
    return true
  } catch {
    return false
  }
}

const parseSchemaIncompatibility = (
  stderr: string, databasePath: string, executablePath: string,
): KtxSchemaIncompatibility | null => {
  try {
    const value = JSON.parse(stderr) as { error?: Partial<KtxSchemaIncompatibility> }
    const error = value?.error
    if (!error || error.code !== "schema-incompatible" ||
        !Number.isSafeInteger(error.actual_schema) || !Number.isSafeInteger(error.maximum_schema) ||
        (error.actual_schema as number) < 0 || (error.maximum_schema as number) < 0 ||
        (error.actual_schema as number) <= (error.maximum_schema as number) ||
        error.database_path !== databasePath || error.executable_path !== executablePath ||
        !nonblank(error.message) || !nonblank(error.correction)) return null
    return error as KtxSchemaIncompatibility
  } catch {
    return null
  }
}

const parseDatabaseUnavailable = (
  stderr: string, databasePath: string, executablePath: string,
): KtxDatabaseUnavailable | null => {
  try {
    const value = JSON.parse(stderr) as { error?: Partial<KtxDatabaseUnavailable> }
    const error = value?.error
    if (!error || error.code !== "database-unavailable" ||
        error.database_path !== databasePath || error.executable_path !== executablePath ||
        (error.failure_class !== "coordinator-timeout" && error.failure_class !== "sqlite-lock-exhaustion") ||
        !["open", "migration", "source", "artifact", "disposition", "query"].includes(error.operation_phase || "") ||
        !Number.isSafeInteger(error.elapsed_wait_nanoseconds) || (error.elapsed_wait_nanoseconds as number) < 0 ||
        !nonblank(error.message) || !nonblank(error.correction)) return null
    return {
      code: "database-unavailable", database_path: error.database_path,
      executable_path: error.executable_path,
      failure_class: error.failure_class, operation_phase: error.operation_phase,
      elapsed_wait_nanoseconds: error.elapsed_wait_nanoseconds,
      message: error.message, correction: error.correction,
    } as KtxDatabaseUnavailable
  } catch {
    return null
  }
}

const parseDeadlineExceeded = (
  stderr: string, databasePath: string, executablePath: string,
): KtxDeadlineExceeded | null => {
  try {
    const value = JSON.parse(stderr) as { error?: Partial<KtxDeadlineExceeded> }
    const error = value?.error
    if (!error ||
        (error.code !== "runtime-startup-timeout" && error.code !== "operation-timeout" && error.code !== "migration-timeout") ||
        error.database_path !== databasePath || error.executable_path !== executablePath ||
        !nonblank(error.operation_phase) ||
        !Number.isSafeInteger(error.elapsed_wait_nanoseconds) || (error.elapsed_wait_nanoseconds as number) < 0 ||
        !nonblank(error.message) || !nonblank(error.correction)) return null
    return error as KtxDeadlineExceeded
  } catch {
    return null
  }
}

// Runs ktx directly, without a shell. ktx may exit before it reads stdin, so a
// stdin write error is ignored and the exit status stays authoritative. A
// signal exit reports 128 plus the signal number; a spawn failure rejects.
// OpenCode ends its own process group with SIGTERM when it exits, so ktx runs in
// a group of its own and the last step of a run is still recorded.
const spawnKtx = (
  executablePath: string, args: string[], payload?: string,
): Promise<KtxCommandResult> => new Promise((settle, reject) => {
  const child = childProcess.spawn(executablePath, args, {
    env: process.env, detached: true, stdio: [payload === undefined ? "ignore" : "pipe", "pipe", "pipe"],
  })
  const stdout: Buffer[] = []
  const stderr: Buffer[] = []
  child.stdout.on("data", (chunk: Buffer) => stdout.push(chunk))
  child.stderr.on("data", (chunk: Buffer) => stderr.push(chunk))
  child.on("error", reject)
  child.on("close", (code: number | null, signal: string | null) => {
    const decode = (chunks: Buffer[]): string => new TextDecoder().decode(Buffer.concat(chunks))
    const signals = os.constants.signals as Record<string, number>
    settle({ stdout: decode(stdout), stderr: decode(stderr), exitCode: code ?? 128 + (signals[signal ?? ""] ?? 0) })
  })
  child.stdin?.on("error", () => {})
  if (payload !== undefined) child.stdin?.end(payload)
})

// Mirrors a PATH search: the first regular, executable file named ktx wins.
const findKtx = async (): Promise<string | null> => {
  for (const directory of (process.env.PATH || "").split(delimiter)) {
    if (!directory) continue
    const candidate = resolve(directory, "ktx")
    try {
      if (!(await stat(candidate)).isFile()) continue
      await access(candidate, constants.X_OK)
      return candidate
    } catch {
      // Missing or non-executable entries do not stop the search.
    }
  }
  return null
}

const ktxRequiredCommand = async (
  executablePath: string, args: string[], payload: string,
): Promise<unknown> => {
  const { stdout, stderr, exitCode } = await spawnKtx(executablePath, args, payload)
  if (exitCode !== 0) throw new Error("ktx command exited " + exitCode + ": " + stderr.trim())
  const result = JSON.parse(stdout)
  if (!result || typeof result !== "object") throw new Error("malformed ktx acknowledgement")
  return result
}

const metadata = async (path: string, follow: boolean): Promise<Record<string, unknown>> => {
  try {
    const value = await (follow ? stat(path) : lstat(path))
    const field = (name: string): string | number | null => {
      const candidate = (value as unknown as Record<string, unknown>)[name]
      if (typeof candidate === "bigint") return candidate.toString()
      return typeof candidate === "number" && Number.isFinite(candidate) ? candidate : null
    }
    return {
      exists: true,
      dev: field("dev"), ino: field("ino"), mode: field("mode"), nlink: field("nlink"),
      uid: field("uid"), gid: field("gid"), rdev: field("rdev"), size: field("size"),
      blksize: field("blksize"), blocks: field("blocks"),
      mtime_ms: field("mtimeMs"), ctime_ms: field("ctimeMs"),
      birthtime_ms: field("birthtimeMs"),
    }
  } catch (error) {
    if ((error as { code?: string })?.code === "ENOENT") return { exists: false }
    throw error
  }
}

const databaseFingerprint = async (databasePath: string): Promise<string> => {
  const databaseLink = await metadata(databasePath, false)
  if (databaseLink.exists !== true) throw new Error("database disappeared before fingerprinting")
  const physicalDatabase = await realpath(databasePath)
  const paths = new Set([
    databasePath, databasePath + "-wal", databasePath + "-shm",
    physicalDatabase, physicalDatabase + "-wal", physicalDatabase + "-shm",
  ])
  const entries: unknown[] = []
  for (const path of [...paths].sort()) {
    entries.push({ path, link: await metadata(path, false), target: await metadata(path, true) })
  }
  return JSON.stringify(entries)
}

const canonicalID = (value: unknown): value is string =>
  typeof value === "string" && value.length === 16 && /^[a-z]+$/.test(value)

const hookEnvelope = (value: unknown): KtxEnvelope => {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("malformed ktx hook envelope")
  const envelope = value as Record<string, unknown>
  if (typeof envelope.output !== "string" ||
      !(envelope.compressed_id === null || canonicalID(envelope.compressed_id)) ||
      !canonicalID(envelope.source_id) ||
      !(envelope.ktx_session_id === undefined || canonicalID(envelope.ktx_session_id)) ||
      !(envelope.runtime_session_id === undefined || typeof envelope.runtime_session_id === "string") ||
      !(envelope.call_id === undefined || typeof envelope.call_id === "string") ||
      !(envelope.recovery_cue === undefined || typeof envelope.recovery_cue === "boolean") ||
      (envelope.recovery_cue === true && envelope.compressed_id === null)) {
    throw new Error("ktx hook envelope contract mismatch")
  }
  // Unknown fields are ignored; only the current delivery contract is projected.
  return {
    output: envelope.output,
    compressed_id: envelope.compressed_id as string | null,
    source_id: envelope.source_id,
    ktx_session_id: envelope.ktx_session_id as string,
    runtime_session_id: envelope.runtime_session_id as string,
    call_id: envelope.call_id as string,
	recovery_cue: envelope.recovery_cue as boolean | undefined,
  }
}

const requiredEnvelope = (value: unknown, input: any, sessionID: string): KtxEnvelope => {
  const envelope = hookEnvelope(value)
  if (envelope.ktx_session_id !== sessionID ||
      !nonblank(input?.sessionID) || envelope.runtime_session_id !== input.sessionID ||
      !nonblank(input?.callID) || envelope.call_id !== input.callID) {
    throw new Error("ktx hook envelope contract mismatch")
  }
  return envelope
}

const nonblank = (value: unknown): value is string =>
  typeof value === "string" && value.trim().length > 0

type MeasurementState = "measured" | "unknown" | "malformed"
type Measurement = { state: MeasurementState; value: number | null }

const objectMeasurementState = (value: unknown): MeasurementState => {
  if (value === undefined || value === null) return "unknown"
  return typeof value === "object" && !Array.isArray(value) ? "measured" : "malformed"
}

const integerMeasurement = (value: unknown, container: MeasurementState): Measurement => {
  if (container !== "measured") return { state: container, value: null }
  if (value === undefined || value === null) return { state: "unknown", value: null }
  if (Number.isSafeInteger(value) && (value as number) >= 0) return { state: "measured", value: value as number }
  return { state: "malformed", value: null }
}

const costMeasurement = (value: unknown): Measurement => {
  if (value === undefined || value === null) return { state: "unknown", value: null }
  if (typeof value === "number" && Number.isFinite(value) && value >= 0) return { state: "measured", value }
  return { state: "malformed", value: null }
}

type Context = Plugin.Context
type AfterEvent = Parameters<Parameters<Context["tool"]["hook"]>[1]>[0] & { status?: string }
type TextPart = { readonly type: "text"; readonly text: string }

// OpenCode places the shell tool's own notice, such as "Exit code: 1", in a
// text part after the command's output.
const shellTool = "shell"

interface ToolText {
  output: string
  // Puts text in place of the output, keeping every other part.
  replace: (text: string) => string | unknown[]
}

// The text of a tool result that ktx may compress: a string result, the first
// text part of a shell result, or every text part of another tool's result
// joined as OpenCode shows them. Other parts, such as files, stay in place.
const toolText = (tool: string, content: unknown): ToolText | null => {
  if (typeof content === "string") return { output: content, replace: (text) => text }
  if (!Array.isArray(content)) return null
  const isText = (part: any): part is TextPart => part?.type === "text" && typeof part.text === "string"
  const first = content.findIndex(isText)
  if (first < 0) return null
  const taken = tool === shellTool ? [content[first]] : content.filter(isText)
  return {
    output: taken.map((part) => part.text).join("\n"),
    replace: (text) => content.flatMap((part, index) =>
      index === first ? [{ ...part, text }] : taken.includes(part) ? [] : [part]),
  }
}

// The part ID `opencode run --format json` prints for the same step, so a step
// seen by this plugin and by `ktx run` is one record.
const partID = (eventID: string): string => "prt_" + eventID.replace(/^evt_/, "")

const setup = async (ctx: Context): Promise<(() => Promise<void>) | void> => {
  let ktxExecutable = ""
  // Resolve one candidate and pin its canonical path for this plugin instance.
  try {
    const candidate = await findKtx()
    if (!candidate) throw new Error("ktx binary not found in PATH")
    ktxExecutable = await realpath(candidate)
  } catch (e) {
    console.warn("[ktx] ktx candidate verification failed; plugin disabled: " + String(e) +
      "; reinstall ktx at a readable stable path, run ktx init opencode, and restart OpenCode")
    return
  }
  const opencodeVersion = ctx.app.version

  const runOrdinaryProcess = (args: string[], payload?: string): Promise<KtxCommandResult> =>
    spawnKtx(ktxExecutable, args, payload)

  const databasePaths = new Map<string, string>()
  const schemaByTarget = new Map<string, { key: string; fingerprint: string }>()
  const emittedSchemaKeys = new Set<string>()
  let ordinaryQueue: Promise<void> = Promise.resolve()

  const currentDatabasePath = async (): Promise<string> => {
    const signature = JSON.stringify([
      process.env.KTX_DB || "", process.env.XDG_DATA_HOME || "",
      process.env.HOME || "", process.env.USERPROFILE || "",
      process.env.HOMEDRIVE || "", process.env.HOMEPATH || "", process.cwd(),
    ])
    const cached = databasePaths.get(signature)
    if (cached) return cached
    const result = await runOrdinaryProcess(["db", "path"])
    if (result.exitCode !== 0) throw new Error("ktx db path exited " + result.exitCode + ": " + result.stderr.trim())
    const reported = result.stdout.trim()
    if (!nonblank(reported) || reported.includes("\n")) throw new Error("ktx db path returned a malformed path")
    const canonical = resolve(reported)
    databasePaths.set(signature, canonical)
    return canonical
  }

  const ordinaryCommand = (args: string[], payload: string, label: string, runtimeSurface: "opencode-hook" | "opencode-telemetry"): Promise<KtxCommandResult | null> => {
    let result: KtxCommandResult | null = null
    const next = ordinaryQueue.then(async () => {
      const databasePath = await currentDatabasePath()
      const target = databasePath
      const cached = schemaByTarget.get(target)
      if (cached) {
        try {
          if (await databaseFingerprint(databasePath) === cached.fingerprint) {
            emittedSchemaKeys.add(cached.key)
            return
          }
        } catch {
          // A failed metadata probe cannot prove the target is unchanged.
        }
        schemaByTarget.delete(target)
      }
      let fingerprintBefore: string | null = null
      try {
        fingerprintBefore = await databaseFingerprint(databasePath)
      } catch {
        // Suppression requires a complete stable observation around the command.
      }
		const commandResult = await runOrdinaryProcess(args, payload)
      let fingerprintAfter: string | null = null
      try {
        fingerprintAfter = await databaseFingerprint(databasePath)
      } catch {
        // Command diagnostics remain authoritative when metadata cannot be observed.
      }
      const unavailable = parseDatabaseUnavailable(
        commandResult.stderr.trim(), databasePath, ktxExecutable,
      )
      if (unavailable) {
        console.error(JSON.stringify({ error: { ...unavailable, runtime_surface: runtimeSurface } }))
        return
      }
      const deadline = parseDeadlineExceeded(
        commandResult.stderr.trim(), databasePath, ktxExecutable,
      )
      if (deadline) {
        console.error(commandResult.stderr.trim())
        return
      }
      if (commandResult.exitCode === 5) {
        const incompatibility = parseSchemaIncompatibility(
          commandResult.stderr.trim(), databasePath, ktxExecutable,
        )
        if (incompatibility) {
          const key = JSON.stringify([
            incompatibility.code, incompatibility.executable_path,
            incompatibility.database_path, incompatibility.actual_schema,
            incompatibility.maximum_schema,
          ])
          if (fingerprintBefore !== null && fingerprintBefore === fingerprintAfter) {
            schemaByTarget.set(target, { key, fingerprint: fingerprintBefore })
          } else {
            schemaByTarget.delete(target)
          }
          if (!emittedSchemaKeys.has(key)) {
            emittedSchemaKeys.add(key)
            console.error(commandResult.stderr.trim())
          }
          return
        }
      }
      if (commandResult.exitCode !== 0) {
        console.error("[ktx] " + label + " failed (exit " + commandResult.exitCode + "): " + commandResult.stderr.trim())
        return
      }
      result = commandResult
    }).catch((e) => {
      console.error("[ktx] " + label + " error: " + String(e))
    })
    ordinaryQueue = next
    return next.then(() => result)
  }

  // `ktx run` and the ktx benchmark supply the session. They record its model
  // steps, and its tool calls too unless an interval asks this plugin to
  // compress them.
  const ownerSession = (): string => process.env.KTX_SESSION_ID || process.env.KTX_BENCH_SESSION_ID || ""
  const ownerInterval = (): string => process.env.KTX_COLLECTION_ID || process.env.KTX_BENCH_EVENT_INTERVAL_ID || ""
  const wrapped = (): boolean => !!ownerSession()
  const wrapperOwnsCalls = (): boolean => wrapped() && !ownerInterval()

  const identities = new Map<string, { provider: string; model: string }>()
  let ordinal = 0
  let queue: Promise<unknown> = Promise.resolve()
  // Runs work after everything queued before it, whatever the outcome of that.
  const enqueue = <T>(work: () => Promise<T>): Promise<T> => {
    const next = queue.then(work)
    queue = next.catch(() => undefined)
    return next
  }

  const recordStep = async (event: any, capturedAt: string): Promise<void> => {
    const data = event.data
    if (!nonblank(event.id) || !nonblank(data?.sessionID) || !nonblank(data.assistantMessageID) || !nonblank(data.finish)) return
    const tokensState = objectMeasurementState(data.tokens)
    const cache = data.tokens?.cache
    const cacheState = tokensState === "measured" ? objectMeasurementState(cache) : tokensState
    const key = JSON.stringify([data.sessionID, data.assistantMessageID])
    const observation = {
      opencode_version: opencodeVersion,
      captured_at: capturedAt,
      session_id: data.sessionID,
      message_id: data.assistantMessageID,
      part_id: partID(event.id),
      ordinal: ++ordinal,
      reason: data.finish,
      cost: costMeasurement(data.cost),
      tokens: {
        input: integerMeasurement(data.tokens?.input, tokensState),
        output: integerMeasurement(data.tokens?.output, tokensState),
        reasoning: integerMeasurement(data.tokens?.reasoning, tokensState),
        cache_read: integerMeasurement(cache?.read, cacheState),
        cache_write: integerMeasurement(cache?.write, cacheState),
      },
      ...identities.get(key),
    }
    identities.delete(key)
    const result = await ordinaryCommand(["telemetry", "record", "--ack"], JSON.stringify(observation), "telemetry record", "opencode-telemetry")
    if (result?.stderr.trim()) console.error(result.stderr.trim())
    if (result && !telemetryAcknowledged(result, observation)) console.error("[ktx] telemetry persistence not acknowledged")
  }

  // The event stream covers every location the OpenCode server has open, and
  // each location loads its own plugin instance. Each instance records its own.
  const elsewhere = (event: any): boolean =>
    nonblank(event.location?.directory) && event.location.directory !== ctx.location.directory

  const events = new AbortController()
  const collecting = (async () => {
    const steps = ctx.event.subscribe({ types: ["session.step.started", "session.step.ended"], signal: events.signal })
    for await (const event of steps as AsyncIterable<any>) {
      if (wrapped() || elsewhere(event)) continue
      const data = event.data
      if (event.type === "session.step.started") {
        if (nonblank(data?.model?.providerID) && nonblank(data.model.id)) {
          identities.set(JSON.stringify([data.sessionID, data.assistantMessageID]), { provider: data.model.providerID, model: data.model.id })
        }
        continue
      }
      const capturedAt = new Date().toISOString()
      void enqueue(() => recordStep(event, capturedAt)).catch((e) => console.error("[ktx] telemetry collector error: " + String(e)))
    }
  })().catch((e) => {
    if (!events.signal.aborted) console.error("[ktx] telemetry collector error: " + String(e))
  })

  await ctx.tool.hook("execute.after", async (event: any) => {
    // A call from inside Code Mode returns to a program, not to the model; the
    // program's own result comes through this hook as the execute tool.
    if (wrapperOwnsCalls() || event.status !== "completed" || event.codemode === true) return
    const text = toolText(event.tool, event.result?.content)
    if (!text) return
    const input = { tool: event.tool, sessionID: event.sessionID, callID: event.id, args: event.input }
    const payload = JSON.stringify({
      runtime: "opencode", opencode_version: opencodeVersion, input,
      output: { output: text.output, metadata: event.result.metadata },
    })
    const interval = ownerInterval()
    if (interval) {
      const envelope = await enqueue(async () =>
        requiredEnvelope(await ktxRequiredCommand(ktxExecutable, ["hook"], payload), input, ownerSession()))
      event.result = { ...event.result, content: text.replace(envelope.output) }
      if (!envelope.recovery_cue) return
      const value = await ktxRequiredCommand(ktxExecutable, ["telemetry", "cue-delivered"], JSON.stringify({
        source_id: envelope.source_id, artifact_id: envelope.compressed_id, session_id: envelope.ktx_session_id,
        runtime_session_id: envelope.runtime_session_id, call_id: envelope.call_id,
      })) as Record<string, unknown>
      if (value.ok !== true || value.collection_id !== interval || value.session_id !== envelope.ktx_session_id ||
          value.source_id !== envelope.source_id || value.artifact_id !== envelope.compressed_id) {
        throw new Error("ktx recovery cue acknowledgement mismatch")
      }
      return
    }
    // On any failure the result stays as it was, and the model reads the
    // original output.
    const result = await enqueue(() => ordinaryCommand(["hook"], payload, "hook", "opencode-hook"))
    if (!result) return
    try {
      const envelope = hookEnvelope(JSON.parse(result.stdout))
      if (envelope.output !== text.output) event.result = { ...event.result, content: text.replace(envelope.output) }
    } catch (e) {
      console.error("[ktx] hook error: " + String(e))
    }
  })

  return async () => {
    events.abort()
    await collecting
    await queue
  }
}

export default { id: "ktx", setup } satisfies Plugin.Plugin
