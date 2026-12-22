---
summary: The Jam VS Code extension's rail (the Conversations view, in every window) and hub window (conversations as editor tabs, the session views following the active tab), and how going to a conversation picks a studio window or the hub.
read_when: "You are using or changing the VS Code rail or hub, or using several Jams — a rail click or double-click, ▣, the needs-you badge, Jam: Open Hub, the Jam Hub launcher, conversation tabs, the hub's views, the pending handoff from another window — or a click went to the wrong window."
owns: "the VS Code rail (jam.rail) and its clicks, ▣ and badge; session tabs in the hub; the hub windows (Jam Hub (<host>).code-workspace), Jam: Open Hub, the Jam Hub launcher and the …/hub and …/go links; several Jams (each window's Jam, Switch Jam, Add a Jam, notifications from every Jam); going to a conversation and hub/pending-<host>.json; conversation tabs in the hub and the hub's views"
prereqs: the extension's VS Code page, for installing it, studio windows, and the panes' shared rules
tier: leaf
updated: 2026-12-17
---

# The Jam rail and hub in VS Code

The rail shows every conversation in every window; the hub is the one window where conversations open as tabs.
A rail click opens the conversation's hub tab; a double-click opens the session's studio window or brings it to the front.

## The rail

The **Conversations** view, first in the Jam container in **every** window, shows the rail's sections (`RailSections`, from `GET /app/user/api/rail`; [rail-api](rail-api.md)):
**`Me`**, **Work**, **Agents**, and, when the Jam has any, **History (before the upgrade)**, collapsed under its heading.
At the top of the view, the scope picker limits **`Me`**, **Work**, and **Agents** to the person's scope ([app-scope](app-scope.md#the-picker)).
At the top of the view, **New message** picks whom to write to and opens a small composer; once sent, the new conversation opens in its hub tab. **New session** (when you may start one) starts it and opens its conversation in the hub.

* **`Me`** rows show the label, the session's card state (for an agent `dm`) or the conversation kind, a dot when the row `needsYou`, and its unread count.
  The **All**/**Unread** toggle filters them client-side; **Unread** keeps the rows with unread messages or needing you.
* **Work** rows show the key and title and, under them, the worker's label and state; Work comes by key.
* **Agents** items are the sessions' [status cards](session-card.md).
* **Drag** a `Me` row or an Agents card onto another to put it in that one's place, or move it with its grip's arrow keys ([rail-api](rail-api.md#how-the-clients-show-it)).
  The rail shows the new order at once and saves it with `PUT /app/user/api/rail/order` (the webview bridge forwards `PUT`); a refusal shows a notification, and the next fetch brings back the saved order.
* **Click** a `Me` or History row: its conversation's tab in the hub, even when its session's studio window is open (in a studio window, its own session's row opens its own tab). From another window, this goes through the hub's pending request (see [the hub](#the-hub)).
  A Work row opens its log's tab.
  A card, or a Work row's worker, opens the session's **session tab** in the hub ([Session tabs](#session-tabs)); from another window, through the hub's pending request.
* **Double-click** a `Me` row or a card whose session you may SSH into (`session` and `ssh`): its studio window opens, or comes to the front (see [Opening a session](vscode.md#opening-a-session)). Any other row or card does the same as a click.
* **▣** marks a `Me` row or a card whose session's studio window is open (its connected mark is fresh). It refreshes on live changes and every 30 s.
* **The badge** on the Jam icon counts the `Me` rows with `needsYou`. It's refreshed at once on start-up, sign-in and sign-out, and after a 3 s debounce on live changes.
  `Jam: Open Session…` lists the `Me` rows of an agent `dm` or a work log with a live session, needing you first. A `dm`'s pick shows its agent's project, from the row's card.
* **Signed out:** "Sign in to Jam to see your conversations." with Sign in.

## The hub

The hub is a window with no studio connected: `Jam: Open Hub`, or a `vscode://aethons.jam/hub` link (`vscodium://…` in VSCodium), opens it, or brings it to the front.
Each Jam has its own hub: the workspace `Jam Hub (<host>).code-workspace` (no folders) in the extension's global storage.

* **Conversations are editor tabs:** one per conversation, titled with its label. Keep several open, split them, close them; they come back after a reload. VS Code revives a background tab only when it is first shown, so a conversation opened again before then briefly has two tabs; showing the restored one closes it and reveals the other (as with board tabs).
* **The views** (Thinking, Status, Artifacts, Previews) show the session of the session tab or conversation tab you last made active; a chat or room tab, or none yet, shows "Open a session to see its …" instead.
* **Previews** open in the browser: the hub has no studio connection to forward through.
* **Going to a conversation** (a notification, a `…/go/<chn>` link) works the same in every window: its session's studio window if one is open (its connected mark is fresh), otherwise its tab in the hub. A rail click skips the window: always the tab.
  From another window, the extension writes `hub/pending-<host>.json` (the channel and the time) in global storage and opens that Jam's hub; the hub opens the tab when it starts or next gains focus, and deletes the file. A request older than 60 s is dropped.

## Session tabs

A **session tab** is the web app's session view (`SessionPage`: the header, the activity, and the DM composer) in a webview in the hub,
without its pane: the hub's views take its place.
It follows the conversation tab's rules ([Panes](vscode.md#panes)): the webview asks the extension for everything and never holds the token, the Jam URL, or a cookie, and links follow the same rules.

* **One per session**, titled with the session's label, and restored after a reload (the same two-tab rule as conversation tabs).
* **Opening it:** `GET /app/user/api/sessions/<id>/activity` decides whether the tab opens:
  a `404` there (the person may not open the session) gives "That session has ended, or you can't see it."
  `GET /app/user/api/sessions/<id>` fills the header while the session runs;
  its `404` after the session ends only drops the header and its actions, and the tab stays
  ([session-view](session-view.md#header)).
* **The composer** posts to the activity's `sendTo` (`session:<id>`), as in the web app;
  once the session ends, `sendTo` is empty and the composer is gone.
* **Notifications:** while a session tab is the active tab and the window is focused,
  the extension reports the person's DM with the session as the open conversation (`POST /app/user/push/focus`), as a conversation tab does, so that DM doesn't notify.
  The DM is the one the composer's `sendTo` posts into: the activity response gains `dmChannel`, that DM's channel id, or empty when there is none yet.
  Not the header's `channel`, which for a ticket session is its work log.
  An ended session's tab reports nothing.
* **The rail** highlights the session's **Agents** card while its tab is active (`RailSections`'s `activeSession`), as it highlights a row for a conversation tab.
* **Pending requests** from another window carry the session id instead of a channel: `hub/pending-<host>.json` gets a `session` field.
* **Ended sessions** keep their tab, with the activity and without the header's actions, as in the web app.

## The launcher

`jam vscode install` adds a **Jam Hub (\<host>)** launcher with the J logo (`Jam Hub (<host>) VSCodium` or `… Insiders` for those editors, picked from `--code`);
it opens `<scheme>://aethons.jam/hub?jam=<Jam URL>`, which starts the editor and opens or focuses the hub. A rerun replaces it; `--no-launcher` skips it.

* **macOS:** `~/Applications/Jam Hub (<host>).app`, a tiny unsigned app that runs `open` on the link. Drag it to the Dock to keep it there.
* **Linux:** `~/.local/share/applications/jam-hub-<host>.desktop` (icon in `~/.local/share/icons/hicolor/512x512/apps/jam-hub.png`), shown in the app menu; it runs `xdg-open` on the link.
* **Elsewhere:** no launcher; the install prints the link to open instead.
* A launcher opens its own Jam's hub. One for a Jam that isn't in `jam.url`/`jam.urls` opens nothing; it warns, with _Add it_.
* A launcher that can't be written (for example, with no writable home) is a warning; the extension is installed regardless.

## Several Jams

`jam.url` is the default Jam; `jam.urls` lists more (`Jam: Add a Jam…` adds one and signs in to it). Each Jam has its own sign-in, hub, and launcher.

* **Each window shows one Jam:** a hub its own; a studio window the Jam it was opened from (kept across reloads); any other window the one picked with `Jam: Switch Jam…` (the ⇄ button on the rail, shown only with several Jams, which also names the window's Jam; the window reloads onto it), else `jam.url`. The rail, badge, Sign In/Out and the views all follow it. A Jam later removed from the list falls back to `jam.url`; a hub for a removed Jam shows the sign-in copy.
* **File names** use the Jam's host with `:` and other unsafe characters as `-` (for example, `h-8443` for `https://h:8443`).
* **Notifications come from every Jam you're signed in to**, each event once across windows (one lock per Jam). Open goes to that Jam's conversation: its studio window if open (focused without a new sign-in), else its tab in that Jam's hub. OS notification links for a non-default Jam carry `&jam=<url>`.
* **Links:** `…/go/<chn>?jam=<url>` and `…/hub?jam=<url>` name the Jam; one for a Jam not in the list warns and opens nothing.
