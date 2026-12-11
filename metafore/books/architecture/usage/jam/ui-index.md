---
summary: Section index for the Jam app's browser UI docs — the `/app` login and routes, old links, the admin console's pages, editing from the UI, attention badges and the Tracking page.
read_when: You are using, exposing or changing the Jam app in a browser (`/app`) and need to know which UI doc to open.
owns: the map of the UI docs
prereqs: INDEX.md for the rest of the jam operator docs
tier: section
updated: 2026-11-13
---
# The Jam app (UI)—section index

The Jam app is one browser UI under `/app`: the Inbox for members and the admin console for operators. Start at [ui.md](ui.md) for the routes and the login, then open the doc for your task. The Inbox itself is in [comms-index](comms-index.md).

| Doc | Read when |
| --- | --- |
| [ui.md](ui.md) | You want to use or expose Jam in a browser (`/app`)—who reaches `/app/user` vs `/app/admin` or why you got a 403; configure browser login (redirect URI, scopes, cookies); read the title bar; install the app; or follow an old `/ui` or `/me` link. To change something, see ui-editing.md. |
| [ui-old-links](ui-old-links.md) | You followed an old admin-console page link and want to know where it goes, or you are upgrading a Jam from the `/ui` and `/me` logins to the one `/app` login. |
| [ui-console.md](ui-console.md) | You want to find your way around the admin console—its tabs, the Config tree and page URLs, what the Dashboard, Agents list or Health show, search, the Channel log, or an agent's session timeline. |
| [ui-editing.md](ui-editing.md) | You want to change something from the Jam admin UI—enroll or revoke an agent, add a grant, raise or tear down an agent, request a personal agent, or (on a branch) create a role or edit a kit/destination/model-spec—or a UI write was refused and you want to know why. |
| [ui-projects.md](ui-projects.md) | You are viewing the project list or editing one project in the admin console (Config › Projects)—its overview, members, agents and roles, rooms and messages, escalation, chat service, context—or a role's page (scope, egress, allocation, standing sessions). |
| [ui-attention.md](ui-attention.md) | You see a red or amber badge in the admin console's title bar, on a Config tree node or a row and want to know what it counts and where to fix it. |
| [ui-pages.md](ui-pages.md) | You are viewing or editing one user, agent, destination or model-spec in the admin UI—a user's logins/OIDC/accounts, an agent's grants and its studio's runtime/session/squawks, client env/connector, who uses it—or wondering why the list pages only create. |
| [ui-kit-pages](ui-kit-pages.md) | You are viewing or changing a kit in the admin console—its versions, a diff between two, pinning, its tracked git source (Sync, Untrack, Track…), the merged chain of a kit built on a parent, pushing a new version, or why Delete is unavailable. |
| [ui-config.md](ui-config.md) | You are using the admin console's Tracking page to review or apply the followed config repo, or to confirm its first apply. |
