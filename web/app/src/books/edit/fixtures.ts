// A request in edit mode on a page of the Jam manual, for the help page's
// screenshot (metafore/books/help/projects/change-a-book.md, images/books-edit.png;
// `just manual-shot`, src/shots/mocks.ts): COV-1000 changes, adds and
// deletes a block, and another open request, COV-1012, changes one.
import type { BookPage, BookRequest, BooksView } from "../../api/types";

const check = { ready: true, conflicts: [], stale: [], blockedBy: [], unanchored: [], notAfter: [], deadLinks: [], errors: 0 };

const text = `---
id: concepts/books
---
# Books

A project's **books** are its written description of what it builds:
for Jam's own team, the user manual you're reading and the architecture book.
Jam keeps each project's books, the changes planned to them, and its map,
so you read them in the Jam app, next to the project's tickets.

## Versions

:::mf-change{req=COV-1000 id=1}
Each page has two versions.
:::

**Next** is the page as it is now.
**Goal** is the page with every planned change in place.

::mf-insert{req=COV-1000 id=2}

To see one change on its own, pick it from the list of planned changes.

:::mf-change{req=COV-1012 id=1}
A planned change is a request.
:::

:::mf-delete{req=COV-1000 id=3}
Requests are written in the repository, as files.
:::

:::internal
Notes for the team: the Books view is \`web/app/src/books/\`.
:::
`;

export const booksEditView: BooksView = {
  project: "acme", commit: "4f2a9c1e0b7d",
  books: [{
    folder: "help", name: "jam", title: "Jam manual", label: "",
    nav: [{ path: "nav.md", text: "* [About this manual](index.md)\n* Concepts\n  * [Projects](concepts/projects.md)\n  * [Books](concepts/books.md)\n  * [Model specs](concepts/model-specs.md)\n" }],
    pages: [
      { path: "index.md", label: "index", title: "About this manual" },
      { path: "concepts/projects.md", label: "concepts/projects", title: "Projects" },
      { path: "concepts/books.md", label: "concepts/books", title: "Books" },
      { path: "concepts/model-specs.md", label: "concepts/model-specs", title: "Model specs" },
    ],
  }],
  requests: [
    { id: "COV-1000", title: "Explain the request stages", state: check, pages: ["help/concepts/books.md"] },
    { id: "COV-1012", title: "Name requests", state: check, pages: ["help/concepts/books.md"] },
  ],
};

export const booksEditPage: BookPage = {
  book: "help", path: "concepts/books.md", label: "concepts/books", title: "Books", text, asIs: text, revisions: [],
  requests: booksEditView.requests,
};

export const booksEditRequests: BookRequest[] = [
  {
    id: "COV-1000", title: "Explain the request stages", lifecycle: "draft", version: 4, state: check, findings: [], files: [],
    moves: ["edit", "propose", "remove"],
    config: "title: Explain the request stages\nchangelog: The books page explains a request's stages\nslots:\n" +
      "  1: {text: \"Each page has two versions, and every request adds one of its own.\\n\"}\n" +
      "  2: {text: \"A request goes through these stages: draft, proposed, approved, building, and applied.\\n\"}\n" +
      "  3: {}\n",
  },
  {
    id: "COV-1012", title: "Name requests", lifecycle: "proposed", version: 2, state: check, findings: [], files: [], moves: ["edit"],
    config: "title: Name requests\nchangelog: The books page names a request\nslots:\n" +
      "  1: {text: \"A planned change is a _request_: a change to the books that your team agrees to before it's built.\\n\"}\n",
  },
];
