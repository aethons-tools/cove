import "@mdxeditor/editor/style.css";
import { MDXEditor, type MDXEditorMethods } from "@mdxeditor/editor";
import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type Ref } from "react";
import { ChangeMarks } from "./ChangeMarks";
import { EditorContext, type EditorContextValue } from "./context";
import { blocksOf, changeMarks, TO_MARKDOWN, undo, type Mark } from "./markdown";
import { plugins, Source } from "./plugins";

// PageEditorHandle is how the Books view reads the page editor: markdown is
// the page as it is now, every nested editor's content in it.
export type PageEditorHandle = { markdown: () => string };

// PageEditor is the page editor (books-view.md, "Editing"), a lazy chunk of
// its own: a page's body in MDXEditor, with its toolbar, the blocks it locks,
// team-only content in place, and this request's changes marked against
// base (none for a page the request adds). It tells onLoad the page as the
// editor gives it back once loaded, and onChange each change.
export default function PageEditor({ handle, initial, base, onLoad, onChange, context, addImage, previewImage }: {
  handle: Ref<PageEditorHandle>;
  initial: string;
  base?: string;
  onLoad: (markdown: string) => void;
  onChange: (markdown: string) => void;
  context: EditorContextValue;
  addImage: (file: File) => Promise<string>;
  previewImage: (src: string) => Promise<string>;
}) {
  const editor = useRef<MDXEditorMethods>(null);
  const wrap = useRef<HTMLDivElement>(null);
  // MDXEditor trims what it loads: the locked blocks' offsets are in the
  // text without its leading blank lines.
  const markdown = useMemo(() => initial.replace(/^\s+/, ""), [initial]);
  const [source] = useState(() => new Source(markdown));
  const [plugs] = useState(() => plugins(source, addImage, previewImage));
  const [marks, setMarks] = useState<{ marks: Mark[]; count: number }>({ marks: [], count: 0 });

  // read returns the page as it is now. A nested editor (a table cell, a
  // note's or team-only block's content) hands its content back to the page
  // only when it loses focus: each is blurred, innermost first, before the
  // Markdown is read, or what was typed in it would be missing.
  const read = useCallback((): string => {
    const root = wrap.current;
    if (root) {
      const nested = [...root.querySelectorAll("[data-lexical-editor]")]
        .filter((el) => el.parentElement?.closest("[data-lexical-editor]")).reverse();
      for (const el of nested) el.dispatchEvent(new FocusEvent("blur", { relatedTarget: null }));
    }
    return editor.current?.getMarkdown() ?? "";
  }, []);
  useImperativeHandle(handle, () => ({ markdown: read }), [read]);

  // mark marks the page's changes.
  const mark = useCallback((md: string) =>
    setMarks({ marks: base === undefined ? [] : changeMarks(base, md), count: blocksOf(md).length }), [base]);
  // refresh reads the page, tells onChange, and marks its changes.
  const refresh = useCallback(() => {
    const md = read();
    onChange(md);
    mark(md);
  }, [read, onChange, mark]);
  // later refreshes 250 ms after the last change; timer is set while one waits.
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const later = useCallback(() => {
    clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      timer.current = undefined;
      refresh();
    }, 250);
  }, [refresh]);
  // A refresh still waiting when the editor goes (the tree opened another
  // page) runs then, or the page's last keystrokes would be lost. A layout
  // effect's cleanup runs while the editor is still there to read.
  const flush = useRef(refresh);
  useLayoutEffect(() => { flush.current = refresh; }, [refresh]);
  useLayoutEffect(() => () => {
    if (timer.current === undefined) return;
    clearTimeout(timer.current);
    timer.current = undefined;
    flush.current();
  }, []);

  // Once the page has loaded, onLoad has it as the editor gives it back.
  useEffect(() => {
    const t = setTimeout(() => {
      const md = read();
      onLoad(md);
      mark(md);
    });
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // onUndo marks the page from the Markdown it sets: the editor may give back
  // the Markdown from before setMarkdown until it has applied it, so it is
  // read again once it has (later).
  const onUndo = (m: Mark) => {
    const next = undo(read(), m);
    source.set(next);
    editor.current?.setMarkdown(next);
    onChange(next);
    mark(next);
    later();
  };
  const refused = context.refused && !context.refused.mark ? context.refused.message : undefined;
  return (
    <EditorContext.Provider value={context}>
      {/* An edit in a nested editor reaches the page on its blur: input marks it too. */}
      <div className="book-editor" ref={wrap} onInput={later}>
        <MDXEditor ref={editor} markdown={markdown} plugins={plugs} toMarkdownOptions={TO_MARKDOWN}
          contentEditableClassName="book-doc book-editor-doc" onChange={later} />
        <ChangeMarks marks={marks.marks} count={marks.count} render={context.render} onUndo={onUndo} refused={refused} />
      </div>
    </EditorContext.Provider>
  );
}
