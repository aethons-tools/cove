import { useParams } from "react-router";
import { BookPane } from "../panes/BookPane";
import { EmbedProvider, type Embed } from "./where";
import "./books.css";

// BooksPage is a project's Books view (the architecture book's books-view.md):
// a BookPane with the page's details (member-tabs.md, "The shared panes"),
// where the route says. The route names the book and the page
// (p/<project>/books/<book>/<id>/<slug>); ?v= names the version: Next (none),
// goal, or a request's id; ?item= the unit open in the floating work item
// dialog. In embed, as the status page's Board shows it, the view keeps where
// it is itself, and tells embed.onPoint the page it shows, and a change or a
// selection the viewer points at on it.
export default function BooksPage({ embed }: { embed?: Embed }) {
  const { project = "" } = useParams();
  return <EmbedProvider value={embed ?? null}><BookPane project={project} details /></EmbedProvider>;
}
