import { notifications } from "@mantine/notifications";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiGet, apiPut, POLL_MS, type ApiError } from "../api/client";
import type { ScopeRequest, ScopeResponse } from "../api/types";

// useScope is the viewer's scope (GET api/scope). A `changed` event
// refetches it (useLiveEvents), so a change on another device shows here.
// enabled false skips it, for an admin who is no member.
export const useScope = (enabled = true) => useQuery<ScopeResponse, ApiError>({
  queryKey: ["scope"],
  queryFn: () => apiGet<ScopeResponse>("scope"),
  refetchInterval: POLL_MS,
  enabled,
});

// SAVE_SCOPE keys useSaveScope's mutation, so a view can tell a scope that
// is still being saved (useIsMutating) from a saved one.
export const SAVE_SCOPE = ["save-scope"];

// useSaveScope saves a new scope at once (PUT api/scope). The picker and the
// rail take it before the save settles; a refused save goes back to the
// saved scope and says so.
export function useSaveScope() {
  const client = useQueryClient();
  return useMutation<void, ApiError, ScopeRequest, { before?: ScopeResponse }>({
    mutationKey: SAVE_SCOPE,
    mutationFn: (s) => apiPut("scope", s),
    onMutate: async (s) => {
      await client.cancelQueries({ queryKey: ["scope"] });
      const before = client.getQueryData<ScopeResponse>(["scope"]);
      client.setQueryData<ScopeResponse>(["scope"], (old) => (old ? { ...old, ...s } : old));
      return { before };
    },
    onError: (e, _s, ctx) => {
      if (ctx?.before) client.setQueryData(["scope"], ctx.before);
      notifications.show({ color: "red", message: `Couldn't save your scope: ${e.message}` });
    },
    onSettled: () => client.invalidateQueries({ queryKey: ["scope"] }),
  });
}
