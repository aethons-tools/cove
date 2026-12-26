import { useQueries, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { API, apiAt, apiGet, ApiError, POLL_MS, type Raw } from "../api/client";
import type { BookEditOp, BookFinding, BookPage, BookRequest, BookRequestRefusal, BooksView, TreeBooksView } from "../api/types";

// The books API's queries (metafore/books/architecture/usage/jam/books.md#the-books-api).
// Each key starts with "books": a `books` live event refetches them all.
const project = (p: string) => `projects/${encodeURIComponent(p)}/books`;

// useBooks is a project's books and its open requests.
export const useBooks = (p: string) => useQuery<BooksView | TreeBooksView, ApiError>({
  queryKey: ["books", p],
  queryFn: () => apiGet<BooksView | TreeBooksView>(project(p)),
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

// RequestRefused is a refused write of a request: for a 409 on the version,
// the request's version now; for a refusal because of Check, its findings.
export class RequestRefused extends ApiError {
  constructor(e: ApiError, public version?: number, public findings: BookFinding[] = []) {
    super(e.status, e.code, e.message);
  }
}

// write posts body to a request's write route under …/books/requests (path
// "" to create one, or "/<id>/<move>"), answering the request as it is now.
export async function write<T = BookRequest>(p: string, path: string, body: unknown): Promise<T> {
  let raw: Raw | undefined;
  try {
    return await apiAt(API, undefined, (r) => { raw = r; }).post<T>(`${project(p)}/requests${path}`, body);
  } catch (e) {
    const r = raw?.json as BookRequestRefusal | undefined;
    if (e instanceof ApiError && r) throw new RequestRefused(e, r.version || undefined, r.findings ?? []);
    throw e;
  }
}

// createRequest is New spec: a draft spec on the work item unit.
export const createRequest = (p: string, unit: string, title: string, changelog: string) =>
  write(p, "", { unit, title, changelog });

// editRequest sends ops, written against version.
export const editRequest = (p: string, id: string, version: number, ops: BookEditOp[]) =>
  write(p, `/${encodeURIComponent(id)}/edit`, { version, ops });

// moveRequest is Propose, Approve, Apply, or Remove, given the version read;
// only Approve sends it.
export const moveRequest = (p: string, id: string, move: "propose" | "approve" | "apply" | "remove", version: number) =>
  write(p, `/${encodeURIComponent(id)}/${move}`, move === "approve" ? { version } : {});
