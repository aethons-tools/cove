// JamStorage is a Strands Storage backend that keeps the agent's session
// snapshots in Jam, not on the studio's disk. Strands' SessionManager wraps
// any Storage (write/read/delete/list over opaque keys) in its snapshot
// layout, so this is the whole session repository: four HTTP calls.
//
// Jam has no such endpoint today; the spike's stub (stub/jam-stub.ts) serves
//   PUT|GET|DELETE <base>/session-state/<key>   one object
//   GET            <base>/session-state?prefix=  key list (JSON array)
// authenticated with the cove's identity token, as the intercom is.

import type { Storage } from '@strands-agents/sdk'

export class JamStorage implements Storage {
  constructor(
    private readonly base: string,
    private readonly token: string,
  ) {}

  private url(key: string): string {
    return `${this.base}/session-state/${key.split('/').map(encodeURIComponent).join('/')}`
  }

  private async req(method: string, url: string, body?: Uint8Array): Promise<Response> {
    const res = await fetch(url, {
      method,
      body: body as BodyInit | undefined,
      headers: { authorization: `Bearer ${this.token}` },
    })
    if (res.status >= 500 || (res.status >= 400 && res.status !== 404)) {
      throw new Error(`Jam session-state ${method} ${url}: ${res.status}`)
    }
    return res
  }

  async write(key: string, data: Uint8Array): Promise<void> {
    await this.req('PUT', this.url(key), data)
  }

  async read(key: string): Promise<Uint8Array | null> {
    const res = await this.req('GET', this.url(key))
    if (res.status === 404) return null
    return new Uint8Array(await res.arrayBuffer())
  }

  async delete(key: string): Promise<void> {
    await this.req('DELETE', this.url(key))
  }

  async list(prefix: string): Promise<string[]> {
    const res = await this.req('GET', `${this.base}/session-state?prefix=${encodeURIComponent(prefix)}`)
    return (await res.json()) as string[]
  }
}
