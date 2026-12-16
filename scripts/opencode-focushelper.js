import { appendFile } from "node:fs/promises"
import { homedir } from "node:os"
import { basename, join } from "node:path"

// OpenCode hooks for focus-helper:
// - session "prompt": human interaction (keeps the human focus session alive)
// - tool "execute.after": automatic agent work (passive; counts only as background)
// Every hook writes a structured entry to hook.log. Errors never interrupt OpenCode.

const PORT = 8089
const LOG_DIR = join(homedir(), "Library", "Logs", "focushelper")
const HOOK_LOG = process.env.FOCUSHELPER_HOOK_LOG || join(LOG_DIR, "hook.log")

function subjectFor(ctx) {
  const dir = ctx?.location?.directory || ctx?.location?.project?.canonical || ctx?.directory || process.cwd()
  return `OpenCode: ${basename(dir)}`
}

async function writeHookEvent(event, subject, tier, decision, reason) {
  try {
    await appendFile(
      HOOK_LOG,
      JSON.stringify({
        timestamp: new Date().toISOString().replace(/\.\d{3}Z$/, "Z"),
        tier,
        decision,
        reason,
        source: "opencode",
        event,
        subject,
      }) + "\n",
    )
  } catch {}
}

async function pingOnce(subject, passive, timeoutMs = 1000) {
  const res = await fetch(`http://localhost:${PORT}/mcp`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: 1,
      method: "ping",
      params: { subject, passive },
    }),
    signal: AbortSignal.timeout(timeoutMs),
  })
  if (!res.ok) throw new Error(`HTTP ${res.status}`)
}

async function ping(ctx, passive, eventName) {
  const subject = subjectFor(ctx)
  const tier = passive ? "passive" : "human"
  const delays = [0, 500, 1000, 1500]
  for (let i = 0; i < delays.length; i++) {
    if (delays[i] > 0) await new Promise((resolve) => setTimeout(resolve, delays[i]))
    try {
      await pingOnce(subject, passive)
      await writeHookEvent(eventName, subject, tier, "ping_sent", eventName)
      return
    } catch {}
  }

  let reason = `not answering on localhost:${PORT}`
  try {
    const res = await fetch(`http://localhost:${PORT}/health`, {
      signal: AbortSignal.timeout(1000),
    })
    if (!res.ok) reason = `not answering on localhost:${PORT} (focus-helper is not running)`
  } catch {
    reason = `not answering on localhost:${PORT} (focus-helper is not running)`
  }
  await writeHookEvent(eventName, subject, tier, "ping_failed", reason)
}

function safePing(ctx, passive, eventName) {
  void ping(ctx, passive, eventName).catch(() => {})
}

export default {
  id: "focushelper.activity",
  async setup(ctx) {
    await ctx.session.hook("prompt", () => {
      safePing(ctx, false, "prompt") // human prompt
    })
    await ctx.tool.hook("execute.after", () => {
      safePing(ctx, true, "tool.execute.after") // automatic tool execution
    })
  },
}
