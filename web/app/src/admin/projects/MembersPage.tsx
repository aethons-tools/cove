import { Anchor, Card, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import { Link } from "react-router";
import type { ProjectDetail } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { nodeHref } from "../paths";
import { ConfirmAction } from "../ui/ConfirmAction";
import { DataTable } from "../ui/DataTable";
import { EditForm } from "../ui/EditForm";
import { TypeAhead } from "../ui/TypeAhead";
import { ProjectGate } from "./ProjectPage";
import { useProjectWrite } from "./useProject";

const enc = encodeURIComponent;

// MembersPage is a project's Members: who agents there can address.
export function MembersPage() {
  return <ProjectGate body={(d) => <Members key={d.name} d={d} />} />;
}

function Members({ d }: { d: ProjectDetail }) {
  const p = d.name;
  const write = useProjectWrite(p);
  const editable = useConfigEditable();
  const [user, setUser] = useState("");
  return (
    <Stack>
      <div>
        <Title order={2}>Members</Title>
        <Text size="sm" c="dimmed">the users agents in {p} can address</Text>
      </div>
      <DataTable rows={d.members} rowKey={(m) => m.userId} empty="No members." columns={[
        { key: "u", label: "User", render: (m) => <Anchor component={Link} to={nodeHref(`config/projects/${enc(p)}/members/${enc(m.userId)}`)} fw={600} ff="monospace">{m.name}</Anchor> },
        { key: "h", label: "Handle", render: (m) => <Text size="sm" ff="monospace">{m.handle ? `@${m.handle}` : "—"}</Text> },
        { key: "x", label: "", render: (m) => editable && <ConfirmAction label="Remove" confirm={`Remove ${m.name} from ${p}?`}
          onConfirm={() => write.mutateAsync({ path: `members/${enc(m.userId)}`, del: true })} /> },
      ]} />
      {editable && <details>
        <summary style={{ cursor: "pointer" }}>Add member</summary>
        <Card withBorder mt="xs">
          <EditForm submit="Add member" resetOnSuccess={() => setUser("")}
            onSubmit={() => write.mutateAsync({ path: "members", body: { user } })}>
            <TypeAhead label="User" description="a user's name" kind="users" required value={user} onChange={setUser} />
          </EditForm>
        </Card>
      </details>}
    </Stack>
  );
}
