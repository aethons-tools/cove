import { describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http } from "msw";
import type { ReactNode } from "react";
import { server } from "../test/server";
import type { RailResponse } from "../api/types";
import { useRail } from "./useRail";

// A rail drawn afresh starts from another selection's cached rail only in
// the drawer: a wide rail would show that selection's unread counts.

const other: RailResponse = { unreadTotal: 7, history: [], me: [], work: [], agents: [] };

function setup(drawer: boolean) {
  // The rail never answers: what the hook shows is its placeholder.
  server.use(http.get("/app/user/api/rail", () => new Promise<Response>(() => {})));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["rail", "chn_other"], other);
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  return renderHook(() => useRail("chn_here", { drawer }), { wrapper }).result;
}

describe("useRail", () => {
  it("doesn't seed a wide rail with another selection's cached rail", () => {
    const result = setup(false);
    expect(result.current.data).toBeUndefined();
    expect(result.current.isPending).toBe(true);
  });

  it("seeds the drawer's rail with the newest cached rail", () => {
    const result = setup(true);
    expect(result.current.data).toEqual(other);
    expect(result.current.isPlaceholderData).toBe(true);
  });
});
