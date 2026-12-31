import type { DockviewApi } from "dockview-react";
import type { TabParams } from "../dock/tab";
import { APP } from "../paths";

// The floating work item (the architecture book's stage page, The floating
// work item): a unit's work item pane over the stage, as a floating group
// of its own, item:<key>, which ⧉ docks like any group. Its panel is a work
// peek's (the work item part alone), its params marked item, so ItemPart
// draws the dialog (parts.tsx). The stage has one: opening another replaces
// it. DockRoute opens it for ?item= on a book's route, and a page's details
// for a unit or a spec.

// itemId is the id of the floating work item's panel for key.
export const itemId = (key: string) => `item:${key}`;

const isItem = (id: string) => id.startsWith("item:");

// openItem opens the floating work item of key over the stage: its panel
// forward when it's open, else in place of another's.
export function openItem(api: DockviewApi, key: string): void {
  const open = api.getPanel(itemId(key));
  if (open) {
    open.api.setActive();
    return;
  }
  for (const p of api.panels.filter((p) => isItem(p.id))) p.api.close();
  const box = api.activeGroup?.api.boundingBox;
  const width = 560;
  const p = api.addPanel({
    id: itemId(key), component: "tab", title: key,
    params: { kind: "work", param: key, peek: true, item: true } satisfies TabParams,
    // Near the right edge of the active group, as the status view's windows open.
    floating: { width, height: 640, ...(box && box.width > 0 ? { x: Math.max(box.left + 16, box.left + box.width - width - 48), y: box.top + 48 } : {}) },
  });
  p.group.locked = "no-drop-target";
}

// closeItem closes the floating work item of key, if it's open.
export function closeItem(api: DockviewApi, key: string): void {
  api.getPanel(itemId(key))?.api.close();
}

const BOOK_ROUTE = new RegExp(`^${APP}p/[^/?#]+/books(?:[/?#]|$)`);

// withItem is path with ?item=<key> when it's a book's route (without it,
// key undefined); any other path, or one that already is, is as it is.
export function withItem(path: string, key: string | undefined): string {
  if (!BOOK_ROUTE.test(path)) return path;
  const h = path.indexOf("#");
  const hash = h < 0 ? "" : path.slice(h);
  const rest = h < 0 ? path : path.slice(0, h);
  const s = rest.indexOf("?");
  const q = new URLSearchParams(s < 0 ? "" : rest.slice(s + 1));
  if ((q.get("item") ?? undefined) === key) return path;
  if (key) q.set("item", key);
  else q.delete("item");
  return (s < 0 ? rest : rest.slice(0, s)) + (q.size ? `?${q}` : "") + hash;
}
