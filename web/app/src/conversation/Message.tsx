import { Anchor, Group, Image, Paper, Text, UnstyledButton } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useRef } from "react";
import { Link } from "react-router";
import { APP, blobPath } from "../paths";
import type { AskCard, MessageRow } from "../api/types";
import { AskCardView } from "../asks/AskCard";
import { BoardCard } from "../boards/BoardCard";
import { AssistantMark } from "./AssistantMark";
import { MessageBody } from "./MessageBody";
import { copyText } from "./copy";
import { timeOf } from "./days";
import { useBlobUrl } from "../blobs";

const CARD_NAME: Record<string, string> = { ask: "ask", board: "whiteboard" };

// Message is one row: a system line, a card placeholder, or a bubble.
export function Message({ m, channel, onDiscuss }: { m: MessageRow; channel: string; onDiscuss?: (c: AskCard) => void }) {
  const bodyRef = useRef<HTMLDivElement>(null);
  if (m.system) {
    return <Text data-seq={m.seq} size="xs" c="dimmed" ta="center" my={4}>{m.sysText} <Text span inherit>· {timeOf(m.time)}</Text></Text>;
  }
  if (m.card === "ask" && m.ask) {
    return <div data-seq={m.seq}><AskCardView card={m.ask} channel={channel} onDiscuss={onDiscuss} /></div>;
  }
  if (m.card === "board" && m.board) return <BoardCard m={m} />;
  if (m.card) {
    return (
      <Paper data-seq={m.seq} withBorder p="xs" my={4} maw="80%">
        <Text size="sm" c="dimmed">This {CARD_NAME[m.card] ?? m.card} can't be shown here.</Text>
      </Paper>
    );
  }
  const textOf = () => (bodyRef.current?.querySelector(".jam-body") as HTMLElement | null)?.innerText.replace(/\n+$/, "") ?? "";
  // A message the sending session's assistant wrote shows in a lighter shade
  // of the session's color, with a ✻ after its time.
  const byAssistant = m.by === "assistant";
  const edge = m.color && (byAssistant ? `color-mix(in srgb, ${m.color} 45%, transparent)` : m.color);
  const copy = (text: string, as: string) => void copyText(text).then((ok) =>
    notifications.show({ message: ok ? `Copied the message as ${as}` : "Couldn't copy the message", color: ok ? undefined : "red" }));
  return (
    <Paper className="jam-msg" data-seq={m.seq} data-by={m.by || undefined} p="xs" my={4} maw="80%" ml={m.mine ? "auto" : 0}
      bg={m.mine ? "var(--mantine-primary-color-light)" : byAssistant && m.color ? `color-mix(in srgb, ${m.color} 6%, var(--mantine-color-body))` : "var(--mantine-color-default-hover)"}
      c={byAssistant ? "dimmed" : undefined}
      // A session's bubble carries its color (metafore/books/architecture/usage/jam/session-colors.md).
      style={edge ? { borderLeft: `3px solid ${edge}` } : undefined}>
      <Group justify="space-between" gap="xs" wrap="nowrap">
        <Text size="xs" fw={600}>{m.mine ? "you" : m.from}</Text>
        <Group gap={6} wrap="nowrap">
          <Group className="jam-msg-copy" gap={6} wrap="nowrap">
            <UnstyledButton fz="xs" c="dimmed" title="Copy the message as text" onClick={() => copy(textOf(), "text")}>Text</UnstyledButton>
            <UnstyledButton fz="xs" c="dimmed" title="Copy the message as markdown, exactly as sent" onClick={() => copy(m.raw, "markdown")}>Markdown</UnstyledButton>
          </Group>
          <Text size="xs" c="dimmed">{timeOf(m.time)}{byAssistant && <AssistantMark tip={`Sent by ${m.from}'s assistant`} color={m.color} />}</Text>
        </Group>
      </Group>
      {m.reAsk && <Anchor size="xs" component={Link} to={`${APP}c/${encodeURIComponent(channel)}#ask-${m.reAsk.id}`}>re: {m.reAsk.question}</Anchor>}
      <div ref={bodyRef}>{m.body && <MessageBody html={m.body} plain={m.plain} />}</div>
      {m.files && (
        <Group gap="xs" mt={4}>
          {m.files.map((f) => f.image
            ? <Anchor key={f.id} href={blobPath(f.id, f.short_id)} target="_blank" rel="noopener"><FileImage id={f.id} name={f.name} /></Anchor>
            : <Anchor key={f.id} href={blobPath(f.id, f.short_id)} download size="sm">📄 {f.name} <Text span size="xs" c="dimmed">{f.size}</Text></Anchor>)}
        </Group>
      )}
    </Paper>
  );
}

function FileImage({ id, name }: { id: string; name: string }) {
  const src = useBlobUrl(`/app/user/blobs/${id}`);
  return <Image src={src} alt={name} h={120} w="auto" radius="sm" loading="lazy" />;
}
