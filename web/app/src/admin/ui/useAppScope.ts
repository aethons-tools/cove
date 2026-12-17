import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import type { ScopeResponse } from "../../api/types";
import { useLiveChanged } from "../../live/useLiveEvents";
import { useScope } from "../../scope/useScope";
import { useAdminBoot } from "../BootContext";

// useAppScope is the admin's own app scope, when they're a member too: the
// Agents list and the Config tree's projects follow it. Undefined (everything
// in scope) for an admin who is no member, and until it loads or when it
// can't.
export function useAppScope(): ScopeResponse | undefined {
  const { member } = useAdminBoot();
  return useScope(member).data;
}

// useAppScopeLive refetches the scope on each `changed` signal, so a change
// made in another client shows here; the admin shell runs it for a member.
export function useAppScopeLive(member: boolean): void {
  const client = useQueryClient();
  const changed = useCallback(() => void client.invalidateQueries({ queryKey: ["scope"] }), [client]);
  useLiveChanged(changed, member);
}
