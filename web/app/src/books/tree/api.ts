import { useQuery } from "@tanstack/react-query";
import { apiGet, ApiError } from "../../api/client";
import type { BookRequestEdit, TreeBookAlias, TreeBookPage, TreeBookRequest } from "../../api/types";
import { write } from "../api";

// The tree view's queries and writes. Keys start with "books", so a `books`
// live event refetches them.
const project = (p: string) => `projects/${encodeURIComponent(p)}/books`;

// useTreePage is a page by its id, in version v: next, goal, or a request's
// id; with after, that request read as written after those ids instead.
export const treePageQuery = (p: string, pageID: string, v: string, after?: string[]) => ({
  queryKey: ["books", p, "tree-page", pageID, v, ...(after ? [after.join(",")] : [])],
  queryFn: () => apiGet<TreeBookPage>(`${project(p)}/pages/${encodeURIComponent(pageID)}?v=${encodeURIComponent(v)}${after ? `&after=${after.map(encodeURIComponent).join(",")}` : ""}`),
});
export const useTreePage = (p: string, pageID: string, v: string, after?: string[]) => useQuery<TreeBookPage, ApiError>({
  ...treePageQuery(p, pageID, v, after),
  enabled: pageID !== "",
});

// useTreeAlias is the page that had path in the book, by its old path
// (book_page_aliases); none for an empty path. A 404 is final; an outage is
// retried, as every query is.
export const useTreeAlias = (p: string, book: string, path: string) => useQuery<TreeBookAlias, ApiError>({
  queryKey: ["books", p, "alias", book, path],
  queryFn: () => apiGet<TreeBookAlias>(`${project(p)}/${encodeURIComponent(book)}/aliases/${path.split("/").map(encodeURIComponent).join("/")}`),
  enabled: path !== "",
});

// useTreeRequest is a request in full, by id.
export const useTreeRequest = (p: string, id: string, enabled: boolean) => useQuery<TreeBookRequest, ApiError>({
  queryKey: ["books", p, "request", id],
  queryFn: () => apiGet<TreeBookRequest>(`${project(p)}/requests/${encodeURIComponent(id)}`),
  enabled,
});

// editTreeRequest sends an edit, written against body.version.
export const editTreeRequest = (p: string, id: string, body: BookRequestEdit) =>
  write<TreeBookRequest>(p, `/${encodeURIComponent(id)}/edit`, body);

// moveTreeRequest is Propose, Approve, Apply, or Remove, given the version
// read; only Approve sends it.
export const moveTreeRequest = (p: string, id: string, move: "propose" | "approve" | "apply" | "remove", version: number) =>
  write<TreeBookRequest>(p, `/${encodeURIComponent(id)}/${move}`, move === "approve" ? { version } : {});
