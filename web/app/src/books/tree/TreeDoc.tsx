import { Anchor } from "@mantine/core";
import { createElement, Fragment, useEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent, type ReactNode } from "react";
import type { TreeMark, TreeNode, TreePage } from "../../api/tree";
import { FloatWindow } from "../../FloatWindow";
import { Mermaid } from "../Mermaid";
import { external, resolve } from "../render/path";
import { BooksLink, useWhere } from "../where";
import { blockKind, changeTitle, wordKinds, type ChangeKind, type WordKind } from "./changes";
import { ChangeGutter, type GutterMark } from "./Gutter";
import { byId, MARK_ORDER, pageLink, POINTABLE } from "./model";
import { safeUrl } from "./url";

// TreeContext is what the page needs of the book around it: where a page's
// route is (undefined for a page that isn't there), its title, where a file
// of the book is served, and the titles of the requests that mark the page.
export type TreeContext = {
  pageHref: (page: string, node?: string) => string | undefined;
  pageTitle: (page: string) => string | undefined;
  fileUrl: (src: string) => string;
  titles: Map<string, string>;
  /** the page's path in the book: TreeDoc sets it, for relative links to files */
  path?: string;
};

// Ctx is the context a block is drawn in: diff draws a request's changes as a
// diff, removed words and blocks struck through, as a diff window shows them;
// without it the page reads as it will be.
type Ctx = TreeContext & { diff?: boolean };

// TreeChangeAt is a change a diff window shows: a request that made it, the
// node it changed, whether other requests change it too (each gets its own
// actions), and a way to close the window.
export type TreeChangeAt = { req?: string; node: string; several?: boolean; close: () => void };

// TreePointAt is what the viewer points at: a request's change, a range of
// nodes, or a quoted text (point.ts).
export type TreePointAt = { request?: string; nodes?: [string, string]; text?: string };

// RASTER are the images the books API serves inline, by extension; any other
// image (an SVG) is a link that downloads it.
const RASTER = /\.(png|jpe?g|gif|webp)$/i;

const NODE_ID = /^n[0-9a-z]+$/;

const str = (v: unknown): string => (typeof v === "string" ? v : "");

// rank orders a text node's marks, outermost first: a request's ins and del
// outside the stored marks, which MARK_ORDER ranks, and unknown marks last.
function rank(m: TreeMark): number {
  if (m.type === "ins" || m.type === "del") return -1;
  const i = (MARK_ORDER as readonly string[]).indexOf(m.type);
  return i < 0 ? MARK_ORDER.length : i;
}

// TreeDoc is a page, drawn from its tree JSON: read-only, with each
// pointable block's id in data-node. A page with a request's changes reads as
// it will be, its changes highlighted and marked in the gutter, where a
// change's or a deletion's icon opens its diff; actions are the buttons a diff
// window offers (Revert).
export function TreeDoc({ page, context, pointAt, actions }: {
  page: TreePage; context: TreeContext; pointAt?: (at: TreePointAt) => void; actions?: (at: TreeChangeAt) => ReactNode;
}): ReactNode {
  const { hash } = useWhere();
  const ref = useRef<HTMLElement>(null);
  const [wins, setWins] = useState<(GutterMark & { at: { x: number; y: number } })[]>([]);
  useEffect(() => {
    const id = hash.slice(1);
    if (!NODE_ID.test(id) || !ref.current) return;
    const el = ref.current.querySelector(`[data-node="${id}"]`) ?? ref.current.querySelector(`#${id}`);
    el?.scrollIntoView?.();
  }, [hash, page]);
  const nodes = useMemo(() => byId(page.doc), [page.doc]);
  const marked = useMemo(() => hasChanges(page.doc), [page.doc]);
  const { change, req } = changeOf(page.doc);
  // A page a request removes has no text after: it shows whole, struck through.
  const ctx: Ctx = { ...context, path: page.path, diff: change === "old" };
  const up = (e: MouseEvent<HTMLElement>) => {
    const at = pointAt && pointed(e.currentTarget, e.target);
    if (at) pointAt!(at);
  };
  const doc = (
    <article ref={ref} onMouseUp={pointAt && up} className={cls("book-doc", change === "new" || change === "old" ? `change-${change}` : undefined)} style={{ whiteSpace: "normal" }}
      data-req={change === "new" || change === "old" ? req : undefined} title={change === "new" || change === "old" ? titleOf(page.doc, ctx) : undefined}
      data-change={change === "new" ? "insert" : undefined} data-change-node={change === "new" ? "" : undefined}>
      {(page.doc.content ?? []).map((c, i) => block(c, ctx, i))}
    </article>
  );
  if (!marked || ctx.diff) return doc;
  const close = (key: string) => setWins((w) => w.filter((x) => x.key !== key));
  return (
    <div className="book-marked">
      {doc}
      <ChangeGutter root={ref} watch={page} onOpen={(m, at) => setWins((w) => [...w.filter((x) => x.key !== m.key), { ...m, at }])} />
      {wins.map((w) => {
        const n = nodes.get(w.node);
        if (!n) return null;
        const reqs = requestsOf(n, w.req);
        const title = [changeTitle(w.kind, n.type), ...reqs.map((r) => context.titles.get(r) ?? r)].join(" · ");
        return (
          <FloatWindow key={w.key} title={title} at={w.at} className="book-win" onClose={() => close(w.key)}>
            <DiffBlock node={n} context={ctx} />
            {actions && changeOf(n).change === "moved" && <p className="book-win-note">This block moved too: Revert also moves it back.</p>}
            {actions && (
              <div className="book-win-acts">
                {(reqs.length ? reqs : [undefined]).map((r) => (
                  <Fragment key={r ?? ""}>{actions({ req: r, node: w.node, several: reqs.length > 1, close: () => close(w.key) })}</Fragment>
                ))}
              </div>
            )}
          </FloatWindow>
        );
      })}
    </div>
  );
}

// requestsOf are the requests that change a block itself: the one its mark
// names first, then each whose words are its own inline content, in order.
// A block under it is a change of its own, with its own mark and window, and
// dropping this block's edits would leave that change in place.
function requestsOf(n: TreeNode, first?: string): string[] {
  const out = new Set<string>(first ? [first] : []);
  const own = changeOf(n).req;
  if (own) out.add(own);
  for (const c of n.content ?? []) {
    for (const m of c.marks ?? []) if ((m.type === "ins" || m.type === "del") && typeof m.attrs?.req === "string" && m.attrs.req) out.add(m.attrs.req);
  }
  return [...out];
}

// hasChanges is whether a page carries a request's change anywhere.
function hasChanges(n: TreeNode): boolean {
  if (n.attrs?.change || (n.marks ?? []).some((m) => m.type === "ins" || m.type === "del")) return true;
  return (n.content ?? []).some(hasChanges);
}

// DiffBlock is one block drawn as a diff, in the parent it needs to be valid.
export function DiffBlock({ node, context }: { node: TreeNode; context: TreeContext }): ReactNode {
  const b = block(node, { ...context, diff: true }, 0);
  const wrap = node.type === "table_row" ? <table><tbody>{b}</tbody></table>
    : node.type === "list_item" ? <ul>{b}</ul>
      : node.type === "definition_term" || node.type === "definition_description" ? <dl>{b}</dl> : b;
  return <div className="book-doc book-diff">{wrap}</div>;
}

// pointed is what a mouse up at target on the page in article points at: the
// text selected in it, by the nodes it starts and ends in, else the change
// target is in, by its node, else nothing.
function pointed(article: HTMLElement, target: EventTarget): TreePointAt | undefined {
  const node = (n: Node | null) => {
    const el = (n instanceof Element ? n : n?.parentElement)?.closest<HTMLElement>("[data-node]");
    return el && article.contains(el) ? el.dataset.node : undefined;
  };
  const sel = window.getSelection();
  if (sel && !sel.isCollapsed && sel.rangeCount) {
    const r = sel.getRangeAt(0);
    const first = node(r.startContainer);
    const last = node(r.endContainer);
    if (first && last) return { nodes: [first, last], text: sel.toString() };
  }
  const change = target instanceof Element ? target.closest<HTMLElement>("[data-req]") : null;
  if (!change || !article.contains(change)) return;
  const n = change.dataset.node ?? node(change);
  return n ? { request: change.dataset.req, nodes: [n, n] } : undefined;
}

const cls = (...names: (string | undefined | false)[]) => names.filter(Boolean).join(" ") || undefined;

// changeOf reads a node's request change.
function changeOf(n: TreeNode): { change?: string; req?: string } {
  const change = n.attrs?.change;
  const req = n.attrs?.req;
  return { change: typeof change === "string" && change ? change : undefined, req: typeof req === "string" && req ? req : undefined };
}

const titleOf = (n: TreeNode, ctx: TreeContext): string | undefined => {
  const { req } = changeOf(n);
  return req ? ctx.titles.get(req) : undefined;
};

type Props = { className?: string; "data-node"?: string; "data-req"?: string; title?: string; id?: string; "data-change"?: ChangeKind; "data-change-node"?: string };

// props are a block's own props: its data-node when it is pointable, and its
// change: as a diff, its change's class; as it will read, the green of an
// added block, and its mark for the gutter (data-change, data-change-node).
function props(n: TreeNode, ctx: Ctx, parent?: TreeNode, ...classes: string[]): Props {
  const { change, req } = changeOf(n);
  const first = parent?.type === "list_item" && parent.content?.[0] === n && n.type === "paragraph";
  const id = str(n.attrs?.id);
  const kind = ctx.diff ? undefined : blockKind(n);
  const words = kind && !change ? n.content?.find((c) => c.marks?.some((m) => m.type === "ins" || m.type === "del")) : undefined;
  const by = req ?? str(words?.marks?.find((m) => m.type === "ins" || m.type === "del")?.attrs?.req) ?? undefined;
  return {
    className: cls(...classes, change && (ctx.diff || change === "new") && `change-${change}`),
    "data-node": POINTABLE.has(n.type) && !first && id ? id : undefined,
    "data-req": change ? req : kind ? by || undefined : undefined,
    title: change ? titleOf(n, ctx) : by ? ctx.titles.get(by) : undefined,
    "data-change": kind,
    "data-change-node": kind ? id : undefined,
  };
}

// gone is where a removed block was, on the page as it will read: nothing to
// see, only a place for its deletion mark in the gutter, in the element its
// parent can hold.
function gone(n: TreeNode, ctx: Ctx, key: number, parent?: TreeNode): ReactNode {
  const p = { className: "change-gone", "aria-hidden": true, "data-change": "delete" as ChangeKind, "data-change-node": str(n.attrs?.id), "data-req": changeOf(n).req, title: titleOf(n, ctx) };
  switch (parent?.type) {
    case "bullet_list": case "ordered_list": return <li key={key} {...p} />;
    case "table": return <tr key={key} {...p} />;
    default: return <div key={key} {...p} />;
  }
}

function children(n: TreeNode, ctx: Ctx): ReactNode[] {
  return (n.content ?? []).map((c, i) => block(c, ctx, i, n));
}

function block(n: TreeNode, ctx: Ctx, key: number, parent?: TreeNode): ReactNode {
  if (!ctx.diff && n.attrs?.change === "old") return gone(n, ctx, key, parent);
  const p = props(n, ctx, parent);
  const a = n.attrs ?? {};
  switch (n.type) {
    case "heading": {
      const level = Math.min(6, Math.max(1, Number(a.level) || 1));
      return createElement(`h${level}`, { key, ...p, id: str(a.id) || undefined }, inlines(n, ctx));
    }
    case "paragraph": return <p key={key} {...p}>{inlines(n, ctx)}</p>;
    case "bullet_list": return <ul key={key} {...p}>{children(n, ctx)}</ul>;
    case "ordered_list": return <ol key={key} {...p} start={typeof a.start === "number" ? a.start : undefined}>{children(n, ctx)}</ol>;
    case "list_item": {
      const checked = typeof a.checked === "boolean" ? a.checked : undefined;
      return (
        <li key={key} {...p}>
          {checked !== undefined && <input type="checkbox" defaultChecked={checked} disabled />}
          {children(n, ctx)}
        </li>
      );
    }
    case "table": return <table key={key} {...p}><tbody>{children(n, ctx)}</tbody></table>;
    case "table_row": return <tr key={key} {...p}>{children(n, ctx)}</tr>;
    case "table_header": return <th key={key} {...p} style={align(a.align)}>{inlines(n, ctx)}</th>;
    case "table_cell": return <td key={key} {...p} style={align(a.align)}>{inlines(n, ctx)}</td>;
    // A code block's and a diagram's text runs carry a request's words, as a
    // paragraph's do: drawn the same way, with no marks of their own.
    case "code_block": return <pre key={key} {...p}><code data-lang={str(a.language) || undefined}>{inlines(n, ctx)}</code></pre>;
    case "diagram": return ctx.diff
      ? <pre key={key} {...p}><code>{inlines(n, ctx)}</code></pre>
      : <div key={key} {...p}><Mermaid source={textAfter(n)} alt={str(a.alt)} /></div>;
    case "image": return image(n, ctx, key, p);
    case "note": return <div key={key} {...props(n, ctx, parent, "note")}>{children(n, ctx)}</div>;
    case "internal": return <div key={key} {...props(n, ctx, parent, "internal")}>{children(n, ctx)}</div>;
    case "definition_list": return <dl key={key} {...p}>{children(n, ctx)}</dl>;
    case "definition_term": return <dt key={key} {...p}>{inlines(n, ctx)}</dt>;
    case "definition_description": return <dd key={key} {...p}>{children(n, ctx)}</dd>;
    case "horizontal_rule": return <hr key={key} {...p} />;
    case "blockquote": return <blockquote key={key} {...p}>{children(n, ctx)}</blockquote>;
    case "footnote_definition": return <div key={key} {...props(n, ctx, parent, "footnote")} id={`fn-${str(a.label)}`}>{children(n, ctx)}</div>;
    case "html_block": return <pre key={key} {...props(n, ctx, parent, "book-raw")}>{str(a.raw)}</pre>;
    default: return null;
  }
}

const align = (v: unknown): CSSProperties | undefined => (v === "left" || v === "center" || v === "right" ? { textAlign: v } : undefined);

function image(n: TreeNode, ctx: Ctx, key: number, p: Props): ReactNode {
  const src = str(n.attrs?.src);
  const alt = str(n.attrs?.alt);
  const url = ctx.fileUrl(src);
  if (RASTER.test(src)) {
    const title = str(n.attrs?.title);
    return <figure key={key} {...p}><img src={url} alt={alt} title={title || undefined} /></figure>;
  }
  return <p key={key} {...p}><a className="book-download" href={url} download={src.split("/").pop()}>{alt || src}</a></p>;
}

// textAfter is a node's plain text as it will read: its removed words left out.
function textAfter(n: TreeNode): string {
  if (n.text !== undefined) return n.marks?.some((m) => m.type === "del") ? "" : n.text;
  return (n.content ?? []).map(textAfter).join("");
}

// inlines are a block's inline nodes. As it will read, removed words are left
// out, and added ones are new or changed (wordKinds); as a diff, each shows
// its ins or del mark.
function inlines(n: TreeNode, ctx: Ctx): ReactNode[] {
  const content = n.content ?? [];
  const kinds = ctx.diff ? [] : wordKinds(content);
  return content.map((c, i) => (kinds[i] === "hidden" ? null : <Fragment key={i}>{inline(c, ctx, kinds[i])}</Fragment>));
}

function inline(n: TreeNode, ctx: Ctx, kind?: WordKind): ReactNode {
  const a = n.attrs ?? {};
  switch (n.type) {
    case "text": {
      const all = [...(n.marks ?? [])].sort((x, y) => rank(x) - rank(y));
      const marks = ctx.diff ? all : all.filter((m) => m.type !== "ins" && m.type !== "del");
      // Nest the marks outermost-first: wrap from the innermost out.
      const inner = marks.reduceRight<ReactNode>((inner, m) => mark(m, inner, ctx), n.text ?? "");
      return added(n, kind, inner, ctx);
    }
    case "hard_break": return added(n, kind, <br />, ctx);
    case "footnote_ref": return <sup><a href={`#fn-${str(a.label)}`}>{str(a.label)}</a></sup>;
    case "inline_html": return str(a.raw);
    case "title_link": return added(n, kind, titleLink(a, ctx), ctx);
    default: return null;
  }
}

// added wraps an added inline node, as it will read: green when it is new,
// orange when it replaces removed words.
function added(n: TreeNode, kind: WordKind, inner: ReactNode, ctx: Ctx): ReactNode {
  if (kind !== "new" && kind !== "changed") return inner;
  const req = str(n.marks?.find((m) => m.type === "ins")?.attrs?.req);
  return <ins className={kind === "new" ? "change-ins" : "change-chg"} data-req={req || undefined} title={ctx.titles.get(req)}>{inner}</ins>;
}

// route is a book link's href: the page's route, with the node it names or the
// fragment that matched no heading; undefined for a page that isn't there.
function route(href: string, fragment: unknown, ctx: TreeContext): { to?: string; page?: string } | undefined {
  const l = pageLink(href);
  if (!l) return;
  const to = ctx.pageHref(l.page, l.node);
  const frag = str(fragment);
  return { page: l.page, to: to !== undefined && !l.node && frag ? `${to.split("#")[0]}#${frag}` : to };
}

function titleLink(a: Record<string, unknown>, ctx: TreeContext): ReactNode {
  const href = str(a.href);
  const r = route(href, a.fragment, ctx);
  if (!r) return href;
  if (r.to === undefined) return <span className="broken-link">{href}</span>;
  return <Anchor component={BooksLink} to={r.to}>{ctx.pageTitle(r.page!) ?? href}</Anchor>;
}

function mark(m: TreeMark, inner: ReactNode, ctx: TreeContext): ReactNode {
  const a = m.attrs ?? {};
  switch (m.type) {
    case "em": return <em>{inner}</em>;
    case "strong": return <strong>{inner}</strong>;
    case "code": return <code>{inner}</code>;
    case "strike": return <s>{inner}</s>;
    case "internal_phrase": return <span className="internal">{inner}</span>;
    case "directive": return <span data-directive={str(a.name)}>{inner}</span>;
    case "ins": return <ins className="change-ins" data-req={str(a.req) || undefined} title={ctx.titles.get(str(a.req))}>{inner}</ins>;
    case "del": return <del className="change-del" data-req={str(a.req) || undefined} title={ctx.titles.get(str(a.req))}>{inner}</del>;
    case "link": return link(a, inner, ctx);
    default: return inner;
  }
}

// relativePath is a relative href's path, without its query or fragment; ""
// for an external or fragment-only href.
const relativePath = (href: string) => (external(href) ? "" : href.split(/[?#]/)[0]!);

// fileLink is a relative link to a file of the book (not a page): its URL, from
// the page's folder, and its name; undefined for any other link.
function fileLink(href: string, ctx: TreeContext): { url: string; name: string } | undefined {
  if (ctx.path === undefined) return;
  const p = relativePath(href);
  if (p === "" || p.endsWith(".md")) return;
  const target = resolve(ctx.path, p);
  if (target === undefined) return;
  return { url: ctx.fileUrl(target), name: target.split("/").pop()! };
}

// link is a link mark: a book link to its route (or broken, for a page that
// isn't there), a URL that is safe, or plain text.
function link(a: Record<string, unknown>, inner: ReactNode, ctx: TreeContext): ReactNode {
  const href = str(a.href);
  const title = str(a.title) || undefined;
  const r = route(href, a.fragment, ctx);
  if (r) {
    if (r.to === undefined) return <span className="broken-link" title={title}>{inner}</span>;
    return <Anchor component={BooksLink} to={r.to} title={title}>{inner}</Anchor>;
  }
  if (!safeUrl(href)) return <>{inner}</>;
  // A page links to another by id: a relative .md link names no page.
  if (relativePath(href).endsWith(".md")) return <span className="broken-link" title={title}>{inner}</span>;
  const file = fileLink(href, ctx);
  if (file) return <a className="book-download" href={file.url} download={file.name} title={title}>{inner}</a>;
  if (href.startsWith("#")) return <a href={href} title={title}>{inner}</a>;
  return <a href={href} title={title} target="_blank" rel="noreferrer">{inner}</a>;
}
