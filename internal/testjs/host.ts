// A stand-in for the parts of OpenCode's plugin host that the ktx plugins use:
// the app version, the location, the event stream, and the tool hook.
export default async (plugin: any) => {
  let after: ((event: any) => Promise<void>) | undefined
  // Every subscriber gets every event of its types, in order.
  const subscribers: { types: string[], pending: any[], wake: () => void }[] = []
  const cleanup = await plugin.setup({
    app: { version: "2.6.7", channel: "latest" },
    location: { directory: "/project" },
    event: { subscribe: ({ types, signal }: any) => {
      const subscriber = { types, pending: [] as any[], wake: () => {} }
      subscribers.push(subscriber)
      signal.addEventListener("abort", () => subscriber.wake())
      return (async function* () {
        while (true) {
          while (subscriber.pending.length) yield subscriber.pending.shift()
          if (signal.aborted) return
          await new Promise<void>((resolve) => { subscriber.wake = resolve })
        }
      })()
    } },
    tool: { hook: async (_: string, callback: any) => { after = callback; return { dispose: async () => {} } } },
  })
  return {
    // Gives the plugin events and lets it take them off the stream.
    emit: async (...events: any[]) => {
      for (const subscriber of subscribers) {
        subscriber.pending.push(...events.filter((event) => subscriber.types.includes(event.type)))
        subscriber.wake()
      }
      await new Promise((resolve) => setTimeout(resolve, 5))
    },
    // Runs one completed tool call through the hook and returns its text.
    tool: async (text: string, tool = "shell"): Promise<string> => {
      const event = {
        tool, sessionID: "ses_1", id: "call_1", codemode: false, input: {}, status: "completed",
        result: { content: [{ type: "text", text }], metadata: { kept: true } },
      }
      await after?.(event)
      if (event.result.metadata?.kept !== true) throw new Error("the tool hook changed the result's metadata")
      return event.result.content[0].text
    },
    cleanup: async () => { await cleanup?.() },
  }
}
