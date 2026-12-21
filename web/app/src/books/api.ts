import { useQueries, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { BookPage, BookRequest, BooksView } from "../api/types";

// The books API's queries (metafore/books/architecture/usage/jam/books.md#the-books-api).
// Each key starts with "books": a `books` live event refetches them all.
const project = (p: string) => `projects/${encodeURIComponent(p)}/books`;

// useBooks is a project's books and its open requests.
export const useBooks = (p: string) => useQuery<BooksView, ApiError>({
  queryKey: ["books", p],
  queryFn: () => apiGet<BooksView>(project(p)),
  refetchInterval: POLL_MS,
});

// useBookPage is a page of a book, by its path in the book (with .md).
export const useBookPage = (p: string, book: string, path: string) => useQuery<BookPage, ApiError>({
  queryKey: ["books", p, "page", book, path],
  queryFn: () => apiGet<BookPage>(`${project(p)}/${encodeURIComponent(book)}/pages/${path.split("/").map(encodeURIComponent).join("/")}`),
  enabled: book !== "" && path !== "",
});

// useBookRequests is the requests in ids loaded so far, by id, and the first
// error; none while enabled is false.
export const useBookRequests = (p: string, ids: string[], enabled: boolean) => useQueries({
  queries: ids.map((id) => ({
    queryKey: ["books", p, "request", id],
    queryFn: () => apiGet<BookRequest>(`${project(p)}/requests/${encodeURIComponent(id)}`),
    enabled,
  })),
  combine,
});

// combine runs only when a query's result changes, so loaded keeps its
// identity between renders.
// apiGet throws only ApiError.
const combine = (rs: UseQueryResult<BookRequest>[]) => ({
  loaded: new Map(rs.flatMap((r) => (r.data ? [[r.data.id, r.data] as const] : []))),
  error: (rs.find((r) => r.error)?.error ?? null) as ApiError | null,
});

// fileUrl is a file of a book in the books API: an image, or an attachment.
export const fileUrl = (p: string, book: string, path: string) =>
  `/app/user/api/${project(p)}/${encodeURIComponent(book)}/files/${path.split("/").map(encodeURIComponent).join("/")}`;
