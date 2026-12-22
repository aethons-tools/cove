import { Loader, Text } from "@mantine/core";
import { lazy, Suspense, type ReactNode } from "react";
import type { BookEntry } from "../../api/types";
import { fileUrl } from "../api";
import type { RenderContext } from "../render";
import type { Request } from "../render/model";
import type { EditorContextValue } from "./context";
import { imagePath, resolveSrc, type Draft } from "./session";
import type { Edit } from "./useEdit";

// The editor library is a chunk of its own, loaded when a request is first
// edited.
const PageEditor = lazy(() => import("./PageEditor"));

// EditPage is the open page in edit mode, in the page editor, beside panel:
// its draft is made by make the first time it opens in this edit. A page
// the request adds opens whole, with no change marks.
export function EditPage({ project, book, path, edit, make, adds, render, requests, titles, panel }: {
  project: string;
  book: BookEntry;
  path: string; // in the book, with .md
  edit: Edit;
  make: () => Draft | undefined;
  adds: boolean;
  render: RenderContext;
  requests: Map<string, Request>;
  titles: Map<string, string>;
  panel: ReactNode;
}) {
  const session = edit.session!;
  const key = `${book.folder}/${path}`;
  const d = edit.draft(key, make);
  if (!d) return <Loader m="md" size="sm" />;
  const context: EditorContextValue = {
    render, requests, titles, self: session.id, writeAfter: edit.writeAfter, busy: edit.saving,
    refused: edit.refused?.page === key ? edit.refused : undefined,
  };
  const addImage = async (file: File) => {
    const { path: p, src } = imagePath(book.folder, path, file.name, (x) => session.files.has(x));
    session.files.set(p, { data: await base64(file), url: URL.createObjectURL(file) });
    return src;
  };
  const previewImage = async (src: string) => {
    const p = resolveSrc(path, src);
    if (p === undefined) return src;
    return session.files.get(`${book.folder}/${p}`)?.url ?? fileUrl(project, book.folder, p);
  };
  return (
    <div className="books-page">
      <div className="book-edit">
        {adds && <Text size="sm" c="dimmed" mb="xs">This request adds this page: it's all new.</Text>}
        <Suspense fallback={<Loader m="md" size="sm" />}>
          <PageEditor key={`${edit.gen}:${key}`} handle={edit.handle} initial={d.text} base={adds ? undefined : d.base}
            onLoad={(md) => edit.loaded(key, md)} onChange={(md) => edit.edited(key, md)}
            context={context} addImage={addImage} previewImage={previewImage} />
        </Suspense>
      </div>
      {panel}
    </div>
  );
}

// base64 is a file's bytes in base64, as an add-file op takes them.
function base64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });
}
