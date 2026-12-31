import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";
import { APP } from "../paths";

// The floating work item (the architecture book's stage page, The floating
// work item): a unit's work item pane over the stage, as a floating group
// of its own, item:<key>, which ⧉ docks like any group. itemFloat is its
// definition, which the stage's float registry (FLOAT_DEFS) registers: the
// stage draws Float for a float's param, and opens it for ?item= on a
// book's route, and a page's details for a unit or a spec.

// FloatProps are what the stage gives a float: its param (here a unit's
// key), and close, which closes it.
export interface FloatProps {
  param: string;
  close(): void;
}

// The dialog is in StageParts.tsx, which uses the stage: importing it here
// would be a cycle once the stage registers itemFloat.
const ItemFloat = lazy(() => import("./StageParts").then((m) => ({ default: m.ItemFloat })));

export const itemFloat = {
  name: "item",
  // id is the id of the float's panel for key.
  id: (key: string) => `item:${key}`,
  title: (key: string) => key,
  // search is the route's search parameter that names the float's param.
  search: "item",
  size: { width: 560, height: 640 },
  Float: (props: FloatProps) => <Suspense fallback={<Loader m="md" size="sm" />}><ItemFloat {...props} /></Suspense>,
};

const BOOK_ROUTE = new RegExp(`^${APP}p/[^/?#]+/books(?:[/?#]|$)`);

// withItem is path with ?item=<key> when it's a book's route with no
// ?item=; any other path, or one with an ?item= already, is as it is.
export const withItem = (path: string, key: string) => editItem(path, (item) => item ?? key);

// withoutItem is path without ?item=<key>; with another ?item=, or none,
// it is as it is.
export const withoutItem = (path: string, key: string) => editItem(path, (item) => (item === key ? undefined : item));

// editItem is path, a book's route, with its ?item= as f makes it; any
// other path is as it is.
function editItem(path: string, f: (item: string | undefined) => string | undefined): string {
  if (!BOOK_ROUTE.test(path)) return path;
  const h = path.indexOf("#");
  const hash = h < 0 ? "" : path.slice(h);
  const rest = h < 0 ? path : path.slice(0, h);
  const s = rest.indexOf("?");
  const q = new URLSearchParams(s < 0 ? "" : rest.slice(s + 1));
  const item = q.get("item") ?? undefined;
  const to = f(item);
  if (to === item) return path;
  if (to) q.set("item", to);
  else q.delete("item");
  return (s < 0 ? rest : rest.slice(0, s)) + (q.size ? `?${q}` : "") + hash;
}
