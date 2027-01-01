import { describe, expect, it } from "vitest";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { loadElements, saveElements } from "./api";

describe("boards api", () => {
  it("loadElements GETs elements since a seq", async () => {
    const seen: string[] = [];
    server.use(http.get("/app/user/boards/brd_1/elements", ({ request }) => {
      seen.push(new URL(request.url).search);
      return HttpResponse.json({ seq: 3, elements: [{ id: "a" }] });
    }));
    expect(await loadElements("brd_1", 0)).toEqual({ seq: 3, elements: [{ id: "a" }] });
    expect(seen).toEqual(["?since=0"]);
  });

  it("saveElements POSTs the batch as elements", async () => {
    const seen: unknown[] = [];
    server.use(http.post("/app/user/boards/brd_1/elements", async ({ request }) => {
      seen.push(await request.json());
      return HttpResponse.json({ lost: [] });
    }));
    const els = [{ id: "a", version: 1 }, { id: "b", version: 2 }];
    await saveElements("brd_1", els.map((e) => ({ ...e, json: JSON.stringify(e) })));
    expect(seen).toEqual([{ elements: els }]);
  });

  it("a refusal names the status", async () => {
    server.use(
      http.post("/app/user/boards/brd_1/elements", () => HttpResponse.json({ error: "no" }, { status: 409 })),
      http.get("/app/user/boards/brd_1/elements", () => HttpResponse.json({ error: "no" }, { status: 404 })),
    );
    await expect(saveElements("brd_1", [])).rejects.toThrow("save failed (409)");
    await expect(loadElements("brd_1", 0)).rejects.toThrow("load failed (404)");
  });
});
