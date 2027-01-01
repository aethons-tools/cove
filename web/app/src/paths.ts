// APP is the Jam app's mount: the user area (webapp serves index.html for
// every page path under it; Vite builds for it, see vite.config.ts's base).
export const APP = "/app/user/";

// workPath is the stage's work tab with the unit of work with issue key
// open (a GitHub key, owner/repo#<n>, is one escaped segment; the
// architecture book's stage page, The address). The old /app/user/w/<key>
// redirects to it.
export const workPath = (key: string) => `${APP}work/${encodeURIComponent(key)}`;

// statusPath is the status view of the project named project.
export const statusPath = (project: string) => `${APP}p/${encodeURIComponent(project)}/status`;

// booksPath is the Books view of the project named project: its first book's
// start page, the start page of the book whose folder is book, or, with a
// page id, that page in the book: books/<book>/<id>/<slug>. The id finds the
// page, so the route stays good when the page moves; the slug, the page's
// title (pageSlug), is only for people to read
// (metafore/books/architecture/usage/jam/books-view.md).
export const booksPath = (project: string, book?: string, id?: string, title = "") =>
  `${APP}p/${encodeURIComponent(project)}/books` +
  (book ? `/${encodeURIComponent(book)}` + (id ? `/${encodeURIComponent(id)}` + (pageSlug(title) && `/${pageSlug(title)}`) : "") : "");

// pageSlug is a page's title as its route's slug, as the server's
// jam.PageSlug makes it: A-Z lowercased, each run of other than a-z and 0-9
// one "-", none at the ends. Only ASCII is lowercased, so the two agree on
// every title.
export const pageSlug = (title: string) =>
  title.replace(/[A-Z]/g, (c) => c.toLowerCase()).replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

// booksPagePath is a page of the project's Books view by its id alone, for a
// link that doesn't know the page's book and title: books/-/<id>, which the
// view replaces with the page's booksPath. In version v (none is Next), at
// the node.
export const booksPagePath = (project: string, pageID: string, v?: string, node?: string) =>
  `${APP}p/${encodeURIComponent(project)}/books/-/${encodeURIComponent(pageID)}` +
  (v ? `?v=${encodeURIComponent(v)}` : "") + (node ? `#${encodeURIComponent(node)}` : "");

// The app links by short id, such as chn_aa0042, and falls back to the full
// id for a thing without one (metafore/books/architecture/usage/jam/ids.md).
// A route takes either: sameId matches a route's id against a thing's.
const linkId = (id: string, short?: string) => encodeURIComponent(short || id);

// conversationPath is the conversation with channel id (short its short id).
export const conversationPath = (id: string, short?: string) => `${APP}c/${linkId(id, short)}`;

// sessionPath is the view of the session with id (short its short id).
export const sessionPath = (id: string, short?: string) => `${APP}s/${linkId(id, short)}`;

// boardPath is the whiteboard with id (short its short id).
export const boardPath = (id: string, short?: string) => `${APP}boards/${linkId(id, short)}`;

// blobPath is the attachment with id (short its short ref).
export const blobPath = (id: string, short?: string) => `${APP}blobs/${linkId(id, short)}`;

// sameId reports whether route, an id from a route (full or short), names
// the thing with id and short id short. A short id reads in any case.
export const sameId = (route: unknown, id: string, short?: string): boolean =>
  typeof route === "string" && route !== "" && (route === id || (!!short && route.toLowerCase() === short));
