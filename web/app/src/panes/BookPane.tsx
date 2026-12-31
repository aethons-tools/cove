import { Anchor, Loader, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import type { TreeBooksView } from "../api/types";
import { useBooks } from "../books/api";
import { TreeView } from "../books/tree/TreeView";
import { EmbedProvider, NEXT, useEmbed, whereOf, useWhere, type Where } from "../books/where";
import { booksPath } from "../paths";
import { Problem } from "../Problem";
import { NotFound } from "../routes/NotFound";
import { WorkItemPane } from "./WorkItemPane";
import "../books/books.css";

// BookPaneProps are the book pane's (member-tabs.md, "The shared panes"):
// the project, and where it opens, its book's folder, a page's id, and a
// spec's id, whose version it draws (?v=<spec>); with none of them it is
// where the route (or the status page's Board) says. affectedOnly limits the
// table of contents to the pages the spec changes (true), or to the pages
// listed, as the Work tab's books pane does for a unit with no open spec.
// details shows the page's details under the page; so does part "all",
// the table of contents, the page, and its details, as a stage work tab's
// books part has them. onItem, given, is what a unit or a spec in the
// details opens, in place of the pane's floating work item dialog.
export type BookPaneProps = {
  project: string;
  book?: string;
  page?: string;
  spec?: string;
  affectedOnly?: boolean | string[];
  details?: boolean;
  part?: "all";
  onItem?: (key: string) => void;
};

// BookPane is the Books view's table of contents and page (books-view.md),
// with the page's details under it when details. Given where to open, it
// keeps where it is itself, so its links move it and not the route, and it
// offers Open in Books. A unit or a spec in the details opens the floating
// work item dialog (member-tabs.md, "The floating work item dialog"); on the
// Books view's routes, ?item=<key> carries it, so a link or a reload opens
// it again. In the status page's Board, a unit links to its card on the
// map instead, and a spec to the page in its version.
export function BookPane(props: BookPaneProps) {
  const { book, page, spec } = props;
  if (book === undefined && page === undefined && spec === undefined) return <Pane {...props} />;
  // A new place starts the pane over there.
  return <Placed key={`${book ?? ""}\n${page ?? ""}\n${spec ?? ""}`} {...props} />;
}

// Placed is a pane given where it opens: it keeps where it is in its state.
function Placed(props: BookPaneProps) {
  const { project, book, page, spec } = props;
  const navigate = useNavigate();
  const [where, setWhere] = useState<Where>(() => ({ book: book ?? (page ? "-" : undefined), path: page ?? "", version: spec ?? NEXT, hash: "" }));
  const go = (to: string) => {
    const w = whereOf(project, to);
    if (w) setWhere(w);
    else void navigate(to);
  };
  return <EmbedProvider value={{ where, go }}><Pane {...props} placed={routeOf(project, where)} /></EmbedProvider>;
}

// routeOf is the Books view's route of where.
const routeOf = (project: string, w: Where) =>
  booksPath(project, w.book) + (w.book && w.path ? `/${w.path.split("/").map(encodeURIComponent).join("/")}` : "") +
  (w.version !== NEXT ? `?v=${encodeURIComponent(w.version)}` : "") + w.hash;

// Pane is the pane once where it opens is settled: placed is its route in
// the Books view, for a pane that keeps where it is itself.
function Pane({ project, affectedOnly, details: withDetails, part, onItem, placed }: BookPaneProps & { placed?: string }) {
  const details = withDetails || part === "all";
  // The status page's Board opens a unit on its own map, not in the dialog.
  const board = !!useEmbed() && !placed;
  const q = useBooks(project);
  const here = useLocation();
  const [item, setItem] = useItem();
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) {
    // A project still on the marks model answers 409: its books are read-only until they move.
    if (q.error?.status === 409) return <Text c="dimmed" m="md">This project's books are being moved; try again shortly.</Text>;
    return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  }
  if (q.data.books.length === 0) {
    return (
      <Stack gap={4} m="md">
        <Title order={4}>Books</Title>
        <Text c="dimmed">This project has no books in Jam yet.</Text>
      </Stack>
    );
  }
  return (
    <>
      <TreeView key={project} project={project} view={q.data} details={details} affectedOnly={affectedOnly} onItem={board ? undefined : onItem ?? setItem}
        split={details ? "book-details" : "book-pane"}
        bar={placed && <Anchor component={Link} to={placed} size="xs" ml="auto">Open in Books</Anchor>} />
      {details && !board && !onItem && item && <ItemDialog project={project} view={q.data} item={item} onClose={() => setItem(undefined)} />}
    </>
  );
}

// ItemDialog is the floating work item dialog over the page. A page in its
// spec's list of changes opens in the pane, in that spec's version while the
// spec is open, with the dialog still open.
function ItemDialog({ project, view, item, onClose }: { project: string; view: TreeBooksView; item: string; onClose: () => void }) {
  const { version } = useWhere();
  const embed = useEmbed();
  const navigate = useNavigate();
  const onPage = (id: string) => {
    const p = [...view.pages, ...view.requests.flatMap((r) => r.added)].find((e) => e.id === id);
    const v = view.requests.some((r) => r.id === item) ? item : version;
    const params = new URLSearchParams();
    if (v !== NEXT) params.set("v", v);
    if (!embed) params.set("item", item);
    const to = (p ? booksPath(project, p.book, p.id, p.title) : booksPath(project, "-", id)) + (params.size ? `?${params}` : "");
    if (embed) embed.go(to);
    else void navigate(to);
  };
  return <WorkItemPane unitKey={item} mode="dialog" onClose={onClose} onPage={onPage} />;
}

// useItem is the unit the floating dialog shows, and what opens or closes
// it: ?item= on the Books view's routes, else the pane's own state.
function useItem(): [string | undefined, (key?: string) => void] {
  const embed = useEmbed();
  const [search, setSearch] = useSearchParams();
  const [own, setOwn] = useState<string>();
  if (embed) return [own, setOwn];
  const set = (key?: string) => setSearch((s) => {
    const next = new URLSearchParams(s);
    if (key) next.set("item", key);
    else next.delete("item");
    return next;
  });
  return [search.get("item") || undefined, set];
}
