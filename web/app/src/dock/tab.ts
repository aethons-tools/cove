import { createContext, useContext } from "react";
import type { TabKind } from "./kinds";

// A stage tab's own state, which its parts share (the architecture book's
// stage page, The shared panes): a book tab's toc, page, and details show one
// location, its params' page and spec. The tab's Inner provides it.

// TabParams are a stage panel's dockview params: its kind and param, whether
// it's pinned, and whether it's the peek (with its conversation's session,
// for its parts); a kind's parts may keep more.
export interface TabParams {
  kind: TabKind;
  param: string;
  pinned?: boolean;
  peek?: boolean;
  session?: boolean;
  [key: string]: unknown;
}

// splitBook splits a book tab's param, <project>/<book>; a param with no
// book (a Books route that names none) is the project alone.
export function splitBook(param: string): { project: string; book?: string } {
  const i = param.indexOf("/");
  return i < 0 ? { project: param } : { project: param.slice(0, i), book: param.slice(i + 1) || undefined };
}

export interface TabValue {
  params: TabParams;
  // visible is whether the tab is in front of its stage group (true when
  // left out).
  visible?: boolean;
  // setParams merges patch into the tab's params (a key set to undefined is
  // dropped).
  setParams(patch: Record<string, unknown>): void;
}

export const TabContext = createContext<TabValue | null>(null);

export function useTab(): TabValue {
  const t = useContext(TabContext);
  if (!t) throw new Error("useTab outside a stage tab");
  return t;
}
