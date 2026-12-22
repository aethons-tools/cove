---
summary: "A person's scope: the projects and Common that the Jam app shows them. The scope API (`GET`/`PUT /app/user/api/scope`), how it's stored, the `project` on rail rows, and what each client filters on it."
read_when: You are building a client that shows a person's scope, changing the scope picker, or changing what a scope limits.
owns: the scope API, its store, the scope picker, and which parts of the Jam app a scope limits
prereqs: rail-api.md for the rail's sections
tier: leaf
updated: 2026-12-17
---

# The app scope

A person's **scope** is the set of projects, and **Common**, that the Jam app shows them.
**Common** is what belongs to no project: DMs and groups, rooms with no project, and sessions with no project.
The manual's `start/signing-in.md` (**Choosing which projects you see**) is the person's view of it.

## The API

`GET /app/user/api/scope` returns the person's scope:

```json
{"common": true, "hidden": ["website"], "projects": ["cove", "jam", "website"]}
```

`common`
: Whether **Common** is checked.

`hidden`
: The projects the person cleared, by name.
A project is in scope unless it's here,
so a project added later starts in scope.

`projects`
: Every project the person can see, sorted by name: the picker's list.

`PUT /app/user/api/scope` with `{"common": bool, "hidden": [...]}` replaces the scope (`204`).
It keeps only the names of projects the person can see, once each.
It refuses `400` for a body without `common`.

The scope is stored per user in the store's `app_scopes` table (`jam.ScopeStore`),
so every client and device shares it,
and a person with no row has everything in scope.
It's kept when the person is removed, as their [rail order](rail-api.md#the-saved-order) is.
A project rename updates the names in every scope,
and a deleted project's name is dropped from every scope.
A `changed` signal tells the person's other clients to read it again.

## The rail stays whole

A client filters the rail on its rows' `project` ([rail-api](rail-api.md#sections)), without asking the server again.
The rail response stays the whole rail:
`unreadTotal`, the badge, and the chimes ([push](push.md#sounds)) still count rows out of scope,
so the scope never hides what needs a person.

## What a scope limits

| Part | Filters |
| - | - |
| The rail (`web/app/src/rail/RailSections.tsx`) of the Jam app and of VS Code | The `me`, `work`, and `agents` rows out of scope. The `history` rows and the lookup aren't filtered. What the rail shows when the scope hides every row is in [rail-api](rail-api.md#how-the-clients-show-it). |
| The title bar's **Status** tab (`appui.TitlebarFor`) | It opens the first project in scope that the person is a member of. When no project in scope is theirs, it opens their first project. An open Status page (`p/:project/status`) whose project the person takes out of scope goes to that same first project, replacing the page in the history. It goes once the scope is saved: when the save is refused, the scope goes back and the page stays. When no project in scope is theirs, the page stays. |
| The admin **Agents** list | Agents whose role is in a project out of scope, and agents in no project when **Common** is out of scope. When the scope hides every agent, the list says so and points to the Jam app's scope picker. |
| The **Config** tree | The **Projects** group's projects out of scope. **Tracking**, **Users**, **Kits**, **Destinations**, **Credentials**, and **Model Specs** always show. |

Search, the dashboard, **Health**, and direct links to a page or conversation ignore the scope:
a link opens its page even when the page's project is out of scope.
Only a scope change while the Status page is open moves it, as the **Status** row says.

## The picker

`web/app/src/shell/ScopePicker.tsx`, in `TitleBar.tsx` after the Jam's name, shows the scope:
**All projects** when nothing is cleared,
otherwise the checked names, with **Common** first,
or **Nothing** when nothing is checked.
Its list has **Common**, then `projects`, each with a checkbox,
and **Show all**, which clears `hidden` and checks **Common**.
A change saves at once with `PUT`,
and goes back to the saved scope, with a notification, when the save fails.

The picker shows a dot when a rail row out of scope has `needsYou`,
and the row's project gets one in the list.
The VS Code rail shows the same picker at the top of its sections ([vscode-hub](vscode-hub.md#the-rail)).
