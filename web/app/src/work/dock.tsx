import type { PanelProps } from "../dock/panels";

// The Work tab's panels in the dock (the architecture book's member-tabs.md, Panels):
// placeholders until the dock is wired; each names its kind and param.
const stub = (kind: string) => function Stub({ param }: PanelProps) {
  return <p className="dock-stub" data-kind={kind}>{param ? `${kind}: ${param}` : kind}</p>;
};

export const WorkTreePanel = stub("work-tree");
export const WorkItemPanel = stub("work-item");
export const WorkLogPanel = stub("work-log");
export const WorkBooksPanel = stub("work-books");
export const ItemPanel = stub("item");
