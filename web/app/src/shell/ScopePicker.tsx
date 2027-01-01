import { Button, Checkbox, Divider, Group, Popover, Stack, Text } from "@mantine/core";
import { useEffect, useState } from "react";
import { useParams } from "react-router";
import type { ScopeRequest } from "../api/types";
import { useRail } from "../rail/useRail";
import { needsOutside, OPEN_SCOPE_PICKER, scopeLabel } from "../scope/scope";
import { useSaveScope, useScope } from "../scope/useScope";
import "../rail/rail.css";
import { UnfoldedIcon } from "../icons";

// ScopePicker is the scope picker in the Jam app's title bar and at the top
// of VS Code's rail
// (metafore/books/architecture/usage/jam/app-scope.md#the-picker): its label
// is the scope, its list checks Common and each project, and a change saves
// at once. A dot says a row out of scope needs the viewer, on the label and
// on its project's row. It reads the open conversation's rail (the Rail's
// own query), so it adds no request.
export function ScopePicker() {
  const { channel } = useParams();
  const { data: scope } = useScope();
  const { data: rail } = useRail(channel);
  const save = useSaveScope();
  const [opened, setOpened] = useState(false);
  useEffect(() => {
    const open = () => setOpened(true);
    window.addEventListener(OPEN_SCOPE_PICKER, open);
    return () => window.removeEventListener(OPEN_SCOPE_PICKER, open);
  }, []);
  if (!scope) return null;
  const needs = needsOutside(rail, scope);
  const set = (s: ScopeRequest) => save.mutate(s);
  const show = (project: string, on: boolean) => set({
    common: scope.common,
    hidden: on ? scope.hidden.filter((h) => h !== project) : [...scope.hidden, project],
  });
  const entry = (label: string, checked: boolean, onChange: (on: boolean) => void, dot: boolean) => (
    <Group key={label} gap="xs" justify="space-between" wrap="nowrap">
      <Checkbox size="sm" label={label} checked={checked} onChange={(e) => onChange(e.currentTarget.checked)} />
      {dot && <Needs />}
    </Group>
  );
  return (
    <Popover opened={opened} onChange={setOpened} position="bottom-start" width={240} shadow="md">
      <Popover.Target>
        <Button variant="default" size="xs" onClick={() => setOpened((o) => !o)} rightSection={<UnfoldedIcon />} aria-haspopup="dialog" aria-expanded={opened}>
          <Text span size="sm" truncate maw={220}>{scopeLabel(scope)}</Text>
          {needs.size > 0 && <span className="rail-needs" style={{ marginLeft: 6 }} role="img" title="Something outside your scope needs you" aria-label="Something outside your scope needs you">●</span>}
        </Button>
      </Popover.Target>
      <Popover.Dropdown>
        <Stack gap={8} role="group" aria-label="Scope">
          <Text size="xs" c="dimmed">Show</Text>
          {entry("Common", scope.common, (on) => set({ common: on, hidden: scope.hidden }), needs.has(""))}
          {scope.projects.length > 0 && <Divider />}
          {scope.projects.map((p) => entry(p, !scope.hidden.includes(p), (on) => show(p, on), needs.has(p)))}
          <Divider />
          <Button variant="subtle" size="compact-sm" onClick={() => set({ common: true, hidden: [] })}>Show all</Button>
        </Stack>
      </Popover.Dropdown>
    </Popover>
  );
}

const Needs = () => <span className="rail-needs" role="img" title="Needs you" aria-label="Needs you">●</span>;
