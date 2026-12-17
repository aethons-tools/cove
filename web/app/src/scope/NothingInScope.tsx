import { Anchor, Text } from "@mantine/core";
import type { RailResponse } from "../api/types";
import { openScopePicker } from "./scope";

// allOutOfScope reports whether rail has rows but the scope hides them all
// (shown is scoped(rail, scope)): the rail says NothingInScope instead.
export function allOutOfScope(shown: RailResponse): boolean {
  return shown.me.length + shown.work.length + shown.agents.length + shown.history.length === 0;
}

// NothingInScope is what the Jam app's and VS Code's rails show when the
// scope hides every row, with a link that opens the scope picker.
export function NothingInScope() {
  return (
    <Text c="dimmed" size="sm" m="md">
      Nothing in your scope. <Anchor component="button" size="sm" onClick={openScopePicker}>Choose projects</Anchor>
    </Text>
  );
}
