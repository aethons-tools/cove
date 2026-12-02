// jam-agent: a long-lived Strands agent a studio could run in place of
// `claude -p`. It speaks the subset of Claude Code's stream-json protocol the
// claude Harness (internal/agentrun/harness_claude.go) already encodes and
// parses, so a Strands Harness differs from it only in Command:
//
//   stdin   {"type":"user","message":{"role":"user","content":"…"}}
//           {"type":"control_request","request_id":"…","request":{"subtype":"interrupt"}}
//   stdout  {"type":"system","subtype":"init",…}            once, at start
//           {"type":"assistant","message":{"content":[…]},"parent_tool_use_id":null}
//           {"type":"user","message":{"content":[tool_result…]}}
//           {"type":"result","subtype":"success"|"error_during_execution","is_error":…,
//            "result":"…","queued_turn_count":N,"jam_directives":{…}}
//           {"type":"control_response","response":{"subtype":"success","request_id":"…"}}
//
// Messages that arrive mid-turn queue and run as the next turn, in order.
// The conversation is held by Jam (JamStorage) under JAM_AGENT_SESSION, so a
// fresh process — after a studio restart — carries on where it left off.

import { readFileSync } from 'node:fs'
import readline from 'node:readline'
import { Agent, SessionManager, AfterToolCallEvent } from '@strands-agents/sdk'
import { bash } from '@strands-agents/sdk/vended-tools/bash'
import { JamStorage } from './jam-storage.ts'
import { intercomTools, type TurnState } from './intercom.ts'
import { installPolicy, type Policy } from './policy.ts'
import { makeModel } from './model.ts'

const env = process.env
const out = (ev: Record<string, unknown>) => process.stdout.write(JSON.stringify(ev) + '\n')
const log = (msg: string) => process.stderr.write(`jam-agent: ${msg}\n`)

const jamBase = env.JAM_STATE_URL ?? env.JAM_BASE_URL ?? ''
const token = env.JAM_IDENTITY_TOKEN ?? ''
const sessionId = env.JAM_AGENT_SESSION ?? 'default'
if (!jamBase) throw new Error('JAM_STATE_URL or JAM_BASE_URL is required')

const spec = (() => {
  try {
    return JSON.parse(env.JAM_CONNECTOR ?? '{}').model_spec ?? {}
  } catch {
    return {}
  }
})()
const policy: Policy = env.JAM_AGENT_POLICY ? JSON.parse(env.JAM_AGENT_POLICY) : (spec.policy ?? {})

let systemPrompt = 'You are a Jam studio agent. Answer people with the send tool; your final text is posted nowhere.'
if (env.JAM_AGENT_CONTEXT_FILE) {
  try {
    systemPrompt += '\n\n' + readFileSync(env.JAM_AGENT_CONTEXT_FILE, 'utf8')
  } catch {
    // no context core delivered
  }
}

const turn: TurnState = { sent: false }
const agent = new Agent({
  model: makeModel(env),
  systemPrompt,
  printer: false,
  tools: [...intercomTools({ base: env.JAM_INTERCOM_URL ?? env.JAM_BASE_URL ?? jamBase, token, socket: env.JAM_AGENT_SOCKET }, turn), bash],
  // 'message' saves after every message, so a crash mid-turn loses at most
  // the in-flight model reply.
  sessionManager: new SessionManager({ sessionId, storage: new JamStorage(jamBase, token), saveLatestOn: 'message' }),
})
installPolicy(agent, policy, (tool, d) => {
  if (!d.allowed) log(`policy refused ${tool}: ${d.reason}`)
})
agent.addHook(AfterToolCallEvent, (ev) => {
  out({
    type: 'user',
    message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: ev.toolUse.toolUseId, is_error: ev.result.status === 'error', content: JSON.stringify(ev.result.content).slice(0, 2000) }] },
    parent_tool_use_id: null,
  })
})

const queue: string[] = []
let running = false

async function runTurn(text: string): Promise<void> {
  turn.sent = false
  turn.lastTo = undefined
  turn.directives = undefined
  let final = ''
  let ok = false
  // claude emits system/init at the start of every turn; the claude Harness
  // maps it to EventTurnStart.
  out({ type: 'system', subtype: 'init', session_id: sessionId, model: agent.model.modelId, messages: agent.messages.length })
  try {
    for await (const ev of agent.stream(text)) {
      if (ev.type === 'modelMessageEvent') {
        const content = ev.message.content.flatMap((b): Record<string, unknown>[] => {
          if (b.type === 'textBlock') return [{ type: 'text', text: b.text }]
          if (b.type === 'toolUseBlock') return [{ type: 'tool_use', id: b.toolUseId, name: b.name, input: b.input }]
          return []
        })
        final = content.filter((b) => b.type === 'text').map((b) => b.text).join('')
        out({ type: 'assistant', message: { role: 'assistant', content }, parent_tool_use_id: null })
      } else if (ev.type === 'agentResultEvent') {
        ok = ev.result.stopReason !== 'cancelled'
      }
    }
  } catch (err) {
    log(`turn failed: ${(err as Error).message}`)
    final = (err as Error).message
  }
  out({
    type: 'result',
    subtype: ok ? 'success' : 'error_during_execution',
    is_error: !ok,
    result: final,
    queued_turn_count: queue.length,
    jam_directives: turn.directives ?? null,
    jam_sent: turn.sent,
  })
}

async function drain(): Promise<void> {
  if (running) return
  running = true
  while (queue.length) await runTurn(queue.shift()!)
  running = false
}

// initialize restores the session from Jam before the first message.
await agent.initialize()
log(`session ${sessionId}: restored ${agent.messages.length} messages from Jam`)

const rl = readline.createInterface({ input: process.stdin })
rl.on('line', (line) => {
  if (!line.trim()) return
  let msg: { type?: string; request_id?: string; request?: { subtype?: string }; message?: { content?: unknown } }
  try {
    msg = JSON.parse(line)
  } catch {
    log('ignoring an unparseable stdin line')
    return
  }
  if (msg.type === 'user') {
    const c = msg.message?.content
    queue.push(typeof c === 'string' ? c : JSON.stringify(c))
    void drain()
  } else if (msg.type === 'control_request' && msg.request?.subtype === 'interrupt') {
    if (running) agent.cancel()
    out({ type: 'control_response', response: { subtype: 'success', request_id: msg.request_id } })
  }
})
rl.on('close', async () => {
  while (running || queue.length) await new Promise((r) => setTimeout(r, 50))
  process.exit(0)
})
