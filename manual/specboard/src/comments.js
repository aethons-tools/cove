// Comments: line comments anchored to their text, kept in
// .specboard/comments/<topic>.json, posted to the topic's conversation with
// post() (jam.js), and listed by `just specboard pending`.
//
// Not built yet (manual-specboard.adoc, Comments): mount is the seam the
// server calls at start; it adds the module's routes with
// app.route(method, pattern, handler) and listens on app.events.
export function mount (app) {}

// pending is what waits for the session (new comments and Proposes), as
// lines for `just specboard pending` to print; none yet.
export async function pending (root) {
  return []
}
