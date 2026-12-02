// Policy enforces a model-spec's policy.allow / policy.deny rules from a
// Strands before-tool hook. The rules use Claude Code's permission-rule syntax
// (what a model-spec already holds), so a spec carries over unchanged:
//
//   Tool                   every call of Tool
//   Tool(specifier)        calls whose primary argument matches specifier;
//                          `*` is a wildcard, a trailing `:*` is a prefix match
//   mcp__server            every tool of an MCP server
//   mcp__server__tool      one MCP tool
//
// Native Strands tools are named in rules by their Claude Code name
// (claudeName), so `Bash(rm:*)` denies the Strands bash tool's `rm` commands
// and `mcp__messaging` allows the native intercom tools.
//
// Semantics follow the claude harness (modelspec.ClaudePolicyArgs): deny wins
// in every mode; bypassPermissions (or an empty mode) allows anything not
// denied; any other mode allows only what an allow rule (or alwaysAllowed)
// matches — the agent runs headless, so there is nobody to ask.

import { BeforeToolCallEvent, type Agent } from '@strands-agents/sdk'

export interface Policy {
  mode?: string
  allow?: string[]
  deny?: string[]
}

// alwaysAllowed mirrors the claude harness: the intercom is always allowed.
export const alwaysAllowed = ['mcp__messaging']

// claudeNames maps a native tool to the name a rule uses for it.
const claudeNames: Record<string, string> = {
  bash: 'Bash',
  send: 'mcp__messaging__send',
  read: 'mcp__messaging__read',
  commit: 'mcp__messaging__commit',
  turn_end: 'mcp__messaging__turn_end',
}

export function claudeName(tool: string): string {
  return claudeNames[tool] ?? tool
}

// primaryArg is the argument a Tool(specifier) rule matches against.
export function primaryArg(tool: string, input: unknown): string | undefined {
  if (input === null || typeof input !== 'object') return undefined
  const i = input as Record<string, unknown>
  for (const k of ['command', 'file_path', 'path', 'url', 'to']) {
    if (typeof i[k] === 'string') return i[k]
  }
  return undefined
}

interface Rule {
  tool: string
  spec?: string
}

function parseRule(r: string): Rule {
  const m = /^([^()]+)\((.*)\)$/.exec(r)
  return m ? { tool: m[1], spec: m[2] } : { tool: r }
}

function globToRegExp(name: string, spec: string): RegExp {
  // glob turns `*` into `.*` and escapes everything else.
  const glob = (s: string) => s.split('*').map((p) => p.replace(/[.+?^${}()|[\]\\]/g, '\\$&')).join('.*')
  // Bash's legacy prefix form: `npm run:*` matches `npm run` and
  // `npm run …`, but not `npm runx`: the prefix ends at a word boundary, as
  // in Claude Code. Elsewhere `:` is literal (`send(user:*)`).
  if (name === 'Bash' && spec.endsWith(':*')) return new RegExp(`^${glob(spec.slice(0, -2))}(\\s.*)?$`, 's')
  return new RegExp(`^${glob(spec)}$`, 's')
}

export function ruleMatches(rule: string, name: string, arg: string | undefined): boolean {
  const r = parseRule(rule)
  const nameMatches =
    r.tool === name || (r.tool.startsWith('mcp__') && !r.tool.slice(5).includes('__') && name.startsWith(r.tool + '__'))
  if (!nameMatches) return false
  if (r.spec === undefined || r.spec === '*') return true
  return arg !== undefined && globToRegExp(name, r.spec).test(arg)
}

// subcommands splits a shell command on ; && || | and newlines, as Claude
// Code does before matching Bash rules, so `ls && rm x` meets `Bash(rm:*)`.
// It is naive about quoting, $(…), backticks and `bash -c`: a spike, not a
// sandbox.
export function subcommands(cmd: string): string[] {
  return cmd
    .split(/\|\||&&|[;|\n]/)
    .map((c) => c.trim())
    .filter(Boolean)
}

export type Decision = { allowed: true } | { allowed: false; reason: string }

export function decide(p: Policy, tool: string, input: unknown): Decision {
  const name = claudeName(tool)
  const arg = primaryArg(name, input)
  // A Bash call is denied if the command or any subcommand matches a deny
  // rule, and allowed only if every subcommand matches an allow rule.
  const parts = name === 'Bash' && arg !== undefined ? subcommands(arg) : [arg]
  const deny = (p.deny ?? []).find((r) => [arg, ...parts].some((a) => ruleMatches(r, name, a)))
  if (deny) return { allowed: false, reason: `denied by policy.deny rule ${JSON.stringify(deny)}` }
  const mode = p.mode || 'bypassPermissions'
  if (mode === 'bypassPermissions') return { allowed: true }
  const allowRules = [...alwaysAllowed, ...(p.allow ?? [])]
  if (parts.every((a) => allowRules.some((r) => ruleMatches(r, name, a)))) return { allowed: true }
  return { allowed: false, reason: `not allowed: no policy.allow rule matches ${name} under mode ${mode}` }
}

// installPolicy registers the before-tool hook on agent. onDecision sees every
// decision (the agent writes refusals to stdout).
export function installPolicy(agent: Agent, p: Policy, onDecision?: (tool: string, d: Decision) => void): void {
  agent.addHook(BeforeToolCallEvent, (ev) => {
    const d = decide(p, ev.toolUse.name, ev.toolUse.input)
    onDecision?.(ev.toolUse.name, d)
    if (!d.allowed) ev.cancel = d.reason
  })
}
