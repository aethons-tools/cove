// Co-editing: each open page is a Yjs document, synced to the editors over a
// WebSocket (/sync/<topic>/<path>), written to the file 500 ms after the last
// edit, and fed the session's edits from disk.
//
// Not built yet (manual-specboard.adoc, Co-editing): mount is the seam the
// server calls at start. It adds the module's routes with app.route(method,
// pattern, handler) and listens on app.events (it will take over 'page-saved'
// and, from the 'server' event, the WebSocket upgrade to /sync).
export function mount (app) {}
