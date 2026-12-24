import { Anchor, Text } from "@mantine/core";
import type { TreeChange } from "../api/tree";
import { booksPagePath } from "../paths";
import { BooksLink } from "./where";

// changeHref is the route of the node a change touches, from the spec URL
// /app/user/p/<project>/books?v=<id>; undefined for a URL that isn't one, and
// for a change with no page (a nav change).
export function changeHref(specUrl: string, c: TreeChange): string | undefined {
  if (!c.page) return undefined;
  const m = /^\/app\/user\/p\/([^/?#]+)\/books\?v=([^&#]+)/.exec(specUrl);
  if (!m) return undefined;
  try {
    return booksPagePath(decodeURIComponent(m[1]!), c.page, decodeURIComponent(m[2]!), c.node);
  } catch {
    return undefined;
  }
}

// ChangeList is a spec's changes, one line each; a line links to its node when
// href gives a route for it.
export function ChangeList({ changes, href, label = "Changes" }: {
  changes: TreeChange[];
  href: (c: TreeChange) => string | undefined;
  label?: string;
}) {
  if (changes.length === 0) return <Text size="sm" c="dimmed">No changes yet.</Text>;
  return (
    <ul aria-label={label}>
      {changes.map((c, i) => {
        const to = href(c);
        return (
          <li key={i}>
            {to ? <Anchor component={BooksLink} to={to} size="sm">{c.line}</Anchor> : <Text span size="sm">{c.line}</Text>}
          </li>
        );
      })}
    </ul>
  );
}
