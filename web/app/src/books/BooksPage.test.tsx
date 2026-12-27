import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import { serveTree } from "./tree/serve";

const tabs = [...boot.tabs, { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);

describe("the Books view", () => {
  it("renders a book with no marks-model code path", async () => {
    serveTree();
    open("/app/user/p/jam/books");
    expect(await screen.findByRole("heading", { name: "Start" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Pages" })).toBeInTheDocument();
  });

  it("says the books are being moved for a project still on the marks model", async () => {
    serveTree();
    server.use(http.get("/app/user/api/projects/jam/books", () => HttpResponse.json({ error: "this project's books aren't on the block model yet", code: "conflict" }, { status: 409 })));
    open("/app/user/p/jam/books");
    expect(await screen.findByText("This project's books are being moved; try again shortly.")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Pages" })).toBeNull();
  });
});
