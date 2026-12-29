import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import type { ScopeResponse } from "../api/types";

// Every test starts with these; server.use overrides them for one test.
// The title bar's scope picker reads the scope on every page: everything is
// in scope. Its Work tab reads the work tree for its dot: nothing in it.
export const allInScope: ScopeResponse = { common: true, hidden: [], projects: [] };
export const server = setupServer(
  http.get("/app/user/api/scope", () => HttpResponse.json(allInScope)),
  http.get("/app/user/api/work", () => HttpResponse.json({ units: [] })),
);
