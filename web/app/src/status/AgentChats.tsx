import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, type FormEvent } from "react";
import { apiPost, type ApiError } from "../api/client";
import type { AgentItem, RailResponse, SendMessageRequest } from "../api/types";
import { MessageBody } from "../conversation/MessageBody";
import { messagesOf, useConversation } from "../conversation/useConversation";
import { useActivity } from "../session/useActivity";
import type { Pointer } from "./statuses";

// standingAgents is the rail's Agents without the ticket sessions (each
// the current worker of a unit of work): the tabs of the chats.
export const standingAgents = (rail: RailResponse | undefined): AgentItem[] => {
  const workers = new Set(rail?.work.map((w) => w.worker.id) ?? []);
  return (rail?.agents ?? []).filter((a) => !workers.has(a.session));
};

// editorOf is the agent whose name says it is the editor, if any.
export const editorOf = (agents: AgentItem[]) => agents.find((a) => /editor/i.test(a.card.name));

// withPointer is body with what the viewer points at, as a line agents read
// as it is.
export const withPointer = (body: string, p: Pointer | null) =>
  (p ? `${body}\n\nPointing at: ${p.label}${p.url ? ` ${p.url}` : ""}` : body);

type Props = {
  agents: AgentItem[];
  tab: string; // the open tab's session ("" = none)
  onTab: (session: string) => void;
  draft: string;
  onDraft: (s: string) => void;
  pointing: Pointer | null;
  on: "map" | "board"; // what the viewer clicks to point
};

// AgentChats is the right HUD, floating over the board: one tab per standing
// agent, each the viewer's dm with it, as the Inbox shows it; what the viewer
// points at goes with each message.
export function AgentChats({ agents, tab, onTab, draft, onDraft, pointing, on }: Props) {
  const open = agents.find((a) => a.session === tab) ?? agents[0];
  return (
    <aside className="hud chats" aria-label="Agents">
      <div className="hdr">Agents</div>
      {agents.length === 0
        ? <p className="dim pad">No agents are running for you to talk to.</p>
        : (
          <>
            <div className="tabs" role="tablist">
              {agents.map((a) => (
                <button key={a.session} type="button" role="tab" aria-selected={a === open} className={a === open ? "on" : ""} onClick={() => onTab(a.session)}>
                  {a.card.name}
                </button>
              ))}
            </div>
            {open && <Chat key={open.session} agent={open} draft={draft} onDraft={onDraft} pointing={pointing} on={on} />}
          </>
        )}
    </aside>
  );
}

function Chat({ agent, draft, onDraft, pointing, on }: {
  agent: AgentItem; draft: string; onDraft: (s: string) => void; pointing: Pointer | null; on: "map" | "board";
}) {
  const client = useQueryClient();
  const activity = useActivity(agent.session).data?.pages[0];
  const dm = activity?.dmChannel ?? "";
  const send = useMutation<unknown, ApiError, string>({
    mutationFn: (body) => apiPost("messages", { to: `session:${agent.session}`, body: withPointer(body, pointing) } satisfies SendMessageRequest),
    onSuccess: () => {
      onDraft("");
      void client.invalidateQueries({ queryKey: ["session", agent.session] });
      void client.invalidateQueries({ queryKey: ["conversation"] });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (draft.trim()) send.mutate(draft);
  };
  return (
    <>
      {dm ? <History channel={dm} /> : <div className="log dim pad">No messages with {agent.card.name} yet.</div>}
      <div className="point">
        {pointing ? <>Pointing at <b>{pointing.label}</b></> : `Pointing at nothing: click the ${on} to point`}
      </div>
      {send.error && <div className="err pad">Couldn't send: {send.error.message}</div>}
      <form className="say" onSubmit={submit}>
        <input aria-label={`Message ${agent.card.name}`} placeholder={`Message ${agent.card.name}…`} value={draft} onChange={(e) => onDraft(e.target.value)} />
        <button type="submit" disabled={send.isPending}>Send</button>
      </form>
    </>
  );
}

// History is the dm's messages, oldest first, scrolled to the newest.
function History({ channel }: { channel: string }) {
  const q = useConversation(channel);
  const ref = useRef<HTMLDivElement>(null);
  const msgs = q.data ? messagesOf(q.data.pages) : [];
  useEffect(() => { ref.current?.scrollTo?.({ top: ref.current.scrollHeight }); }, [msgs.length]);
  return (
    <div className="log" ref={ref} aria-label="Messages">
      {msgs.map((m) => (
        <div key={m.seq} className={m.mine ? "msg me" : "msg"}>
          <div className="who">{m.from} · {m.at}</div>
          <MessageBody html={m.body} plain={m.plain} />
        </div>
      ))}
    </div>
  );
}
