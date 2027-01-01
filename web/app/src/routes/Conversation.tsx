import { Navigate, useParams } from "react-router";
import { ConversationView, PAGE_HEIGHT } from "../conversation/ConversationView";
import { useConversation } from "../conversation/useConversation";
import { SessionInfo } from "../panes/SessionInfo";
import { workPath } from "../paths";

// Conversation is Comms' open conversation, with Session info under it. A
// work log opens with its unit in the Work tab instead (its label is the
// unit's key), so a link to one in a message, a push, or a mention still
// lands on the log (the architecture book's stage page, The address).
export function Conversation() {
  const { channel = "" } = useParams();
  const c = useConversation(channel).data?.pages[0];
  if (c?.kind === "work") return <Navigate to={workPath(c.label)} replace />;
  return (
    <div style={{ height: PAGE_HEIGHT }}>
      <SessionInfo key={channel} channel={channel}>
        <ConversationView key={channel} id={channel} h="100%" />
      </SessionInfo>
    </div>
  );
}
