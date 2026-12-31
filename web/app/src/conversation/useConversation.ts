import { infiniteQueryOptions, useInfiniteQuery, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { Conversation, MessageRow } from "../api/types";
import { sameId } from "../paths";

// conversationQuery pages a conversation newest-first: page 0 is the newest
// (before=0), and each next page is older.
const conversationQuery = (id: string) => infiniteQueryOptions<Conversation, ApiError>({
  queryKey: ["conversation", id],
  initialPageParam: 0,
  queryFn: ({ pageParam }) => apiGet<Conversation>(`conversations/${encodeURIComponent(id)}${pageParam ? `?before=${pageParam as number}` : ""}`),
  getNextPageParam: (last) => (last.earlier && last.messages.length > 0 ? last.messages[0]!.seq : undefined),
});

// useConversation is conversationQuery, polled. A refetch (a `changed`
// event or the poll) refetches every loaded page in order, so loaded
// history stays.
export const useConversation = (id: string) => useInfiniteQuery({ ...conversationQuery(id), refetchInterval: POLL_MS });

// ConversationHead is what names a conversation: its channel's id, its
// short id, and its label.
export interface ConversationHead { id: string; short?: string; label: string }

// headKey is the key of useConversationHead's query, outside the
// conversation's own: a live change doesn't refetch it.
export const headKey = (id: string) => ["conversation-head", id];

// useConversationHead is the head of the conversation with channel id
// (full or short; none read for undefined), read once: a stage tab's title,
// and the full id of a route's short id. It reads the conversation's own
// query, so a tab's header and its conversation share one request.
export function useConversationHead(id: string | undefined) {
  const client = useQueryClient();
  return useQuery<ConversationHead, ApiError>({
    queryKey: headKey(id ?? ""),
    queryFn: async () => {
      const c = (await client.fetchInfiniteQuery({ ...conversationQuery(id!), staleTime: POLL_MS })).pages[0]!;
      return { id: c.channelId, short: c.short_channelId, label: c.label };
    },
    enabled: !!id,
    staleTime: Infinity,
  });
}

// invalidateConversation refetches the conversation with channel id (short
// its short id), whichever of the two its route named it by.
export const invalidateConversation = (client: QueryClient, id: string, short?: string) =>
  client.invalidateQueries({ queryKey: ["conversation"], predicate: (q) => sameId(q.queryKey[1], id, short) });

// messagesOf is every loaded message, oldest first, each seq once.
export function messagesOf(pages: Conversation[]): MessageRow[] {
  const seen = new Set<number>();
  const out: MessageRow[] = [];
  for (const p of [...pages].reverse()) {
    for (const m of p.messages) {
      if (!seen.has(m.seq)) { seen.add(m.seq); out.push(m); }
    }
  }
  return out;
}
