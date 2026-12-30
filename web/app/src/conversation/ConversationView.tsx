import { Loader, Stack, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { apiPost } from "../api/client";
import type { Conversation } from "../api/types";
import { Problem } from "../Problem";
import { ConversationHeader } from "./ConversationHeader";
import { MessageList } from "./MessageList";
import { PresenceStrip } from "./PresenceStrip";
import { messagesOf, useConversation } from "./useConversation";
import { useLocation, useSearchParams } from "react-router";
import { useBoot } from "../BootContext";
import { Composer, type ComposerHandle } from "../composer/Composer";
import { OpenAsks } from "../asks/OpenAsks";
import { SessionView } from "../session/SessionView";
import { useFocusReport } from "../push/useFocusReport";
import { Seen } from "./seen";

// ConversationView is one open conversation: header, messages, presence. It
// marks the conversation read up to its newest message while the page is
// visible and the conversation seen (History has no cursor: never). frame, when given, lays out the
// page itself around the log (its messages and composer), with no session
// view: a unit of work's page. h is its height (default the page's, under
// the title bar).
export function ConversationView({ id, withSession = true, frame, h = PAGE_HEIGHT }: {
  id: string; withSession?: boolean; frame?: (c: Conversation, log: ReactNode) => ReactNode; h?: string;
}) {
  const q = useConversation(id);
  const client = useQueryClient();
  const here = useLocation();
  const [search] = useSearchParams();
  const boot = useBoot();
  const [stick, setStick] = useState(0);
  const composer = useRef<ComposerHandle>(null);
  const head = q.data?.pages[0];
  const lastSeq = head?.lastSeq ?? 0;
  const canRead = !!head?.sendTo;
  const seen = useContext(Seen);
  // With Web Push, the conversation you are reading isn't pushed to you.
  useFocusReport(canRead && seen ? id : null, boot.pushFocus);

  useEffect(() => {
    if (!canRead || !seen || lastSeq <= 0) return;
    const send = () => {
      if (document.visibilityState !== "visible") return;
      void apiPost(`conversations/${encodeURIComponent(id)}/read`, { seq: lastSeq })
        .then(() => client.invalidateQueries({ queryKey: ["rail"] }))
        .catch(() => {}); // a failed mark-read is retried on the next change
    };
    send();
    document.addEventListener("visibilitychange", send);
    return () => document.removeEventListener("visibilitychange", send);
  }, [id, lastSeq, canRead, seen, client]);

  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return <Problem error={q.error!} here={here.pathname + here.search} />;
  const c = q.data.pages[0]!;
  const jumpToAsk = (a: string) => document.getElementById(`ask-${a}`)?.scrollIntoView({ behavior: "smooth", block: "center" });
  const main = (
    <>
      <OpenAsks asks={c.openAsks} onJump={jumpToAsk} />
      {/* A failed refresh keeps what's loaded (and the reader's place) on screen. */}
      {q.error && <Problem error={q.error} here={here.pathname + here.search} />}
      <MessageList messages={messagesOf(q.data.pages)} channel={id} earlier={q.hasNextPage}
        loadingEarlier={q.isFetchingNextPage} onEarlier={() => void q.fetchNextPage()} stickToEnd={stick}
        onDiscuss={c.sendTo ? (card) => composer.current?.discuss(card.id, card.questionLine) : undefined} />
      <PresenceStrip channel={id} />
      {c.sendTo
        ? <Composer ref={composer} key={c.sendTo} to={c.sendTo} label={c.label} attachMax={boot.attachMax} accent={c.color || undefined}
            onSent={() => setStick((n) => n + 1)} />
        : <Text size="sm" c="dimmed" p="xs">{c.finished
          ? "This conversation has finished. You can read it but not post to it."
          : "From before the upgrade: read-only."}</Text>}
    </>
  );
  if (frame) return frame(c, main);
  return (
    <Stack gap={0} h={h}>
      {withSession
        ? <SessionView id={c.session || null} linked={search.get("tab")} onAsk={jumpToAsk}
            header={<ConversationHeader c={c} />}>{main}</SessionView>
        : <><ConversationHeader c={c} />{main}</>}
    </Stack>
  );
}

// PAGE_HEIGHT is the app page's height under the title bar.
export const PAGE_HEIGHT = "calc(100dvh - var(--app-shell-header-height, 0px) - 2 * var(--app-shell-padding, 0px))";
