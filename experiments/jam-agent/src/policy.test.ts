import { test } from 'node:test'
import assert from 'node:assert/strict'
import { decide, ruleMatches } from './policy.ts'

test('rule matching', () => {
  const cases: [string, string, string | undefined, boolean][] = [
    ['Bash', 'Bash', 'ls', true],
    ['Bash(rm:*)', 'Bash', 'rm -rf /', true],
    ['Bash(rm:*)', 'Bash', 'rm', true],
    ['Bash(rm:*)', 'Bash', 'ls; rm x', false],
    ['Bash(rm:*)', 'Bash', 'rmdir x', false],
    ['Bash(npm run:*)', 'Bash', 'npm run test', true],
    ['Bash(npm run:*)', 'Bash', 'npm runx', false],
    ['Bash(*:*)', 'Bash', 'ls -l', true],
    ['Bash(git *:*)', 'Bash', 'git push origin main', true],
    ['Bash(git *:*)', 'Bash', 'gitk', false],
    ['Bash(git push *)', 'Bash', 'git push origin main', true],
    ['Bash(git push *)', 'Bash', 'git status', false],
    ['Bash(*)', 'Bash', undefined, true],
    ['Bash(ls)', 'Bash', undefined, false],
    ['mcp__messaging', 'mcp__messaging__send', undefined, true],
    ['mcp__messaging', 'mcp__messagingx__send', undefined, false],
    ['mcp__messaging__send', 'mcp__messaging__read', undefined, false],
    ['Read', 'Bash', 'ls', false],
  ]
  for (const [rule, name, arg, want] of cases) {
    assert.equal(ruleMatches(rule, name, arg), want, `${rule} vs ${name}(${arg})`)
  }
})

test('deny wins in bypassPermissions', () => {
  const p = { deny: ['Bash(rm:*)'] }
  assert.equal(decide(p, 'bash', { mode: 'execute', command: 'rm -rf x' }).allowed, false)
  assert.equal(decide(p, 'bash', { mode: 'execute', command: 'ls' }).allowed, true)
})

test('deny wins over allow', () => {
  const p = { mode: 'dontAsk', allow: ['Bash'], deny: ['Bash(curl *)'] }
  assert.equal(decide(p, 'bash', { command: 'curl x' }).allowed, false)
  assert.equal(decide(p, 'bash', { command: 'ls' }).allowed, true)
})

test('non-bypass mode needs an allow rule; the intercom is always allowed', () => {
  const p = { mode: 'default', allow: ['Bash(ls*)'] }
  assert.equal(decide(p, 'bash', { command: 'ls -l' }).allowed, true)
  assert.equal(decide(p, 'bash', { command: 'cat x' }).allowed, false)
  assert.equal(decide(p, 'send', { body: 'hi' }).allowed, true)
  assert.equal(decide(p, 'turn_end', {}).allowed, true)
})

test('intercom can be denied by name', () => {
  const p = { deny: ['mcp__messaging__send(user:*)'] }
  assert.equal(decide(p, 'send', { body: 'hi', to: 'user:you' }).allowed, false)
  assert.equal(decide(p, 'send', { body: 'hi', to: 'channel:x' }).allowed, true)
})

test('compound Bash commands are checked per subcommand', () => {
  assert.equal(decide({ deny: ['Bash(rm:*)'] }, 'bash', { command: 'ls && rm -rf x' }).allowed, false)
  assert.equal(decide({ deny: ['Bash(rm:*)'] }, 'bash', { command: 'ls | grep x; echo ok' }).allowed, true)
  const p = { mode: 'dontAsk', allow: ['Bash(ls*)', 'Bash(grep *)'] }
  assert.equal(decide(p, 'bash', { command: 'ls | grep x' }).allowed, true)
  assert.equal(decide(p, 'bash', { command: 'ls | curl x' }).allowed, false)
})

test('known gap: command substitution slips past a prefix deny', () => {
  // Claude Code's own matcher handles more of these; the spike's does not.
  assert.equal(decide({ deny: ['Bash(rm:*)'] }, 'bash', { command: 'echo $(rm -rf x)' }).allowed, true)
})
