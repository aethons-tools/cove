import { test } from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { AddressInfo } from 'node:net'
import { intercomTools, type TurnState } from './intercom.ts'

// fakeJam serves /squawks on TCP and the agent socket on a unix socket; the
// socket answers 204, as jam-studio-agent's does.
async function fakeJam() {
  const posted: { to?: string }[] = []
  const jam = http.createServer((req, res) => {
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      posted.push(JSON.parse(body || '{}'))
      res.writeHead(200, { 'content-type': 'application/json' })
      res.end('{"id":"1"}')
    })
  })
  await new Promise<void>((r) => jam.listen(0, '127.0.0.1', r))
  const socket = join(mkdtempSync(join(tmpdir(), 'jam-agent-')), 'agent.sock')
  const sock = http.createServer((req, res) => {
    req.resume()
    req.on('end', () => (res.writeHead(204), res.end()))
  })
  await new Promise<void>((r) => sock.listen(socket, r))
  const base = `http://127.0.0.1:${(jam.address() as AddressInfo).port}`
  return { base, socket, posted, close: () => (jam.close(), sock.close()) }
}

test('turn_end accepts the socket answering 204', async () => {
  const j = await fakeJam()
  try {
    const turn: TurnState = { sent: false }
    const [, , , turnEnd] = intercomTools({ base: j.base, token: 't', socket: j.socket }, turn)
    assert.deepEqual(await turnEnd.invoke({ next: 'end', reason: 'done' }), { ok: true })
    assert.deepEqual(turn.directives, { next: 'end', reason: 'done' })
  } finally {
    j.close()
  }
})

test('send without to goes where the turn last sent; the first send needs one', async () => {
  const j = await fakeJam()
  try {
    const turn: TurnState = { sent: false }
    const [send] = intercomTools({ base: j.base, token: 't', socket: j.socket }, turn)
    await assert.rejects(send.invoke({ text: 'hi' }), /needs a `to`/)
    await send.invoke({ text: 'one', to: 'user:you' })
    await send.invoke({ text: 'two' })
    assert.deepEqual(
      j.posted.map((p) => p.to),
      ['user:you', 'user:you'],
    )
  } finally {
    j.close()
  }
})
