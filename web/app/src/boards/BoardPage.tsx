import { Anchor, Badge, Group, Loader, Text } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense } from "react";
import { Link, useParams } from "react-router";
import { apiGet, type ApiError } from "../api/client";
import type { BoardInfo } from "../api/types";
// Set in the main chunk, so it is in place before the editor chunk (and
// Excalidraw's font faces) load.
import "./assetPath";
import { conversationPath } from "../paths";

// BoardEditor is its own chunk (Excalidraw), loaded when a board opens.
const BoardEditor = lazy(() => import("./BoardEditor"));

// BoardPage is /app/user/boards/:id: the board under a bar back to its
// conversation; a board the viewer may not read never loads the editor.
export function BoardPage() {
  const { id = "" } = useParams();
  return <Board id={id} height="calc(100dvh - var(--app-shell-header-height) - 2 * var(--app-shell-padding))" />;
}

// Board is the whiteboard id under its bar, height high: the page's, or a
// conversation tab's in place of its messages (the stage page, The address).
export function Board({ id, height }: { id: string; height: string }) {
  const q = useQuery<BoardInfo, ApiError>({ queryKey: ["board", id], queryFn: () => apiGet<BoardInfo>(`boards/${encodeURIComponent(id)}`) });
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return <Text m="md">{q.error?.status === 404 ? "This whiteboard isn't available to you." : q.error?.message}</Text>;
  const b = q.data;
  return (
    <div style={{ display: "flex", flexDirection: "column", height }}>
      <Group gap="sm" px="sm" py={6} style={{ borderBottom: "1px solid var(--mantine-color-default-border)" }}>
        <Anchor component={Link} to={conversationPath(b.channel, b.short_channel)} size="sm">← Back to chat</Anchor>
        <Text fw={700} size="sm">{b.title}</Text>
        {b.readOnly && <Badge size="xs" variant="light">view only</Badge>}
      </Group>
      <div style={{ flex: 1, minHeight: 0, position: "relative" }}>
        <Suspense fallback={<Loader m="md" size="sm" />}><BoardEditor key={b.id} id={b.id} readOnly={b.readOnly} /></Suspense>
      </div>
    </div>
  );
}
