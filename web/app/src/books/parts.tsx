import type { PartProps } from "../dock/kinds";

// A book's parts of a stage tab (the architecture book's stage page, Tab
// kinds): placeholders, each filled in by its own change.

export function TocPart({ param }: PartProps) {
  return <div className="dock-stub">Contents · {param}</div>;
}

export function PagePart({ param }: PartProps) {
  return <div className="dock-stub">Page · {param}</div>;
}

export function DetailsPart({ param }: PartProps) {
  return <div className="dock-stub">Details · {param}</div>;
}
