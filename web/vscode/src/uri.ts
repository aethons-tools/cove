// Routes for the extension's URI handler: <scheme>://aethons.jam/<path>.

// SESSION_ID_RE is internal/ident's session id.
export const SESSION_ID_RE = /^ses_[0-7][0-9a-hjkmnp-tv-z]{25}$/;

export type Route =
  | { kind: "auth"; query: URLSearchParams }
  | { kind: "session"; id: string; jam: string } // jam: the link's Jam URL ("" = jam.url)
  | { kind: "bad"; reason: string };

export function route(path: string, query: string): Route {
  if (path === "/auth") return { kind: "auth", query: new URLSearchParams(query) };
  const m = /^\/session\/([^/]+)$/.exec(path);
  if (m) {
    const id = m[1]!;
    if (!SESSION_ID_RE.test(id)) return { kind: "bad", reason: "not a session id" };
    return { kind: "session", id, jam: new URLSearchParams(query).get("jam") ?? "" };
  }
  return { kind: "bad", reason: `unknown path ${path}` };
}
