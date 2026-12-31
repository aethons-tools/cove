import type { PartProps } from "../dock/kinds";

// A map's parts of a stage tab (the architecture book's stage page, Tab
// kinds): placeholders, each filled in by its own change.

export function MapPart({ param }: PartProps) {
  return <div className="dock-stub">Map · {param}</div>;
}

export function StatusListsPart({ param }: PartProps) {
  return <div className="dock-stub">Status lists · {param}</div>;
}

export function AgentChatsPart({ param }: PartProps) {
  return <div className="dock-stub">Agent chats · {param}</div>;
}
