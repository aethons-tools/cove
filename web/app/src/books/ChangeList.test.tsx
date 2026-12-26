import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { MemoryRouter } from "react-router";
import type { TreeChange } from "../api/tree";
import { ChangeList, changeHref } from "./ChangeList";

const spec = "/app/user/p/jam/books?v=COV-1";
const two: TreeChange[] = [
  { page: "p2", node: "n7", kind: "changed", line: "help/start.md: changed a paragraph" },
  { page: "p3", node: "n8", kind: "added", line: "help/usage.md: added a row" },
];
const show = (changes: TreeChange[]) => render(<MantineProvider><MemoryRouter><ChangeList changes={changes} href={(c) => changeHref(spec, c)} /></MemoryRouter></MantineProvider>);

describe("ChangeList", () => {
  it("lists one line per change, each a link to its node", () => {
    show(two);
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getAllByRole("link")).toHaveLength(2);
    expect(screen.getByRole("link", { name: two[0]!.line })).toHaveAttribute("href", "/app/user/p/jam/books/-/p2?v=COV-1#n7");
  });

  it("says when there are no changes", () => {
    show([]);
    expect(screen.getByText("No changes yet.")).toBeInTheDocument();
    expect(screen.queryByRole("list")).toBeNull();
  });

  it("shows a nav change as a plain line", () => {
    show([{ page: "", kind: "nav", line: "changed the nav of Help: added New" }]);
    expect(screen.getByRole("listitem")).toHaveTextContent("changed the nav of Help: added New");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("makes change links from a spec URL", () => {
    expect(changeHref(spec, { page: "p2", node: "n7", kind: "changed", line: "x" })).toBe("/app/user/p/jam/books/-/p2?v=COV-1#n7");
    expect(changeHref("/elsewhere", { page: "p2", kind: "changed", line: "x" })).toBeUndefined();
    expect(changeHref(spec, { page: "", kind: "nav", line: "x" })).toBeUndefined();
  });
});
