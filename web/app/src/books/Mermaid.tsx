import { useComputedColorScheme } from "@mantine/core";
import { useEffect, useId, useState } from "react";

// Mermaid draws a ```mermaid fence in the browser, with Mermaid loaded as a
// lazy chunk, as an image with alt as its text, as the book build's
// diagrams.js makes it one (an <img> of the SVG: Mermaid's inline styles stay
// in the image). Mermaid 13 draws labels as SVG text only, so they show in the
// <img>, where HTML labels in a foreignObject don't. Until it is drawn, or when
// it can't be, it shows the source.
export function Mermaid({ source, alt }: { source: string; alt: string }) {
  const scheme = useComputedColorScheme("light");
  const id = `book-mermaid-${useId().replace(/[^\w-]/g, "")}`;
  const [drawn, setDrawn] = useState<{ source: string; url?: string; error?: string }>();
  useEffect(() => {
    let gone = false;
    let url: string | undefined;
    import("mermaid").then(async ({ default: mermaid }) => {
      mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme: scheme === "dark" ? "dark" : "default" });
      const { svg } = await mermaid.render(id, source);
      if (gone) return;
      url = URL.createObjectURL(new Blob([sized(svg)], { type: "image/svg+xml" }));
      setDrawn({ source, url });
    }).catch((e: unknown) => {
      if (!gone) setDrawn({ source, error: e instanceof Error ? e.message : String(e) });
    });
    return () => {
      gone = true;
      if (url) URL.revokeObjectURL(url);
    };
  }, [id, source, scheme]);
  if (drawn?.source === source && drawn.url) return <img className="book-diagram" src={drawn.url} alt={alt} />;
  return (
    <figure className="book-diagram-source" aria-label={alt}>
      {drawn?.source === source && drawn.error && <div className="note">Diagram not drawn: {drawn.error}</div>}
      <pre><code>{source}</code></pre>
    </figure>
  );
}

// sized gives Mermaid's svg its size from its viewBox in place of
// width="100%" (an <img> of that has no natural size), as diagrams.js does.
export function sized(svg: string): string {
  const open = svg.match(/^\s*<svg\b[^>]*>/);
  const box = open?.[0].match(/\sviewBox="\s*[-\d.]+[\s,]+[-\d.]+[\s,]+([\d.]+)[\s,]+([\d.]+)\s*"/);
  if (!open || !box) return svg;
  const tag = open[0].trim().replace(/\s(?:width|height)="[^"]*"/g, "").replace(/^<svg/, `<svg width="${box[1]}" height="${box[2]}"`);
  return tag + svg.slice(open[0].length);
}
