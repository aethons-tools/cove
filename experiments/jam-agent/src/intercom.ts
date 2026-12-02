// The intercom as native Strands tools: send, read, commit and turn_end.
// send/read/commit call the same Jam endpoints `jam-studio-agent mcp` calls
// (cmd/jam-studio-agent/mcp.go), with the cove's identity token. turn_end
// does not go to Jam: like the MCP tool it records the turn's directives with
// the in-studio supervisor over its unix socket (PUT /turn-end, the
// agentrun.Directives body), and the agent also echoes them on its turn_end
// stdout event so a Strands Harness could read them from there instead.

import http from 'node:http'
import { tool } from '@strands-agents/sdk'
import { z } from 'zod'

export interface IntercomConfig {
  base: string // Jam's cove listener, e.g. https://jam.local.aethons.tools
  token: string // JAM_IDENTITY_TOKEN
  socket?: string // JAM_AGENT_SOCKET; unset = directives stay in-process
}

export interface TurnState {
  sent: boolean
  // lastTo is where this turn last sent: a send without `to` goes there.
  // The agent owns the turn, so it tracks this itself instead of asking the
  // supervisor (GET /turn) as jam-studio-agent mcp does.
  lastTo?: string
  directives?: Record<string, unknown>
}

async function jam(c: IntercomConfig, method: string, path: string, body?: unknown): Promise<unknown> {
  const res = await fetch(c.base + path, {
    method,
    headers: { authorization: `Bearer ${c.token}`, 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(30_000),
  })
  const text = await res.text()
  if (!res.ok) throw new Error(`Jam ${method} ${path}: ${res.status} ${text.slice(0, 200)}`)
  return text ? JSON.parse(text) : {}
}

function sock(path: string, method: string, url: string, body: unknown): Promise<number> {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath: path, method, path: url, headers: { 'content-type': 'application/json' } }, (res) => {
      res.resume()
      res.on('end', () => resolve(res.statusCode ?? 0))
    })
    req.on('error', reject)
    req.end(JSON.stringify(body))
  })
}

export function intercomTools(c: IntercomConfig, turn: TurnState) {
  const send = tool({
    name: 'send',
    description:
      "Post a message. `to` is user:<name>, session:<name>, channel:<room> or work:<key>; omit it to send where you last sent this turn. Sending is how a turn answers: your final text is posted nowhere.",
    inputSchema: z.object({
      text: z.string().describe('the message body (markdown)'),
      to: z.string().optional(),
      mentions: z.array(z.string()).optional(),
    }),
    callback: async ({ text, to, mentions }) => {
      to ??= turn.lastTo
      if (!to) throw new Error('the first send of a turn needs a `to`')
      const out = await jam(c, 'POST', '/squawks', { body: text, to, mentions })
      turn.sent = true
      turn.lastTo = to
      if (c.socket) await sock(c.socket, 'POST', '/turn/sent', { tool: 'send', to }).catch(() => 0)
      return out as never
    },
  })

  const read = tool({
    name: 'read',
    description: 'Read your inbox: the next unprocessed messages after your commit cursor. Reading does not mark them processed; call commit for that.',
    inputSchema: z.object({
      anchor: z.string().optional(),
      channel: z.string().optional(),
      id: z.string().optional(),
      dir: z.string().optional(),
      limit: z.number().int().optional(),
    }),
    callback: async (q) => {
      const p = new URLSearchParams()
      for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== '') p.set(k, String(v))
      const qs = p.toString()
      return (await jam(c, 'GET', '/squawks' + (qs ? '?' + qs : ''))) as never
    },
  })

  const commit = tool({
    name: 'commit',
    description: "Confirm you've processed your inbox up to this message id.",
    inputSchema: z.object({ up_to: z.string() }),
    callback: async ({ up_to }) => (await jam(c, 'POST', '/squawks/commit', { up_to })) as never,
  })

  const turnEnd = tool({
    name: 'turn_end',
    description:
      'Change how this turn ends: to (post your final message there), no_reply, next (wait|compact|end), reason, wake_at. Call it before your final message, only when the defaults do not fit.',
    inputSchema: z.object({
      to: z.string().optional(),
      no_reply: z.boolean().optional(),
      next: z.enum(['wait', 'compact', 'end']).optional(),
      reason: z.string().optional(),
      wake_at: z.object({ at: z.string(), note: z.string().optional() }).optional(),
    }),
    callback: async (d) => {
      turn.directives = d
      if (c.socket) {
        const status = await sock(c.socket, 'PUT', '/turn-end', d)
        if (status < 200 || status >= 300) throw new Error(`turn_end: agent socket answered ${status}`)
      }
      return { ok: true }
    },
  })

  return [send, read, commit, turnEnd] as const
}
