import { NativeSelect } from "@mantine/core";
import type { BookEntry } from "../api/types";

// BookSwitcher picks the open book among the project's, by name.
export function BookSwitcher({ books, book, onBook }: { books: Pick<BookEntry, "folder" | "name" | "title">[]; book: string; onBook: (folder: string) => void }) {
  return (
    <NativeSelect aria-label="Book" size="xs" value={book} onChange={(e) => onBook(e.currentTarget.value)}
      data={books.map((b) => ({ value: b.folder, label: b.title || b.name || b.folder }))} />
  );
}
