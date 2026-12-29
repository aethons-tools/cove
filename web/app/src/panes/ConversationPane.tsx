import type { ReactNode } from "react";
import type { Conversation } from "../api/types";
import { ConversationView } from "../conversation/ConversationView";

// ConversationPane is a conversation (member-tabs.md, "The shared panes"):
// the conversation view of channel, which fetches its own data, with its
// messages, open asks, status strip, and composer. frame, when given, lays
// out the pane around the log with no session view, as the work item pane
// does with its work log.
export function ConversationPane({ channel, frame }: {
  channel: string; frame?: (c: Conversation, log: ReactNode) => ReactNode;
}) {
  return <ConversationView id={channel} frame={frame} />;
}
