import type { ReactNode } from "react";
import type { Conversation } from "../api/types";
import { ConversationView } from "../conversation/ConversationView";

// ConversationPane is a conversation (the architecture book's stage page, "The shared panes"):
// the conversation view of channel, which fetches its own data, with its
// messages, open asks, status strip, and composer. frame, when given, lays
// out the pane around the log with no session view, as the work item pane
// does with its work log. h is its height: the page's under the title bar
// by default, "100%" in a stage part.
export function ConversationPane({ channel, frame, h }: {
  channel: string; frame?: (c: Conversation, log: ReactNode) => ReactNode; h?: string;
}) {
  return <ConversationView id={channel} frame={frame} h={h} />;
}
