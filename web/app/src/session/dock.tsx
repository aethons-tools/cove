import type { PanelProps } from "../dock/panels";

// The session view's panels in the dock (the architecture book's member-tabs.md, Panels):
// placeholders until the dock is wired; each names its kind and param.
const stub = (kind: string) => function Stub({ param }: PanelProps) {
  return <p className="dock-stub" data-kind={kind}>{param ? `${kind}: ${param}` : kind}</p>;
};

export const SessionPanel = stub("session");
export const ThinkingPanel = stub("thinking");
export const PreviewsPanel = stub("previews");
export const ArtifactsPanel = stub("artifacts");
export const StatusPanel = stub("status");
