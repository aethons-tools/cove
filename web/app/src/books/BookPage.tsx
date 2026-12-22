import { Anchor } from "@mantine/core";
import { toJsxRuntime, type Components } from "hast-util-to-jsx-runtime";
import { useEffect, useMemo, type ComponentProps, type MouseEvent, type ReactNode } from "react";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
import { APP } from "../paths";
import { Mermaid } from "./Mermaid";
import { linesOf, type Lines, type Point } from "./point";
import { render, type RenderContext } from "./render";
import { safeUrl } from "./render/blocks";
import { BooksLink, useWhere } from "./where";

// BookPage is a page, rendered in the browser from its text with the book
// build's pipeline (render/). mark wraps the whole page as a request's new
// page (green) or a page it removes (struck through in red). With pointAt,
// a text selection on the page, or a click on a request's change, points at
// it, by its lines in the page as shown (the text without its markers).
export function BookPage({ text, context, mark, pointAt }: {
  text: string; context: RenderContext; mark?: "new" | "old"; pointAt?: (at: Omit<Point, "page">) => void;
}) {
  const { hash } = useWhere();
  const lined = !!pointAt;
  const body = useMemo(() => toJsxRuntime(render(text, lined ? { ...context, lines: true } : context).hast, { Fragment, jsx, jsxs, components, passKeys: true }), [text, context, lined]);
  const lines = useMemo(() => (lined ? linesOf(text) : undefined), [text, lined]);
  // A route's #slug scrolls its heading into view once the page is drawn.
  useEffect(() => {
    if (hash.length <= 1) return;
    let id: string;
    try {
      id = decodeURIComponent(hash.slice(1));
    } catch {
      return; // a malformed #fragment names no heading
    }
    document.getElementById(id)?.scrollIntoView?.();
  }, [hash, body]);
  const up = (e: MouseEvent<HTMLElement>) => {
    const p = pointAt && lines && pointed(e.currentTarget, e.target, lines);
    if (p) pointAt!(p);
  };
  return (
    <article className="book-doc" onMouseUp={pointAt && up}>
      {mark === "new" ? <div className="overlay-new"><ins>{body}</ins></div> : mark === "old" ? <div className="overlay-old"><del>{body}</del></div> : body}
    </article>
  );
}

// pointed is what a mouse up at target on the page in article points at: the
// text selected in it, else the change target is in, else nothing.
function pointed(article: HTMLElement, target: EventTarget, lines: Lines): Omit<Point, "page"> | undefined {
  const at = (n: Node | null) => (n instanceof Element ? n : n?.parentElement)?.closest<HTMLElement>("[data-lines]");
  const span = (from?: HTMLElement | null, to?: HTMLElement | null): [number, number] | undefined => {
    if (!from || !to || !article.contains(from) || !article.contains(to)) return;
    const first = lines.from(Number(from.dataset.lines!.split("-")[0]));
    const last = lines.to(Number(to.dataset.lines!.split("-")[1]));
    return [first, Math.max(first, last)];
  };
  const sel = window.getSelection();
  if (sel && !sel.isCollapsed && sel.rangeCount) {
    const r = sel.getRangeAt(0);
    const l = span(at(r.startContainer), at(r.endContainer));
    if (l) return { lines: l, text: sel.toString() };
  }
  const change = target instanceof Element ? target.closest<HTMLElement>("[data-slot]") : null;
  const l = change && span(change, change);
  if (!change || !l) return;
  return { request: change.dataset.req, lines: l, slot: change.dataset.slot };
}

// BookLink is a link on a page: to a route in the app, a heading on the page,
// a file (a download), or the web; a URL that isn't http, https or mailto
// shows as its text.
function BookLink({ href = "", children, ...rest }: ComponentProps<"a">): ReactNode {
  if (href.startsWith(APP)) return <Anchor component={BooksLink} to={href} {...rest}>{children}</Anchor>;
  if (href.startsWith("#") || rest.download !== undefined) return <a href={href} {...rest}>{children}</a>;
  if (!safeUrl(href)) return <span>{children}</span>;
  return <a href={href} target="_blank" rel="noreferrer" {...rest}>{children}</a>;
}

// BookDiv is a block on a page: a Mermaid diagram is drawn.
function BookDiv(props: ComponentProps<"div"> & { "data-alt"?: string }): ReactNode {
  if (props.className === "book-mermaid") return <Mermaid source={String(props.children ?? "")} alt={props["data-alt"] ?? ""} />;
  return <div {...props} />;
}

const components: Partial<Components> = { a: BookLink, div: BookDiv };
