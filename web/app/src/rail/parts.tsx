import type { PartProps } from "../dock/kinds";

// The rail's parts of a stage tab (the architecture book's stage page, Tab
// kinds): placeholders, each filled in by its own change.

export function ConversationPart({ param }: PartProps) {
  return <div className="dock-stub">Conversation · {param}</div>;
}

export function SessionStatusPart({ param }: PartProps) {
  return <div className="dock-stub">Session status · {param}</div>;
}
