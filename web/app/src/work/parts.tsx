import type { PartProps } from "../dock/kinds";

// The work item's parts of a stage tab (the architecture book's stage page,
// Tab kinds): placeholders, each filled in by its own change.

export function ItemPart({ param }: PartProps) {
  return <div className="dock-stub">Item · {param}</div>;
}

export function BooksPart({ param }: PartProps) {
  return <div className="dock-stub">Books · {param}</div>;
}
