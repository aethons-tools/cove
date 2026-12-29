import type { PanelProps } from "../dock/panels";

// The rail's panels in the dock (the architecture book's member-tabs.md, Panels):
// placeholders until the dock is wired; each names its kind and param.
const stub = (kind: string) => function Stub({ param }: PanelProps) {
  return <p className="dock-stub" data-kind={kind}>{param ? `${kind}: ${param}` : kind}</p>;
};

export const RailPanel = stub("rail");
export const ConversationPanel = stub("conversation");
export const SessionInfoPanel = stub("session-info");
