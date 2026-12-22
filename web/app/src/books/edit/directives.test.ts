// @vitest-environment node
import { describe, expect, it } from "vitest";
import { fromMarkdown } from "mdast-util-from-markdown";
import { directiveFromMarkdown } from "mdast-util-directive";
import { directive as bookDirective } from "micromark-extension-directive";
// MDXEditor 4.6.5 parses with its own copy, 3.0.2; the book build and the
// Books view's renderer (remark-directive 4.0.0) with 4.0.0.
import { directive as editorDirective } from "../../../node_modules/@mdxeditor/editor/node_modules/micromark-extension-directive/index.js";

type Ext = typeof bookDirective;
const tree = (text: string, ext: Ext) =>
  JSON.stringify(fromMarkdown(text, { extensions: [ext()], mdastExtensions: [directiveFromMarkdown()] }), (k, v) => (k === "position" ? undefined : v));
const same = (text: string) => tree(text, editorDirective) === tree(text, bookDirective);

describe("the editor's and the book build's directive parsers", () => {
  it("parse the directive forms the books use alike", () => {
    for (const text of [
      ":::internal\nTeam only.\n:::\n",
      "::::internal\nOuter.\n\n:::note\nInner.\n:::\n::::\n",
      ":::note\nA note.\n:::\n",
      ":::mf-change{req=COV-1 id=1}\nNew words.\n:::\n",
      ":::mf-delete{req=COV-1 id=3}\nGone soon.\n:::\n",
      "::mf-insert{req=COV-1 id=2}\n",
      "Some :mf-change[new *words*]{req=COV-1 id=a} in a line, and :mf-insert{req=COV-1 id=b}.\n",
      "A :internal[team note] here.\n",
      "Not one: https://example.com, a: b, `10:30`.\n",
    ]) expect(same(text), text).toBe(true);
  });

  // They differ here: 4.0.0 takes a name or an attribute name that starts
  // with a digit or holds a non-ASCII letter, and keeps a label's trailing
  // space. So a time in prose, 10:30, is a directive (:30) to the book build
  // and text to the editor. No page in the books has one today outside code.
  it("differ on names that start with a digit or aren't ASCII, and on a label's trailing space", () => {
    expect(tree("Open at 10:30.\n", bookDirective)).toContain(`"type":"textDirective","name":"30"`);
    expect(tree("Open at 10:30.\n", editorDirective)).not.toContain("textDirective");
    for (const text of [":é[x]\n", "::x{1a=b}\n", "::x{é=b}\n", ":::x{-a=b}\nt\n:::\n", ":x[a ]\n"]) expect(same(text), text).toBe(false);
  });
});
