// @vitest-environment node
import { describe, expect, it } from "vitest";
import { createRequire } from "node:module";
import remarkDirective from "remark-directive";
import remarkParse from "remark-parse";
import { unified } from "unified";

// MDXEditor 4.6.5 parses with its own copy of micromark-extension-directive,
// 3.0.2; the book build and the Books view's renderer (remark-directive
// 4.0.0) with 4.0.0. The editor's parser is loaded as MDXEditor resolves it.
const fromEditor = createRequire(createRequire(import.meta.url).resolve("@mdxeditor/editor"));
const load = (name: string) => import(/* @vite-ignore */ fromEditor.resolve(name));
const [{ fromMarkdown }, { directiveFromMarkdown }, { directive }] = await Promise.all(
  ["mdast-util-from-markdown", "mdast-util-directive", "micromark-extension-directive"].map(load));

const json = (tree: unknown) => JSON.stringify(tree, (k, v) => (k === "position" ? undefined : v));
const editorTree = (text: string) => json(fromMarkdown(text, { extensions: [directive()], mdastExtensions: [directiveFromMarkdown()] }));
const bookTree = (text: string) => json(unified().use(remarkParse).use(remarkDirective).parse(text));
const same = (text: string) => editorTree(text) === bookTree(text);

describe("the editor's and the book build's directive parsers", () => {
  it("parse the directive forms the books use alike", () => {
    for (const text of [
      ":::internal\nTeam only.\n:::\n",
      "::::internal\nOuter.\n\n:::note\nInner.\n:::\n::::\n",
      ":::note\nA note.\n:::\n",
      ":::mf-del{req=COV-1}\nOld words.\n:::\n:::mf-ins{req=COV-1}\nNew words.\n:::\n",
      ":::mf-del{req=COV-1}\n\nGone soon.\n\n:::\n",
      "::::mf-ins{req=COV-1}\n\n:::mf-del{req=COV-2}\nTheirs.\n:::\n\n::::\n",
      "Some :mf-del[old *words*]{req=COV-1}:mf-ins[new *words*]{req=COV-1} in a line, and :mf-ins[more]{req=COV-1}.\n",
      "A :internal[team note] here.\n",
      "Not one: https://example.com, a: b, `10:30`.\n",
    ]) expect(same(text), text).toBe(true);
  });

  // They differ here: 4.0.0 takes a name or an attribute name that starts
  // with a digit or holds a non-ASCII letter, and keeps a label's trailing
  // space. So a time in prose, 10:30, is a directive (:30) to the book build
  // and text to the editor. No page in the books has one today outside code.
  it("differ on names that start with a digit or aren't ASCII, and on a label's trailing space", () => {
    expect(bookTree("Open at 10:30.\n")).toContain(`"type":"textDirective","name":"30"`);
    expect(editorTree("Open at 10:30.\n")).not.toContain("textDirective");
    for (const text of [":é[x]\n", "::x{1a=b}\n", "::x{é=b}\n", ":::x{-a=b}\nt\n:::\n", ":x[a ]\n"]) expect(same(text), text).toBe(false);
  });
});
