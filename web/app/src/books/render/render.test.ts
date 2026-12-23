import { describe, expect, it } from "vitest";
import { toHtml } from "hast-util-to-html";
import { order, place, unmark } from "./apply";
import { parseRequest, type Request } from "./model";
import { render, type RenderContext } from "./index";
import { sized } from "../Mermaid";

const ctx: RenderContext = {
  path: "usage/books.md",
  pages: new Map([["usage/books.md", "Books"], ["usage/status.md", "The status page"], ["index.md", "Start"]]),
  pageUrl: (p, hash) => `/app/user/p/jam/books/arch/${p.replace(/\.md$/, "")}${hash}`,
  fileUrl: (p) => `/app/user/api/projects/jam/books/arch/files/${p}`,
};
const html = (text: string, c: RenderContext = ctx) => toHtml(render(text, c).hast);

describe("render", () => {
  it("renders the as-is text: an mf-del gives way to what it holds, an mf-ins to nothing", () => {
    const out = html("# Books\n\n:::mf-del{req=COV-1}\nOld text.\n:::\n:::mf-ins{req=COV-1}\nNew text.\n:::\n\nA :mf-del[phrase]{req=COV-2}:mf-ins[word]{req=COV-2} here.\n\n:mf-ins[All new.]{req=COV-2}\n");
    expect(out).toContain("<p>Old text.</p>");
    expect(out).toContain("<p>A phrase here.</p>");
    expect(out).not.toContain("New text.");
    expect(out).not.toContain("All new.");
    expect(out).not.toContain("mf-");
  });

  it("links a page to its route, with its title for an empty link, and a missing page as broken text", () => {
    const r = render("# Books\n\nSee [](status.md#the-page), [start](../index.md), and [gone](nowhere.md).\n", ctx);
    const out = toHtml(r.hast);
    expect(out).toContain('<a href="/app/user/p/jam/books/arch/usage/status#the-page">The status page</a>');
    expect(out).toContain('<a href="/app/user/p/jam/books/arch/index">start</a>');
    expect(out).toContain('<span class="broken-link" title="link to a page that isn&#x27;t there: nowhere.md">gone</span>');
    expect(r.messages).toEqual([expect.objectContaining({ level: "error", message: "link to a page that isn't there: nowhere.md" })]);
  });

  it("loads a raster image from the books API, and makes an SVG or an attachment a download link", () => {
    const out = html("# Books\n\n![A pic](../images/pic.png)\n\n![A chart](../images/chart.svg)\n\n[The mockup](../attachments/mock.html)\n");
    expect(out).toContain('<img src="/app/user/api/projects/jam/books/arch/files/images/pic.png" alt="A pic">');
    expect(out).toContain('<a href="/app/user/api/projects/jam/books/arch/files/images/chart.svg" download="chart.svg" class="book-download">A chart</a>');
    expect(out).toContain('<a href="/app/user/api/projects/jam/books/arch/files/attachments/mock.html" download="mock.html" class="book-download">The mockup</a>');
  });

  it("marks team-only content and a note, and turns a mermaid fence into a block to draw", () => {
    const out = html("# Books\n\n:::internal\nTeam text.\n:::\n\n:::note\nA note.\n:::\n\n```mermaid alt=\"The flow\"\ngraph LR; A-->B\n```\n");
    expect(out).toContain('<div class="internal"><p>Team text.</p></div>');
    expect(out).toContain('<div class="note"><p>A note.</p></div>');
    expect(out).toContain('<div class="book-mermaid" data-alt="The flow">graph LR; A-->B</div>');
  });

  it("keeps a table's HTML, and drops other raw HTML", () => {
    const r = render('# Books\n\n<table><tr><td colspan="2" style="x">cell</td></tr></table>\n\n<script>alert(1)</script>\n', ctx);
    const out = toHtml(r.hast);
    expect(out).toContain('<td colspan="2">cell</td>');
    expect(out).not.toContain("script");
  });
});

const request = (id: string, yml: string): Request => parseRequest(id, yml)!;

describe("applying requests", () => {
  const page = "# Books\n\n:::mf-del{req=COV-1}\nOld text.\n:::\n:::mf-ins{req=COV-1}\nNew text.\n:::\n\n:::mf-ins{req=COV-2}\nAdded text.\n:::\n\n:::mf-del{req=COV-2}\nGone text.\n:::\n";
  const one = request("COV-1", "title: One\nchangelog: x\n");
  const two = request("COV-2", "title: Two\nchangelog: x\nafter: [COV-1]\n");

  it("marks a change, an insert, and a delete, each named by its request", () => {
    let text = page;
    for (const r of [one, two]) text = place(text, r);
    const out = toHtml(render(text, { ...ctx, overlay: { titles: new Map([["COV-1", "One"], ["COV-2", "Two"]]) } }).hast);
    expect(out).toContain('<div class="overlay-changed" data-req="COV-1"><div class="change-nav"><span class="change-name">COV-1: One</span></div><ins><p>New text.</p></ins></div>');
    expect(out).toContain('<div class="overlay-new" data-req="COV-2"><div class="change-nav"><span class="change-name">COV-2: Two</span></div><ins><p>Added text.</p></ins></div>');
    expect(out).toContain('<div class="overlay-old" data-req="COV-2"><div class="change-nav"><span class="change-name">COV-2: Two</span></div><del><p>Gone text.</p></del></div>');
    expect(out).not.toContain("Old text.");
  });

  it("marks text a request puts in a line", () => {
    const r = request("COV-3", "title: Three\nchangelog: x\n");
    const out = toHtml(render(place("# Books\n\nSome :mf-del[old words]{req=COV-3}:mf-ins[new &#91;words]{req=COV-3} here, :mf-ins[and more]{req=COV-3}.\n", r), { ...ctx, overlay: {} }).hast);
    expect(out).toContain('<p>Some <ins class="overlay-changed" data-req="COV-3" title="COV-3">new [words</ins> here, <ins class="overlay-new" data-req="COV-3" title="COV-3">and more</ins>.</p>');
  });

  it("gives each element its lines with lines, a marked passage from its marker to its end", () => {
    const text = place(page, one);
    const out = toHtml(render(text, { ...ctx, lines: true, overlay: {} }).hast);
    expect(out).toContain('<h1 id="books" data-lines="1-1">Books</h1>');
    // The change's passage: its marker (line 3) to its end marker (line 6).
    expect(out).toContain('<div class="overlay-changed" data-req="COV-1" data-lines="3-6">');
    expect(out).toContain('<p data-lines="4-4">New text.</p>');
    expect(toHtml(render(text, { ...ctx, overlay: {} }).hast)).not.toContain("data-lines");
  });

  it("keeps the blocks after a mark written with no blank line apart from it", () => {
    const tight = "# T\n:::mf-del{req=COV-1}\n\n# T\n\n:::\n:::mf-ins{req=COV-1}\n\n# T\n\nIntro.\n\n:::\nFirst.\n";
    expect(unmark(place(tight, one))).toMatch(/Intro\.\n\nFirst\.\n$/);
  });

  it("orders requests by their after, takes in those a request's after names, and leaves out one that conflicts", () => {
    const reqs = new Map([["COV-1", one], ["COV-2", two]]);
    expect(order(["COV-2"], reqs, new Map())).toEqual({ applied: ["COV-1", "COV-2"], left: [] });
    const conflicted = new Map([["COV-1", { ready: false, conflicts: ["COV-9"], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 }]]);
    expect(order(["COV-2"], reqs, conflicted)).toEqual({ applied: [], left: [{ req: "COV-1", reason: "conflict" }, { req: "COV-2", reason: "after" }] });
  });
});

describe("a Mermaid diagram's image", () => {
  it("takes its size from its viewBox", () => {
    expect(sized('<svg id="m" width="100%" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 208.5 70" style="max-width: 208px;"><g/></svg>'))
      .toBe('<svg width="208.5" height="70" id="m" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 208.5 70" style="max-width: 208px;"><g/></svg>');
    expect(sized("<svg><g/></svg>")).toBe("<svg><g/></svg>");
  });
});
