import type { ReactNode } from "react";
import { BooksLink } from "./where";

// NavItem is an entry of a book's nav: a link to a page (path, in the book),
// or a heading over the items under it. mark says a request adds it ("new")
// or removes it ("old") in the version shown. A heading of a tree book's nav
// has at, its place in the nav (an index per level), and folder, where the
// pages added under it go in the book ("" for its top).
export type NavItem = { title: string; path?: string; url?: string; items: NavItem[]; mark?: "new" | "old"; at?: number[]; folder?: string };

type Menu = (path: string, title: string) => ReactNode;
type FolderMenu = (item: NavItem) => ReactNode;

// PageTree is a book's nav, from its nav.md files, with the open page
// highlighted, and the pages no nav.md lists under Other pages. An entry a
// request adds shows in green, one it removes struck through in red. In edit
// mode, menu is each page's menu, folderMenu each heading's, and top the
// tree's first row.
export function PageTree({ navs, other, open, href, menu, folderMenu, top }: {
  navs: NavItem[][];
  other: NavItem[];
  open: string; // the open page's path
  href: (path: string) => string;
  menu?: Menu;
  folderMenu?: FolderMenu;
  top?: ReactNode;
}) {
  return (
    <nav className="book-tree" aria-label="Pages">
      {top && <div className="book-tree-top">{top}</div>}
      {navs.map((items, i) => <Items key={i} items={items} open={open} href={href} menu={menu} folderMenu={folderMenu} />)}
      {other.length > 0 && (
        <>
          <div className="book-tree-head">Other pages</div>
          <Items items={other} open={open} href={href} menu={menu} />
        </>
      )}
    </nav>
  );
}

function Items({ items, open, href, menu, folderMenu }: { items: NavItem[]; open: string; href: (path: string) => string; menu?: Menu; folderMenu?: FolderMenu }) {
  return (
    <ul>
      {items.map((item, i) => {
        const cls = item.mark ? `mark-${item.mark}` : undefined;
        const here = item.path === open;
        return (
          <li key={i} className={cls}>
            {item.path
              ? <><BooksLink to={href(item.path)} className={here ? "on" : undefined} aria-current={here ? "page" : undefined}>{item.title}</BooksLink>{menu?.(item.path, item.title)}</>
              : item.url
                ? <a href={item.url} target="_blank" rel="noreferrer">{item.title}</a>
                : <><span className="book-tree-head">{item.title}</span>{item.at && folderMenu?.(item)}</>}
            {item.items.length > 0 && <Items items={item.items} open={open} href={href} menu={menu} folderMenu={folderMenu} />}
          </li>
        );
      })}
    </ul>
  );
}
