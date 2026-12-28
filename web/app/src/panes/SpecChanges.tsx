import { Anchor, Group, Text, UnstyledButton } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { apiGet, type ApiError } from "../api/client";
import type { TreeChange } from "../api/tree";
import type { TreeBooksView, WorkPage } from "../api/types";
import { booksPagePath } from "../paths";

// PageChanges is one page's share of a spec's changes: how many blocks it
// gets added, changed, and deleted.
export interface PageChanges { page: string; added: number; changed: number; deleted: number }

// byPage is a spec's changes by page, in the order of each page's first
// change; a change with no page (the nav's) is left out.
export function byPage(changes: TreeChange[]): PageChanges[] {
  const out = new Map<string, PageChanges>();
  for (const c of changes) {
    if (!c.page) continue;
    let p = out.get(c.page);
    if (!p) out.set(c.page, p = { page: c.page, added: 0, changed: 0, deleted: 0 });
    if (c.kind === "added" || c.kind === "new-page") p.added++;
    else if (c.kind === "removed" || c.kind === "removed-page") p.deleted++;
    else p.changed++;
  }
  return [...out.values()];
}

// counts is a page's changes for people: "2 added · 1 changed".
export function counts(p: PageChanges): string {
  return [[p.added, "added"], [p.changed, "changed"], [p.deleted, "deleted"]]
    .filter(([n]) => n).map(([n, what]) => `${n} ${what}`).join(" · ");
}

// SpecChanges is a spec's list of changes (work-units.md, "The work item
// pane"): its changes by page, each page by its title (the unit's, else its
// project's books', else its id) with how many blocks it gets added,
// changed, and deleted. A page calls onPage; without it, a page links to
// itself in the Books view at the spec's version.
export function SpecChanges({ project, spec, changes, pages, onPage }: {
  project: string; spec: string; changes: TreeChange[]; pages: WorkPage[]; onPage?: (pageID: string) => void;
}) {
  const rows = byPage(changes);
  // The books, for the pages' titles: the key the Books view and the Edit
  // form read them under, so one read serves them all.
  const books = useQuery<TreeBooksView, ApiError>({
    queryKey: ["books", project],
    queryFn: () => apiGet<TreeBooksView>(`projects/${encodeURIComponent(project)}/books`),
    enabled: rows.length > 0 && project !== "",
  });
  if (rows.length === 0) return <Text size="sm" c="dimmed">No changes yet.</Text>;
  const title = new Map<string, string>();
  for (const p of books.data?.pages ?? []) if (p.title) title.set(p.id, p.title);
  for (const p of pages) if (p.title) title.set(p.id, p.title);
  return (
    <ul aria-label="Spec changes" style={{ listStyle: "none", margin: 0, padding: 0 }}>
      {rows.map((r) => {
        const name = title.get(r.page) ?? r.page;
        return (
          <li key={r.page}>
            <Group gap="xs" wrap="nowrap" justify="space-between" py={2}>
              {onPage
                ? <UnstyledButton onClick={() => onPage(r.page)} fz="sm" c="var(--mantine-color-anchor)" title="Show the page"
                    style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{name}</UnstyledButton>
                : <Anchor component={Link} to={booksPagePath(project, r.page, spec)} size="sm" truncate title="Open the page in the Books view">{name}</Anchor>}
              <Text span size="xs" c="dimmed" style={{ flex: "none" }}>{counts(r)}</Text>
            </Group>
          </li>
        );
      })}
    </ul>
  );
}
