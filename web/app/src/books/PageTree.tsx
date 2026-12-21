import { Link } from "react-router";
import type { NavItem } from "./nav";

// PageTree is a book's nav, from its nav.md files, with the open page
// highlighted, and the pages no nav.md lists under Other pages. An entry a
// request adds shows in green, one it removes struck through in red.
export function PageTree({ navs, other, open, href }: {
  navs: NavItem[][];
  other: NavItem[];
  open: string; // the open page's path
  href: (path: string) => string;
}) {
  return (
    <nav className="book-tree" aria-label="Pages">
      {navs.map((items, i) => <Items key={i} items={items} open={open} href={href} />)}
      {other.length > 0 && (
        <>
          <div className="book-tree-head">Other pages</div>
          <Items items={other} open={open} href={href} />
        </>
      )}
    </nav>
  );
}

function Items({ items, open, href }: { items: NavItem[]; open: string; href: (path: string) => string }) {
  return (
    <ul>
      {items.map((item, i) => {
        const cls = item.mark ? `mark-${item.mark}` : undefined;
        const here = item.path === open;
        return (
          <li key={i} className={cls}>
            {item.path
              ? <Link to={href(item.path)} className={here ? "on" : undefined} aria-current={here ? "page" : undefined}>{item.title}</Link>
              : item.url
                ? <a href={item.url} target="_blank" rel="noreferrer">{item.title}</a>
                : <span className="book-tree-head">{item.title}</span>}
            {item.items.length > 0 && <Items items={item.items} open={open} href={href} />}
          </li>
        );
      })}
    </ul>
  );
}
