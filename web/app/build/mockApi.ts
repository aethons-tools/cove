import type { Plugin } from "vite";

// MockApi is the mock API's record of the requests it had no mock for, as
// "METHOD /path?query", so a screenshot of a page missing one fails
// (scripts/shot.mjs) instead of shooting the page's error state.
export interface MockApi {
  misses: string[];
}

// EventStream is a mock answered as Server-Sent Events, in order.
export interface EventStream {
  eventStream: { event: string; data: string }[];
}

// Handler is a mock that answers with what it returns for the request's JSON
// body (undefined with none), so a mock can keep state across requests, such
// as a PUT that a later GET reads back. Returning undefined answers null.
export type Handler = (body: unknown) => unknown;

const isStream = (v: unknown): v is EventStream =>
  typeof v === "object" && v !== null && Array.isArray((v as EventStream).eventStream);

// mockApi answers the app's API routes (/app/user/api/, /app/admin/api/), its
// event streams (/app/user/session/) and a board's routes
// (/app/user/boards/<id>/: elements, thumbnail) from a module's `mocks`
// (src/shots/mocks.ts: "METHOD /path[?query]" → JSON), loaded through Vite so
// it reuses the tests' TypeScript fixtures. A Handler mock answers with what
// it returns. A data: URL string answers as its bytes, with its type. A mock that is an EventStream
// answers as Server-Sent Events: its events, then the end of the response
// (with a day's retry, so the browser doesn't reconnect during a shot).
// Anything else under those routes answers the API's 404, is logged and is
// recorded in the plugin's api.misses.
export function mockApi(module: string): Plugin & { api: MockApi } {
  const api: MockApi = { misses: [] };
  return {
    name: "jam-mock-api",
    api,
    configureServer(server) {
      server.middlewares.use(async (req, res, next) => {
        const url = new URL(req.url ?? "/", "http://localhost");
        if (!/^\/app\/((user|admin)\/api|user\/session|user\/boards\/[^/]+)\//.test(url.pathname)) return next();
        const { mocks } = (await server.ssrLoadModule(module)) as { mocks: Record<string, unknown> };
        const key = `${req.method} ${url.pathname}`;
        let body = mocks[key + url.search] ?? mocks[key];
        if (typeof body === "function") body = (body as Handler)(await readJSON(req)) ?? null;
        const data = typeof body === "string" ? /^data:([^;,]+);base64,(.*)$/.exec(body) : null;
        if (data) {
          res.setHeader("Content-Type", data[1]!);
          res.end(Buffer.from(data[2]!, "base64"));
          return;
        }
        if (isStream(body)) {
          res.setHeader("Content-Type", "text/event-stream");
          res.end("retry: 86400000\n\n" + body.eventStream.map((e) => `event: ${e.event}\ndata: ${e.data}\n\n`).join(""));
          return;
        }
        res.setHeader("Content-Type", "application/json");
        if (body === undefined) {
          server.config.logger.warn(`mock-api: no mock for ${key}${url.search}`);
          api.misses.push(key + url.search);
          res.statusCode = 404;
          res.end(JSON.stringify({ error: "no mock", code: "not_found" }));
          return;
        }
        res.end(JSON.stringify(body));
      });
    },
  };
}

// readJSON is a request's JSON body; undefined when it has none or it isn't
// JSON.
async function readJSON(req: AsyncIterable<unknown>): Promise<unknown> {
  let text = "";
  for await (const chunk of req) text += String(chunk);
  try {
    return text ? JSON.parse(text) : undefined;
  } catch {
    return undefined;
  }
}
