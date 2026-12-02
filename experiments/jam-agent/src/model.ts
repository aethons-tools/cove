// Model selection. JAM_AGENT_MODEL=scripted runs a deterministic stand-in
// for Claude (ScriptedModel); anything else is a Claude model id served
// through Jam's broker at ANTHROPIC_BASE_URL.
//
// The broker route is refused when the delivered model-spec's principal is
// the subscription pool: Anthropic's terms allow a Free/Pro/Max OAuth token
// only in Claude Code and Claude.ai, not in an Agent SDK or another harness.
// An API-key principal (Console key) or a Vertex/Bedrock principal is fine.

import { Model, type BaseModelConfig, type Message, type StreamOptions, type ModelStreamEvent } from '@strands-agents/sdk'
import { AnthropicModel } from '@strands-agents/sdk/models/anthropic'

export function principalOf(connectorJSON: string | undefined): string | undefined {
  if (!connectorJSON) return undefined
  try {
    return JSON.parse(connectorJSON)?.model_spec?.principal?.credential
  } catch {
    return undefined
  }
}

export function makeModel(env: NodeJS.ProcessEnv): Model {
  const id = env.JAM_AGENT_MODEL ?? 'scripted'
  if (id === 'scripted') return new ScriptedModel()
  const principal = principalOf(env.JAM_CONNECTOR)
  if (principal === 'pool') {
    throw new Error(
      'refusing to call Claude through the subscription pool: a pool principal is for Claude Code only (Anthropic Consumer Terms); bind an API-key, Vertex or Bedrock principal',
    )
  }
  // Through the broker the cove holds only its Jam identity token; the
  // broker swaps in the principal's credential.
  return new AnthropicModel({
    modelId: id,
    maxTokens: 8192,
    clientConfig: { baseURL: env.ANTHROPIC_BASE_URL, authToken: env.ANTHROPIC_AUTH_TOKEN, apiKey: null },
  })
}

// ScriptedModel answers from the conversation it is given, so it shows what
// the agent loop, tools, interrupts and restored history do without a live
// model. Commands (the latest user text):
//   remember <x>      reply "Noted"
//   recall            reply with every <x> remembered anywhere in the history
//   run <cmd>         call the bash tool
//   send <to> <text>  call the send tool
//   inbox             call the read tool
//   end <reason>      call turn_end with next: end
//   slow              stream 40 chunks, 250ms apart (interrupt me)
// After a tool result it reports the result and ends the turn.
export class ScriptedModel extends Model<BaseModelConfig> {
  private config: BaseModelConfig = { modelId: 'scripted' }
  updateConfig(c: BaseModelConfig): void {
    this.config = { ...this.config, ...c }
  }
  getConfig(): BaseModelConfig {
    return this.config
  }

  async *stream(messages: Message[], options?: StreamOptions): AsyncIterable<ModelStreamEvent> {
    const last = messages.at(-1)
    yield { type: 'modelMessageStartEvent', role: 'assistant' }
    const result = last?.content.find((b) => b.type === 'toolResultBlock')
    if (result) {
      const body = JSON.stringify(result.content.map((c) => ('text' in c ? c.text : 'json' in c ? c.json : c))).slice(0, 300)
      yield* text(`tool ${result.status}: ${body}`)
      yield { type: 'modelMessageStopEvent', stopReason: 'endTurn' }
      return
    }
    const said = userText(last)
    const [cmd, ...rest] = said.trim().split(/\s+/)
    const arg = rest.join(' ')
    switch (cmd) {
      case 'remember':
        yield* text(`Noted: ${arg}`)
        break
      case 'recall': {
        const notes = messages.filter((m) => m.role === 'user').map(userText).filter((t) => t.startsWith('remember ')).map((t) => t.slice(9))
        yield* text(`I hold ${messages.length} messages; you asked me to remember: ${notes.length ? notes.join('; ') : '(nothing)'}`)
        break
      }
      case 'run':
        yield* toolUse('bash', { mode: 'execute', command: arg })
        return
      case 'send':
        yield* toolUse('send', { to: rest[0], text: rest.slice(1).join(' ') })
        return
      case 'inbox':
        yield* toolUse('read', { limit: 5 })
        return
      case 'end':
        yield* toolUse('turn_end', { next: 'end', reason: arg || 'done' })
        return
      case 'slow':
        for (let i = 1; i <= 40; i++) {
          await sleep(250, options?.cancelSignal)
          yield* text(`chunk ${i} `)
        }
        break
      default:
        yield* text(`echo: ${said}`)
    }
    yield { type: 'modelMessageStopEvent', stopReason: 'endTurn' }
  }
}

function userText(m: Message | undefined): string {
  if (!m) return ''
  return m.content.map((b) => (b.type === 'textBlock' ? b.text : '')).join('')
}

function* text(t: string): Generator<ModelStreamEvent> {
  yield { type: 'modelContentBlockStartEvent' }
  yield { type: 'modelContentBlockDeltaEvent', delta: { type: 'textDelta', text: t } }
  yield { type: 'modelContentBlockStopEvent' }
}

function* toolUse(name: string, input: unknown): Generator<ModelStreamEvent> {
  yield { type: 'modelContentBlockStartEvent', start: { type: 'toolUseStart', name, toolUseId: `tu_${Date.now()}` } }
  yield { type: 'modelContentBlockDeltaEvent', delta: { type: 'toolUseInputDelta', input: JSON.stringify(input) } }
  yield { type: 'modelContentBlockStopEvent' }
  yield { type: 'modelMessageStopEvent', stopReason: 'toolUse' }
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason)
    const t = setTimeout(resolve, ms)
    signal?.addEventListener('abort', () => (clearTimeout(t), reject(signal.reason)), { once: true })
  })
}
