import { useQuery } from "@tanstack/react-query";
import { apiGet, ApiError } from "../../api/client";
import type { BookRequestEdit, BooksView, TreeBookPage, TreeBookRequest, TreeBooksView } from "../../api/types";
import { write } from "../api";

// The tree view's queries and writes. Keys start with "books" like the marks
// view's, so a `books` live event refetches them too.
const project = (p: string) => `projects/${encodeURIComponent(p)}/books`;

// isTree says whether the books view is the block model's.
export const isTree = (v: BooksView | TreeBooksView): v is TreeBooksView => v.model === "tree";

// useTreePage is a page by its id, in version v: next, goal, or a request's id.
export const treePageQuery = (p: string, pageID: string, v: string) => ({
  queryKey: ["books", p, "tree-page", pageID, v],
  queryFn: () => apiGet<TreeBookPage>(`${project(p)}/pages/${encodeURIComponent(pageID)}?v=${encodeURIComponent(v)}`),
});
export const useTreePage = (p: string, pageID: string, v: string) => useQuery<TreeBookPage, ApiError>({
  ...treePageQuery(p, pageID, v),
  enabled: pageID !== "",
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
