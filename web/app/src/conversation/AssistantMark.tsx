// AssistantMark is the ✻ that marks what a session's assistant did for it
// (docs/modules/ROOT/pages/usage/jam/session-assistant.adoc#marks): a message
// it sent, or a focus line it set. tip is its tooltip.
export function AssistantMark({ tip, color }: { tip: string; color?: string }) {
  return <span className="jam-assistant-mark" role="img" aria-label={tip} title={tip} style={{ marginLeft: 4, cursor: "help", color }}>✻</span>;
}
