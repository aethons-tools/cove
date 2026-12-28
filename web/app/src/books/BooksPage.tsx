import { Loader, Stack, Text, Title } from "@mantine/core";
import { useLocation, useParams } from "react-router";
import { Problem } from "../Problem";
import { NotFound } from "../routes/NotFound";
import { useBooks } from "./api";
import { TreeView } from "./tree/TreeView";
import { EmbedProvider, type Embed } from "./where";
import "./books.css";

// BooksPage is a project's Books view (the architecture book's books-view.md):
// the book switcher and the page tree on the left, the version switch and the
// page rendered in the middle, and the page panel on the right. The route
// names the book and the page (p/<project>/books/<book>/<id>/<slug>); ?v= names
// the version: Next (none), goal, or a request's id. In embed, as the status
// page's Board shows it, the view keeps where it is itself, and tells
// embed.onPoint the page it shows, and a change or a selection the viewer
// points at on it.
export default function BooksPage({ embed }: { embed?: Embed }) {
  return <EmbedProvider value={embed ?? null}><Books /></EmbedProvider>;
}

function Books() {
  const { project = "" } = useParams();
  const q = useBooks(project);
  const here = useLocation();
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
  return <TreeView key={project} project={project} view={q.data} />;
}
