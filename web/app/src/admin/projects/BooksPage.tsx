import { Checkbox, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import type { ProjectDetail } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { EditForm } from "../ui/EditForm";
import { Section } from "../ui/Section";
import { ProjectGate } from "./ProjectPage";
import { useProjectWrite } from "./useProject";

// BooksPage is a project's Books: the roles whose agents may import its
// books into Jam (project.yml's books.importers).
export function BooksPage() {
  return <ProjectGate body={(d) => <Books key={d.name} d={d} />} />;
}

function Books({ d }: { d: ProjectDetail }) {
  return (
    <Stack>
      <div>
        <Title order={2}>Books</Title>
        <Text size="sm" c="dimmed">who may copy {d.name}'s books into Jam</Text>
      </div>
      {/* Keyed by the stored list: a save's answer resets the picks to it. */}
      <Importers key={d.importers.join("\n")} d={d} />
    </Stack>
  );
}

// Importers picks the roles whose agents may import the project's books.
// A save PUTs the whole list; a stored role the project no longer has stays
// listed, so saving can drop it.
function Importers({ d }: { d: ProjectDetail }) {
  const write = useProjectWrite(d.name);
  const editable = useConfigEditable();
  const [picked, setPicked] = useState(d.importers);
  const roles = [...d.roleNames, ...d.importers.filter((r) => !d.roleNames.includes(r))];
  const sub = "the roles whose agents may import the project's books; with none, no agent can";
  if (!editable) {
    return (
      <Section title="Agents that import books" sub={sub}>
        <Text size="sm">{d.importers.length ? d.importers.join(", ") : "None."}</Text>
      </Section>
    );
  }
  return (
    <Section title="Agents that import books" sub={sub}>
      {roles.length === 0 ? <Text size="sm" c="dimmed">The project has no roles.</Text> : (
        <EditForm submit="Save" onSubmit={() => write.mutateAsync({ path: "books", body: { importers: picked }, put: true })}>
          <Checkbox.Group aria-label="Agents that import books" value={picked} onChange={setPicked}>
            <Stack gap={6}>
              {roles.map((r) => <Checkbox key={r} value={r} label={r} />)}
            </Stack>
          </Checkbox.Group>
        </EditForm>
      )}
    </Section>
  );
}
