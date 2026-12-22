---
id: ROOT/start/signing-in
conventions: [labels-are-in-sentence-case]
---

# Signing in and finding your way

The Jam app is one web app with two areas.
You sign in once,
and Jam decides which areas you may use.

## Signing in

Open your Jam's address in a browser.
If you are not signed in,
Jam sends you to your company's sign-in page (single sign-on, OIDC).
After you sign in,
Jam sends you back to the app.

Jam then looks at who you are:

* If you are a member of at least one [project](../concepts/project.md),
  you are a **member**:
  you may use the Inbox.
* If your sign-in gives you operator rights,
  you are an **admin**:
  you may use the admin console.
* You can be both.

A member lands on the Inbox,
and an admin who is not a member lands on the admin console.
If you are neither,
Jam shows a **Not authorized** page instead.

The **Not authorized** page says why.
It also shows when your sign-in has partly expired,
for example when an admin who is also a member opens the console
after their operator rights lapsed.
Click **Sign in again** to start a new sign-in.

### Signing in on the Jam's own machine

A browser on the machine that runs Jam
(or one that reaches it through an SSH tunnel)
is always an admin.
It needs no sign-in for the admin console;
the account menu then reads **Local admin**.
The Inbox still needs you to sign in,
because it must know which person you are:
it shows **Sign in to use the Inbox**.
If you sign in there,
you keep your own name and are an admin too.

## The two areas

The Inbox
: At `/app/user`.
Your channels, messages and asks, across all your projects
([Reading and replying](../inbox/channels.md)).

The admin console
: At `/app/admin`.
Where admins configure the Jam and watch its agents
([The dashboard, search and health](../configuration/dashboard.md)).

Every page has its own address,
so you can bookmark it or send a link to it.

## The title bar

Every page starts with the same title bar.

![The title bar in the admin console](../images/title-bar-admin.png)

From left to right it shows:

* The Jam's name, such as **Acme Jam**.
* The scope picker,
  which shows what the app shows you, such as **All projects** or **Common, cove**
  ([Choosing which projects you see](#choosing-which-projects-you-see)).
* The tabs you may use:
  **Inbox**, **Status**, and **Books** if you are a member,
  and **Dashboard**, **Config**, **Agents** and **Health** if you are an admin.
  The tab you are on is highlighted.
  **Status** shows a project's tickets by status, on a map of the project:
  the first project in your scope that you're a member of,
  or your first project when none in your scope is yours. **Books** shows the books of that same project ([Books](../concepts/books.md)).
  An admin's tabs can carry a red or amber count of things that need attention
  ([Attention badges](../configuration/dashboard.md#attention-badges)).
* In the admin console, the search box
  ([Search](../configuration/dashboard.md#search)).
* The theme button.
  Each click moves to the next theme:
  light, then your device's setting, then dark.
* The **?** button, which opens this manual in a new browser tab,
  at its start page.
  It shows only when your Jam includes the manual.
* Your account menu, behind the round button with your initial.
  It shows your name and whether you are a member, an admin, or both.
  In the Inbox it also holds this device's **Notifications**, **Sounds…** and **Connected apps…**
  ([Your account, app tokens and notifications](../inbox/account.md)).
  **Sign out** is there too,
  except for a local admin who did not sign in.

On a narrow screen,
the **Config** pages put their tree behind the ☰ button.

## Choosing which projects you see

The scope picker, next to the Jam's name, chooses which projects the app shows you.
Click it to open its list:
**Common**, then each project you can see.
Check what you want to see, and clear what you don't.
**Show all** checks them all.

![The scope picker, open, with Common and cove checked](../images/scope-picker.png)

**Common** is everything that isn't in a project:
your DMs and group DMs,
rooms that belong to no project,
and sessions that run in no project.

Your scope limits these parts of the app:

* In the Inbox, the rail's **`Me`**, **Work**, and **Agents** sections
  ([The rail](../inbox/channels.md#the-rail)).
* The **Status** tab, which opens the first project in your scope that you're a member of.
  When you clear the project of the status page you have open,
  the page moves to that project too,
  unless no project in your scope is yours:
  then the page stays.
* In the admin console, the **Agents** list and the **Projects** in the **Config** tree
  ([The Config tree](../configuration/dashboard.md#the-config-tree)).

Search, the dashboard, and **Health** always cover the whole Jam,
and so does a link to a conversation or a page:
a link to the status page of a project outside your scope still opens it.

**Tracking**, users, kits, destinations, credentials, and model specs belong to no project,
so the **Config** tree always shows them.

Your scope doesn't hide what needs you.
A conversation outside it still plays its sound,
still sends its notification,
and still counts in the app's badge.
While something outside your scope needs you,
the picker shows an orange dot,
and so does the project's row in its list.

Your scope starts with everything checked.
A project that's added later starts checked, too.
Your scope is saved for you,
so the Jam app and VS Code show the same scope,
on any device.

Try the [scope picker prototype](../attachments/scope-picker-prototype.html).

## Installing the app

You can install the Jam app like a native app,
so it opens in its own window.
Use your browser's own command:
**Install** in Chrome and Edge,
**Add to Dock** in Safari on macOS,
or **Add to Home Screen** on a phone.
The app has no install button of its own.

The installed app is named after your Jam.
It is always online and always current:
it keeps nothing for offline use.
Installing works only when the Jam is served over HTTPS
(or on `localhost`).
On iPhone and iPad,
only the installed app can show notifications and a badge.

## Opening Jam from VS Code

The Jam extension for VS Code (and VSCodium)
puts your conversations in the editor
and opens a session's studio over SSH in one click.

1. Install it with `jam vscode install`.
   Your Jam serves the extension that matches it.
2. Run the **Jam: Sign In** command in VS Code.
   Your browser opens a page that asks **Connect VS Code on …?**.
   It names the person you act as.
   Click **Allow**.
   VS Code then has an app token for you,
   which you can revoke later under **Connected apps…**.
3. The **Conversations** view in the Jam side bar
   lists your conversations in three sections.
   **`Me`** has the conversations you take part in,
   with a dot on the ones that need you;
   **All** and **Unread** at its top choose which show.
   **Work** has the units of work an agent is working on now.
   **Agents** has the status cards of the sessions you can watch.
   Click a conversation to open it as a tab in the **Jam hub**,
   a VS Code window just for conversations.
   Click an agent's card, or a work row's agent, to open that agent's conversation.
   Double-click a conversation or a card of a session to open its studio window.
   Drag conversations and cards to put them in the order you want;
   Jam saves your order for you.

To open a session's studio from the web app instead,
use **Open in VS Code** in the session's header
([Watching a session](../inbox/session.md)).

:::internal
## Notes for the team

* Routes and the login: `metafore/books/architecture/usage/jam/ui.md` (the `/app` gate, its cookies, loopback trust, the 403 page, old `/ui` and `/me` redirects).
  The gate is `internal/jam/appui/gate.go`; the title bar is `internal/jam/appui/titlebar.go` and `web/app/src/shell/TitleBar.tsx`.
* Admin means the login's access token carries `operator-auth.oidc.require-scope`.
  With `require-scope` empty, every signed-in user is an admin.
  Off loopback, browser login needs `operator-auth.oidc.browser-client-id` and TLS.
* `/` and `/app/` send a member to `/app/user/` and an admin who is not one to `/app/admin/` (`landing` in `internal/jam/appui/mux.go`).
* The consent page is `internal/jam/apptoken/consent.html`.
  App tokens: `metafore/books/architecture/usage/jam/app-tokens.md`.
  The extension: `metafore/books/architecture/usage/jam/vscode.md` and `vscode-hub.md`.
* The customer manual is served at `/app/manual/` to anyone signed in, and the title bar's **?** button links to it when `uiassets.ManualBuilt()` is true (`Titlebar.Manual`).
:::
