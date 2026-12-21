import { Anchor } from "@mantine/core";
import { toJsxRuntime, type Components } from "hast-util-to-jsx-runtime";
import { useEffect, useMemo, type ComponentProps, type ReactNode } from "react";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
import { Link, useLocation } from "react-router";
import { APP } from "../paths";
import { Mermaid } from "./Mermaid";
import { render, type RenderContext } from "./render";
import { safeUrl } from "./render/blocks";

// BookPage is a page, rendered in the browser from its text with the book
// build's pipeline (render/). mark wraps the whole page as a request's new
// page (green) or a page it removes (struck through in red).
export function BookPage({ text, context, mark }: { text: string; context: RenderContext; mark?: "new" | "old" }) {
  const { hash } = useLocation();
  const body = useMemo(() => toJsxRuntime(render(text, context).hast, { Fragment, jsx, jsxs, components, passKeys: true }), [text, context]);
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
  return (
    <article className="book-doc">
      {mark === "new" ? <div className="overlay-new"><ins>{body}</ins></div> : mark === "old" ? <div className="overlay-old"><del>{body}</del></div> : body}
    </article>
  );
}

// BookLink is a link on a page: to a route in the app, a heading on the page,
// a file (a download), or the web; a URL that isn't http, https or mailto
// shows as its text.
function BookLink({ href = "", children, ...rest }: ComponentProps<"a">): ReactNode {
  if (href.startsWith(APP)) return <Anchor component={Link} to={href} {...rest}>{children}</Anchor>;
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
