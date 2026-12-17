import { Button, Center, Divider, ScrollArea, Text } from "@mantine/core";
import { Fragment, useEffect, useLayoutEffect, useRef } from "react";
import type { AskCard, MessageRow } from "../api/types";
import { Message } from "./Message";
import { dayLabel, sameDay } from "./days";

// MessageList shows the messages oldest-first with day dividers. It opens
// at the newest, stays pinned there while new ones arrive or anything grows
// or shrinks after render (unless the reader scrolled up), and keeps position
// when older ones load above.
export function MessageList({ messages, channel, earlier, loadingEarlier, onEarlier, stickToEnd, onDiscuss }: {
  messages: MessageRow[]; channel: string; earlier: boolean; loadingEarlier: boolean; onEarlier: () => void; stickToEnd?: number; onDiscuss?: (c: AskCard) => void;
}) {
  const viewport = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const lastTop = useRef(0);
  const prev = useRef<{ first?: number; height: number }>({ height: 0 });
  const empty = messages.length === 0;

  useLayoutEffect(() => {
    const el = viewport.current;
    if (!el) return;
    const first = messages[0]?.seq;
    if (prev.current.first !== undefined && first !== undefined && first < prev.current.first) {
      el.scrollTop += el.scrollHeight - prev.current.height; // older loaded above: keep the view
    } else if (pinned.current) {
      el.scrollTop = el.scrollHeight;
    }
    prev.current = { first, height: el.scrollHeight };
  }, [messages]);

  // Heights that settle after the layout pass above (images, code blocks,
  // fonts, ask cards) and a viewport that shrinks (the composer growing, a
  // resize) leave a pinned list short of the bottom: follow them.
  useEffect(() => {
    const el = viewport.current;
    if (!el || empty) return;
    const ro = new ResizeObserver(() => { if (pinned.current) el.scrollTop = el.scrollHeight; });
    ro.observe(el);
    if (el.firstElementChild) ro.observe(el.firstElementChild);
    return () => ro.disconnect();
  }, [empty]);

  useEffect(() => { pinned.current = true; }, [channel]);
  useEffect(() => { pinned.current = true; }, [stickToEnd]); // a send ends at the bottom

  if (empty) return <Center flex={1}><Text c="dimmed">No messages yet.</Text></Center>;
  return (
    // Focusable (never tabbed to), so selecting text focuses the list: VS Code
    // 1.143's Copy refocuses the composer, losing the selection, when the
    // page itself has focus (microsoft/vscode#343489, fixed in 1.144).
    <ScrollArea flex={1} viewportRef={viewport} viewportProps={{ tabIndex: -1, style: { outline: "none" } }} onScrollPositionChange={() => {
      // Only the reader scrolling up unpins: a scroll event that lands after
      // content grew but before the re-pin above must not.
      const el = viewport.current;
      if (!el) return;
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) pinned.current = true;
      else if (el.scrollTop < lastTop.current) pinned.current = false;
      lastTop.current = el.scrollTop;
    }}>
      {earlier && <Center my="xs"><Button variant="subtle" size="xs" loading={loadingEarlier} onClick={onEarlier}>Load earlier</Button></Center>}
      {messages.map((m, i) => (
        <Fragment key={m.seq}>
          {(i === 0 || !sameDay(messages[i - 1]!.time, m.time)) && <Divider my="xs" label={dayLabel(m.time)} labelPosition="center" />}
          <Message m={m} channel={channel} onDiscuss={onDiscuss} />
        </Fragment>
      ))}
    </ScrollArea>
  );
}
