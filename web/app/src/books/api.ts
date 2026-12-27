import { useQuery } from "@tanstack/react-query";
import { API, apiAt, apiGet, ApiError, POLL_MS, type Raw } from "../api/client";
import type { BookFinding, BookRequest, BookRequestRefusal, BooksView, TreeBooksView } from "../api/types";

// The books API's queries (metafore/books/architecture/usage/jam/books.md#the-books-api).
// Each key starts with "books": a `books` live event refetches them all.
const project = (p: string) => `projects/${encodeURIComponent(p)}/books`;

// useBooks is a project's books and its open requests.
export const useBooks = (p: string) => useQuery<BooksView | TreeBooksView, ApiError>({
  queryKey: ["books", p],
  queryFn: () => apiGet<BooksView | TreeBooksView>(project(p)),
  refetchInterval: POLL_MS,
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
