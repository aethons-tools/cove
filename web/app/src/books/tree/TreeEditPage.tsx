import { Loader, Text } from "@mantine/core";
import { lazy, Suspense, type ReactNode } from "react";
import { Problem } from "../../Problem";
import type { TreePageEntry } from "../../api/types";
import { PageSplit } from "../PageSplit";
import { useTreePage } from "./api";
import type { TreeContext } from "./TreeDoc";
import { draftOf, treeImagePath, type TreeEditing } from "./useTreeEdit";

// The editor library is a chunk of its own, loaded when a request is first
// edited.
const TreeEditor = lazy(() => import("./editor/TreeEditor"));

// TreeEditPage is the open page in edit mode, in the page editor, over
// panel in the pane's split: its draft is made from the request's goal page the first time it
// opens in this edit, read as written after the session's writeAfter when it
// has one. A page the request adds opens whole, with no change
// marks. The editor scrolls in a panel of its own (books-editing), its
// toolbar always at the panel's top.
export function TreeEditPage({ project, request, entry, edit, pages, context, here, panel, split }: {
  project: string;
  request: string; // the request edited
  entry: TreePageEntry;
  edit: TreeEditing;
  pages: TreePageEntry[];
  context: TreeContext;
  here: string;
  panel: ReactNode;
  split: string; // the pane's split, PageSplit's
}) {
  const session = edit.session!;
  const q = useTreePage(project, entry.id, request, session.writeAfter?.after);
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return <Problem error={q.error!} here={here} />;
  const d = edit.draft(entry.id, () => draftOf(q.data));
  if (!d) {
    return <PageSplit split={split} page={<Text size="sm" c="dimmed" m="md">This request removes this page.</Text>} under={panel} />;
  }
  const adds = !d.base;
  const ctx: TreeContext = {
    ...context,
    fileUrl: (src) => session.files.get(`${entry.book}/${src}`)?.url ?? context.fileUrl(src),
  };
  const addImage = async (file: File) => {
    const { path, src } = treeImagePath(entry.book, file.name, (x) => session.files.has(x));
    session.files.set(path, { data: await base64(file), url: URL.createObjectURL(file) });
    return src;
  };
  return (
    <PageSplit split={split} editing under={panel} page={
      <div className="book-edit">
        {adds && <Text size="sm" c="dimmed" mb="xs">This request adds this page: it's all new.</Text>}
        <Suspense fallback={<Loader m="md" size="sm" />}>
          <TreeEditor key={`${edit.gen}:${entry.id}`} handle={edit.handle} initial={d.doc} base={d.base} context={ctx} pages={pages}
            refusedNode={edit.refused?.page === entry.id ? edit.refused.node : undefined}
            addImage={addImage} onChange={(doc) => edit.edited(entry.id, doc)} />
        </Suspense>
      </div>
    } />
  );
}

// base64 is a file's bytes in base64, as an add-file edit takes them.
function base64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });
}
