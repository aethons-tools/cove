import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";

// The Books view renders pages with unified and its plugins: a chunk of its
// own, loaded when the view opens, out of the app's initial bundle.
const BooksPage = lazy(() => import("../books/BooksPage"));

// Books is a project's Books view (/app/user/p/<project>/books, and
// …/books/<book>/<id>/<slug> for a page; metafore/books/architecture/usage/jam/books-view.md).
export function Books() {
  return (
    <Suspense fallback={<Loader m="md" size="sm" />}>
      <BooksPage />
    </Suspense>
  );
}
