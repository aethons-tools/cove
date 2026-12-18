import { Anchor, Text, type TextProps } from "@mantine/core";
import type { RailResponse } from "../api/types";
import { openScopePicker } from "./scope";

// allOutOfScope reports whether rail has Me, Work, or Agents rows but the
// scope hides them all (shown is scoped(rail, scope)): the rail says
// NothingInScope instead. The History, which the scope doesn't filter,
// doesn't count.
export function allOutOfScope(rail: RailResponse, shown: RailResponse): boolean {
  const rows = (r: RailResponse) => r.me.length + r.work.length + r.agents.length;
  return rows(rail) > 0 && rows(shown) === 0;
}

// NothingInScope is what the Jam app's and VS Code's rails show when the
// scope hides every row, and the Me section when it hides Me's, with a link
// that opens the scope picker. props place it (default m="md").
export function NothingInScope(props: TextProps) {
  return (
    <Text c="dimmed" size="sm" m="md" {...props}>
      Nothing in your scope. <Anchor component="button" size="sm" onClick={openScopePicker}>Choose projects</Anchor>
    </Text>
  );
}
