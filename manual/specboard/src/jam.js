// post sends text to a conversation through Jam's /squawks, as the studio's
// session, the way `jam-studio-agent mcp` does: the identity token and Jam's
// address come from the environment (JAM_IDENTITY_TOKEN, JAM_RUNTIME_ADDR).
// The comments and checkpoints modules use it. Run node with
// NODE_USE_ENV_PROXY=1 and --use-system-ca (as `just specboard` does) so the
// request goes through the studio's proxy and trusts Jam's certificate.

// jamBaseURL is the https base URL for JAM_RUNTIME_ADDR: "host:443" drops the
// implied port; a value with a scheme (a test server) is used as is.
export function jamBaseURL (addr) {
  if (!addr) throw new Error('JAM_RUNTIME_ADDR is required')
  if (addr.includes('://')) return addr.replace(/\/+$/, '')
  return 'https://' + addr.replace(/:443$/, '')
}

export async function post (to, text, { env = process.env, fetch = globalThis.fetch } = {}) {
  const token = env.JAM_IDENTITY_TOKEN
  if (!token) throw new Error('JAM_IDENTITY_TOKEN is required')
  const res = await fetch(jamBaseURL(env.JAM_RUNTIME_ADDR) + '/squawks', {
    method: 'POST',
    headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' },
    body: JSON.stringify({ to, body: text, content_type: 'text/plain' }),
    signal: AbortSignal.timeout(30_000),
  })
  // Never echo the token: the error names the status only.
  if (!res.ok) throw new Error(`Jam messages: unexpected status ${res.status}`)
  const body = await res.text()
  return body ? JSON.parse(body) : {}
}
