import { useState, type DragEvent, type ReactNode } from "react";
import { BooksLink } from "./where";

// NavItem is an entry of a book's nav: a link to a page (by its id), a link
// outside the books, or a heading over the items under it, which an item can
// be moved into. mark says a request adds it ("new") or removes it ("old") in
// the version shown. An entry of the nav has at, its place in the nav (an
// index per level); a page under Other pages has none.
export type NavItem = { title: string; page?: string; url?: string; items: NavItem[]; mark?: "new" | "old"; at?: number[]; heading?: boolean };

// TreeFrom is what a move in the tree takes: an entry of the nav, by its
// place, or a page from Other pages, by its id.
export type TreeFrom = { at: number[] } | { page: string };

// TreeTo is where a move in the tree puts it: in the heading at parent ([]
// for the nav's top), before its entry index, or last with none.
export type TreeTo = { parent: number[]; index?: number };

// TreeMoves is what an item's menu moves it by: from, the item, and up and
// down, before the sibling above it and after the one below, when it has one.
export type TreeMoves = { from: TreeFrom; up?: TreeTo; down?: TreeTo };

type Menu = (page: string, title: string, moves: TreeMoves) => ReactNode;
type FolderMenu = (item: NavItem, moves: TreeMoves) => ReactNode;
type Where = "before" | "after" | "into";

// PageTree is a book's nav, with the open page highlighted, and the pages no
// nav entry lists under Other pages. Pages go by id: open, href and menu take one. An entry a
// request adds shows in green, one it removes struck through in red. In edit
// mode, menu is each page's menu, folderMenu each heading's, and top the
// tree's first row; with onMove, an entry of the nav or a page from Other
// pages can be dragged before or after an entry, or into a heading. canMove
// says where it can't go, and a line or the heading shows where it lands.
export function PageTree({ navs, other, open, href, menu, folderMenu, top, onMove, canMove = () => true }: {
  navs: NavItem[][];
  other: NavItem[];
  open: string; // the open page's id
  href: (page: string) => string;
  menu?: Menu;
  folderMenu?: FolderMenu;
  top?: ReactNode;
  onMove?: (from: TreeFrom, to: TreeTo) => void;
  canMove?: (from: TreeFrom, to: TreeTo) => boolean;
}) {
  const [from, setFrom] = useState<TreeFrom>();
  const [over, setOver] = useState<{ at: string; where: Where }>();
  // fits is the item dragged, if it can land at the entry at a place: not on itself, nor where canMove refuses.
  const fits = (at: number[], where: Where) => (from && !("at" in from && sameAt(from.at, at)) && canMove(from, targetOf(at, where)) ? from : undefined);
  const drag: Drag | undefined = onMove && {
    over,
    start: (f) => setFrom(f),
    hover: (at, where) => {
      if (!fits(at, where)) return false;
      if (over?.at !== at.join(".") || over.where !== where) setOver({ at: at.join("."), where });
      return true;
    },
    leave: (at) => setOver((o) => (o?.at === at.join(".") ? undefined : o)),
    drop: (at, where) => {
      const f = fits(at, where);
      if (f) onMove(f, targetOf(at, where));
      setFrom(undefined);
      setOver(undefined);
    },
    end: () => {
      setFrom(undefined);
      setOver(undefined);
    },
  };
  const props = { open, href, menu, folderMenu, drag };
  return (
    <nav className="book-tree" aria-label="Pages">
      {top && <div className="book-tree-top">{top}</div>}
      {navs.map((items, i) => <Items key={i} items={items} {...props} />)}
      {other.length > 0 && (
        <>
          <div className="book-tree-head">Other pages</div>
          <Items items={other} {...props} folderMenu={undefined} />
        </>
      )}
    </nav>
  );
}

// Drag is the tree's drag and drop: where the item dragged would land (over,
// the place joined with "."), and the handlers of a row's drag events, by
// its place. hover says whether the item can land there.
type Drag = {
  over?: { at: string; where: Where };
  start: (from: TreeFrom) => void;
  hover: (at: number[], where: Where) => boolean;
  leave: (at: number[]) => void;
  drop: (at: number[], where: Where) => void;
  end: () => void;
};

// targetOf is where a drop on the entry at a place puts the item.
function targetOf(at: number[], where: Where): TreeTo {
  if (where === "into") return { parent: at };
  const i = at.at(-1)!;
  return { parent: at.slice(0, -1), index: where === "before" ? i : i + 1 };
}

// whereIn is where a drop at the pointer's height lands on a row: into a
// heading in its middle half, else before the row in its top half and after
// it in its bottom one.
function whereIn(e: DragEvent<HTMLElement>, heading: boolean): Where {
  const r = e.currentTarget.getBoundingClientRect();
  const y = r.height ? (e.clientY - r.top) / r.height : 0.5;
  if (heading && y > 0.25 && y < 0.75) return "into";
  return y < 0.5 ? "before" : "after";
}

const sameAt = (a: number[], b: number[]) => a.length === b.length && a.every((n, k) => b[k] === n);

function Items({ items, open, href, menu, folderMenu, drag }: {
  items: NavItem[]; open: string; href: (page: string) => string; menu?: Menu; folderMenu?: FolderMenu; drag?: Drag;
}) {
  // The siblings shown above and below each item, the places Move up and Move down go by.
  const placed = items.map((i) => i.at).filter((at) => at !== undefined);
  const movesOf = (item: NavItem): TreeMoves => {
    if (!item.at) return { from: { page: item.page ?? "" } };
    const k = placed.indexOf(item.at);
    const above = placed[k - 1];
    const below = placed[k + 1];
    return { from: { at: item.at }, ...(above && { up: targetOf(above, "before") }), ...(below && { down: targetOf(below, "after") }) };
  };
  return (
    <ul>
      {items.map((item, i) => {
        const here = !!item.page && item.page === open;
        const heading = !!item.heading; // a folder, which an item can be dropped into
        const at = item.at;
        const key = at?.join(".");
        const cls = [item.mark && `mark-${item.mark}`, drag?.over && drag.over.at === key && `drop-${drag.over.where}`].filter(Boolean).join(" ") || undefined;
        // In edit mode an entry of the nav, and a page from Other pages, drags.
        const from: TreeFrom | undefined = drag && (at ? { at } : item.page ? { page: item.page } : undefined);
        const row = item.page
          ? <><BooksLink to={href(item.page)} className={here ? "on" : undefined} aria-current={here ? "page" : undefined} draggable={from ? false : undefined}>{item.title}</BooksLink>{menu?.(item.page, item.title, movesOf(item))}</>
          : item.url
            ? <a href={item.url} target="_blank" rel="noreferrer" draggable={from ? false : undefined}>{item.title}</a>
            : <><span className="book-tree-head">{item.title}</span>{item.at && folderMenu?.(item, movesOf(item))}</>;
        return (
          <li key={i} className={cls}>
            {drag && from
              ? (
                <div className="book-tree-row" draggable
                  onDragStart={(e) => {
                    e.dataTransfer.effectAllowed = "move";
                    // A type of its own, so a row dropped on the editor types nothing there.
                    e.dataTransfer.setData("application/x-cove-tree", item.title);
                    drag.start(from);
                  }}
                  onDragOver={(e) => {
                    if (at && drag.hover(at, whereIn(e, heading))) {
                      e.preventDefault();
                      e.dataTransfer.dropEffect = "move";
                    }
                  }}
                  onDragLeave={() => at && drag.leave(at)}
                  onDrop={(e) => {
                    if (!at) return;
                    e.preventDefault();
                    drag.drop(at, whereIn(e, heading));
                  }}
                  onDragEnd={drag.end}>
                  {row}
                </div>
              )
              : row}
            {item.items.length > 0 && <Items items={item.items} open={open} href={href} menu={menu} folderMenu={folderMenu} drag={drag} />}
          </li>
        );
      })}
    </ul>
  );
}
