# The metafore status view: implementation plan

> **For agentic workers:** each task is one Linear ticket, dispatched to a ticket session that opens one pull request. Use superpowers:executing-plans for your task only. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a page in the Jam app that shows a project's tickets by status as markers on an isometric map of the project's metaphor, with status lists, ticket cards, drill-in, and the standing agents' chats.

**Architecture:** Jam's server joins three sources per project: the tracker's tickets (a new `ListBoard` on each tracker client), the map (`map.json`), and the requests' states (`requests.json`). The book build publishes both files on the team book site. Pure Go functions classify each ticket into one of five statuses and place it on a district. The React app draws the map in SVG, as the mockup does.

**Tech Stack:** Go (the `jam` server, tracker clients), React 19 with Mantine 9, TanStack Query and Vitest (`web/app/`), Node (`manual/bookbuild/`).

**Spec:** `docs/superpowers/specs/2026-12-11-metafore-status-view-design.md`. The mockup is `docs/superpowers/specs/assets/2026-12-11-metafore-status-view-mockup.html`; the client ports its drawing code.

## Global Constraints

- The five statuses, in precedence order: `done`, `blocked`, `progress`, `ready`, `plan`. A ticket takes the first that fits (spec §2).
- Done means done in the last 48 hours; older done tickets aren't shown. Canceled tickets aren't shown.
- A ticket is placed by its `page:` labels only, never by its title. One with no match goes to the lot with id `_unplaced`, which is always drawn, named *Not on any page*.
- Every text that comes from the tracker is shown escaped (React's default; no `dangerouslySetInnerHTML`).
- The view offers no action on a blocker.
- `map.json` and `requests.json` are published on the team site only, never on the customer site. Jam reads them through Cloudflare Access with a service token *(user, 2026-12-11)*: the project's `team-site` names the site's URL and a connection of kind `cloudflare-access`, whose credential holds `<client id>:<client secret>`. Jam sends them as the `CF-Access-Client-Id` and `CF-Access-Client-Secret` headers, and only to that URL's host.
- Operator step, outside these tickets: create the Access service token and add it to the team site's Access policy as a Service Auth rule. Then supply it to Jam as a credential (`credentials.yml`), demand it in the serve config's `credentials:`, create the connection (`connections/<name>.yml`, kind `cloudflare-access`), and set the project's `team-site`.
- Page labels keep the tickets' form: `arch/<path>` for the architecture book, `<module>/<path>` (such as `ROOT/concepts/intercom`) for the help book.

## Review Focus

1. **A project with no `map.json`** (404 from the team site, or no `team-site`): the view still shows every ticket, all on the `_unplaced` lot, and says the project has no map. Test in Task 5.
2. **A blocker the token can't read** (another team, or a deleted issue): the ticket still shows as blocked, and its blocker shows its identifier with the state `unknown`. Test in Tasks 3 and 4.
3. **The team site, its token, or the tracker fails:** a 401 or 403, or an HTML login page instead of JSON, counts as a failure, not as a missing map, and the API answers 502 with which source failed, and the page shows the error instead of an empty map. Test in Tasks 5 and 6.
4. **A district with dozens of markers:** markers wrap to rows within the district's top face and never draw outside it. Test in Task 6.
5. **A ticket whose request directory exists but whose request is `ready`:** the request doesn't block the ticket. Test in Task 1.

---

## Shared interfaces

The JSON files that the book build publishes (Task 2) and Jam reads (Task 5):

```json
// map.json: metafore/map.yml as JSON, validated
{"title":"Jam",
 "districts":[{"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,
               "outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]}],
 "links":[["linear","dispatch"]]}
// requests.json: Check's state for each open request, keyed by request id
// Each entry is analyze()'s state from manual/bookbuild/requests/model.js, unchanged:
// stale entries are {slot, anchored, actual} or {page, anchored, actual}; errors is a count.
{"requests":{"COV-586":{"ready":false,"conflicts":[],"stale":[{"slot":"2","anchored":"sha256:…","actual":"sha256:…"}],
                         "blockedBy":["COV-555"],"unanchored":[],"notAfter":[],"errors":0}}}
```

---

### Task 1: The board types, the classifier, and the placement

**Files:**
- Create: `internal/tracker/board.go`, `internal/metafore/status/status.go`, `internal/metafore/status/status_test.go`
- Modify: `internal/jam/userui/apitypes.go` (add the API types), `web/app/src/api/types.ts` (regenerated with `go generate ./internal/jam/userui/`)
- Create: `metafore/books/architecture/usage/jam/status-view.md` (the page: these interfaces and the JSON files above; don't add it to `INDEX.md` or `nav.md`, which Task 7 does)

**Interfaces:**
- Produces, in `internal/tracker`:
  - `type BoardRole string` with the constants `RoleReady`, `RoleInProgress`, `RoleInReview`, `RoleNeedsInput`, `RoleBlocked`, `RoleDone`, `RoleCanceled`, `RoleUnmapped`.
  - `type BoardBlocker struct { Identifier, Title, URL, State, Team string; Satisfied bool }`, with JSON tags in lower camel case, where `State` is the tracker's state name, or `"unknown"` when unreadable, and `Team` is the blocker's tracker team or repository (`""` when unreadable).
  - `type BoardIssue struct { Identifier, Title, URL, State string; Role BoardRole; Team string; Labels []string; Updated, DoneAt time.Time; Blockers []BoardBlocker }`.
  - `type BoardLister interface { ListBoard(ctx context.Context, doneSince time.Time) ([]BoardIssue, error) }`. It returns the open tickets, plus the tickets done since `doneSince`, and never canceled ones.
- Produces, in `internal/metafore/status`:
  - `type Status string` with the constants `Done`, `Blocked`, `Progress`, `Ready`, `Plan` (values `done`, `blocked`, `progress`, `ready`, `plan`).
  - `type Request struct { Ready bool; Conflicts, BlockedBy, Unanchored, NotAfter []string; Stale []Stale; Errors int }` and `type Stale struct { Slot, Page, Anchored, Actual string }`, with the JSON tags shown in Shared interfaces.
  - `type Map struct` and `type District struct` mirror `map.json`.
  - `func Classify(i tracker.BoardIssue, req *Request) Status`, where `req` is nil when the ticket has no request directory.
  - `func Place(m Map, i tracker.BoardIssue) string` returns a district id or `"_unplaced"`.
  - `func PlaceBlocker(m Map, ownTeam string, b tracker.BoardBlocker) string`, where `ownTeam` is the project's tracker team key or repository (the requisitioner config's `Team`, `Repo`, or `Project`), returns the district whose `teams` names `b.Team`, or `""` when `b.Team` is `ownTeam` or no district names it (then the blocker isn't drawn on its own).
  - `func WaitsOn(i tracker.BoardIssue, req *Request) []string` returns readable reasons, such as `COV-601 (In Review)`, `an answer from its owner`, or `request: conflict`.
- Produces, in `userui`'s `apitypes.go`, types that mirror the package types with their own JSON tags, so `tygo` needs no extra mapping: `StatusView{Project string; DocsSite string /* the project's docs-site, for Books */; Map *StatusMap; MapMissing bool; Tickets []StatusTicket; Outside []StatusBlocker; Fetched time.Time}`, `StatusMap` and `StatusDistrict` (as `map.json`), `StatusTicket{Identifier, Title, URL, State string; Status string; District string; Pages []StatusPage; Labels []string; WaitsOn []string; Blockers []StatusBlocker}`, `StatusPage{Label, Title, URL string}` (the URL is `""` when the team site's `catalog.json` doesn't list the page), and `StatusBlocker{Identifier, Title, URL, State, Team string; Satisfied bool; District string}`. `Outside` lists each blocker that `PlaceBlocker` puts on a district, once.

- [ ] **Step 1: Write the failing tests** in `status_test.go`:
  - `TestClassifyPrecedence`: a `RoleDone` issue → `Done`; a `RoleInProgress` issue with one blocker where `Satisfied:false` → `Blocked`; `RoleReady` with all blockers satisfied → `Ready`; `RoleInReview` → `Progress`; `RoleUnmapped` → `Plan`; `RoleUnmapped` with an unsatisfied blocker → `Blocked`.
  - `TestClassifyStates`: `RoleNeedsInput` → `Blocked`, and `RoleBlocked` → `Blocked`.
  - `TestClassifyRequest`: `RoleReady` with `&Request{Ready:false, Conflicts:[]string{"COV-1"}}` → `Blocked`; with `&Request{Ready:true}` → `Ready` (Review Focus 5); with `nil` → `Ready`.
  - `TestPlace`: with districts `a` (`pages: ["arch/usage/jam/session-*"]`) and `b` (`pages: ["arch/book-build"]`), and `p` (`outside`, `teams: ["AET"]`), labels `["bug","page:arch/book-build","page:arch/usage/jam/session-card"]` → `b`, because the first matching label wins; `Team:"AET"` with no labels → `p`; no `page:` label → `_unplaced`.
  - `TestPlaceBlocker`: with `p` (`teams: ["AET"]`), a blocker with `Team:"AET"` → `p`; one with the project's own team → `""`; one with `Team:""` → `""`.
  - `TestWaitsOn`: an unsatisfied blocker `COV-601` in state `In Review` gives `COV-601 (In Review)`; `RoleNeedsInput` gives `an answer from its owner`; a request with `stale` gives `request: stale`.
- [ ] **Step 2:** Run `go test ./internal/metafore/status/`. Expected: it fails to compile.
- [ ] **Step 3:** Implement the types and the three functions. `Place` matches globs with `path.Match`; a ticket from another team is placed by `teams` before its labels are tried.
- [ ] **Step 4:** Run `go test ./internal/metafore/status/` and `go generate ./internal/jam/userui/`, then `cd web/app && npm run check`. Expected: PASS, and `types.ts` gains `StatusView` and `StatusTicket`.
- [ ] **Step 5:** Commit.

### Task 2: The map file and the two JSON files in the book build

Blocked by COV-602, which wires the request commands into the site build.

**Files:**
- Create: `manual/bookbuild/metafore/map.js`, `manual/bookbuild/test/map.test.js`, `metafore/map.yml` (Jam's map, below), `metafore/books/architecture/metafore-map.md` (the page: the format of `map.yml` and the two checks)
- Modify: `manual/bookbuild/site.js` (write `map.json` and `requests.json` next to `catalog.json`, only when `build === 'team'`; add `label` to each catalog page, on both builds), `manual/bookbuild/requests/check.js` (the two map findings)

**Interfaces:**
- Consumes: `model(root)` from `manual/bookbuild/requests/model.js`, whose states give `requests.json`.
- Produces: `readMap(root) -> {map, problems}` in `map.js`; the files `map.json` and `requests.json` at the team site's root, in the shapes that Shared interfaces gives; and a `label` on each page in `catalog.json` (`site.js`), the page's label in the tickets' form: `arch/<path without .md>` for the architecture book, and the front matter `id` (such as `ROOT/concepts/spec-board`) for the help book.

- [ ] **Step 1: Write the failing tests** in `map.test.js`:
  - `readMap` on a fixture `map.yml` returns the districts with defaults (`height: 1`, `outside: false`, `teams: []`, `pages: []`).
  - A duplicate district id, or a link that names an unknown district, is a problem at level `error`.
  - A district whose `pages` match no page in the books, and a page that no district covers, are problems at level `info`, with the codes `map-empty-district` and `map-uncovered-page`.
  - The team site build writes `map.json` and `requests.json`, and the customer site build writes neither.
  - With no `metafore/map.yml`, the build writes no `map.json` and reports no problem.
  - `catalog.json`'s entry for `architecture/usage/jam/projects.md` has `label: "arch/usage/jam/projects"`, and the help page with front matter `id: ROOT/concepts/spec-board` has that `label`.
- [ ] **Step 2:** Run `cd manual && node --test bookbuild/test/map.test.js`. Expected: FAIL.
- [ ] **Step 3:** Implement `readMap`, the two findings in `check.js`, and the two writes.
- [ ] **Step 4:** Write `metafore/map.yml` with the mockup's districts (`D` in the mockup), with their `pages` changed to globs in the page-label form, and the mockup's `EDGES` as `links`. Give `process` the setting `teams: [AET]`.
- [ ] **Step 5:** Run `cd manual && npm test`, then build the site (`just manual-site`). Expected: PASS, and the site holds `map.json` and `requests.json`.
- [ ] **Step 6:** Commit.

### Task 3: Linear's `ListBoard`

**Files:**
- Create: `internal/dispatch/linear/board.go`, `internal/dispatch/linear/board_test.go`

**Interfaces:**
- Consumes: `tracker.BoardLister`, `tracker.BoardIssue`, and `tracker.BoardBlocker` (Task 1).
- Produces: `func (c *Client) ListBoard(ctx context.Context, doneSince time.Time) ([]tracker.BoardIssue, error)`.

- [ ] **Step 1: Write the failing tests** against an `httptest` server, in the style of `linear_test.go`:
  - It sends one paged query for the team: `filter:{team:{key:{eq:$key}}, or:[{completedAt:{null:true}, canceledAt:{null:true}}, {completedAt:{gte:$since}}]}`, with `state{name type}`, `labels`, `team{key}`, `updatedAt`, `completedAt`, and `inverseRelations{nodes{type issue{id} relatedIssue{id}}}`. It keeps only relations of type `blocks`, takes the end that isn't the issue itself (as `ListReady` does), and resolves each blocker by id in one query, `issues(filter:{id:{in:$ids}}){nodes{id identifier title url team{key} state{name type}}}`, as `doneBlockers` resolves state by id, so the view agrees with dispatch. The relation's ends carry only ids.
  - It maps the role from `c`'s configured states by name. A state whose type is `completed` maps to `RoleDone`, and one whose type is `canceled` is dropped. Any other state maps to `RoleUnmapped`.
  - A blocker is satisfied only when its state type is `completed`, so a canceled blocker isn't satisfied.
  - Only `blocks` relations become blockers: a `related` or `duplicate` relation doesn't. Each blocker's `Team` is its team key.
  - A blocker id that the by-id lookup leaves out (the token can't read it) gives a blocker with state `unknown` that isn't satisfied (Review Focus 2).
  - The by-id lookup asks for the ids in chunks of 50 with `first: 50`; a test with 120 distinct blockers resolves them all.
  - It follows `pageInfo.endCursor` until `hasNextPage` is false.
- [ ] **Step 2:** Run `go test ./internal/dispatch/linear/ -run Board`. Expected: FAIL.
- [ ] **Step 3:** Implement `ListBoard`.
- [ ] **Step 4:** Run `go test ./internal/dispatch/linear/`. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 4: GitHub's and GitLab's `ListBoard`

**Files:**
- Create: `internal/dispatch/githubissues/board.go` and `board_test.go`; `internal/dispatch/gitlabissues/board.go` and `board_test.go`

**Interfaces:**
- Consumes: Task 1's types, plus each package's existing `parseBlockers` and the issue fetch behind `closedBlockers`.
- Produces: `ListBoard` on both clients, with the same signature as in Task 3.

- [ ] **Step 1: Write the failing tests:**
  - GitHub makes two lists: every open issue (`state=open`, no `since`), and closed issues (`state=closed&sort=updated&since=<doneSince>`), keeping those whose `closed_at` is at or after `doneSince`. An open issue last updated before `doneSince` is still listed (test it). A closed issue maps to `RoleDone` unless its `state_reason` is `not_planned`, which is dropped. An open issue maps by its labels against the configured states, or to `RoleUnmapped`. A pull request in the list is dropped.
  - GitLab lists open issues, and closed issues with `updated_after=<doneSince>`, keeping those whose `closed_at` is at or after `doneSince`. It maps any closed issue to `RoleDone`, and open issues by label, as GitHub does.
  - On both trackers, `Blocked by #N` blockers are read with `parseBlockers`. A closed blocker is satisfied, and a 404 gives state `unknown`, not satisfied.
  - On both trackers, `Labels` keeps every label, so that `page:` labels reach `Place`.
- [ ] **Step 2:** Run `go test ./internal/dispatch/githubissues/ ./internal/dispatch/gitlabissues/ -run Board`. Expected: FAIL.
- [ ] **Step 3:** Implement both.
- [ ] **Step 4:** Run the two packages' tests. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 5: The status API

**Files:**
- Create: `internal/jam/userui/status.go`, `internal/jam/userui/status_test.go`, `internal/metafore/site/site.go` and `site_test.go` (fetch and cache `map.json`, `requests.json`, and `catalog.json`)
- Modify: `internal/jam/userui/userui.go` (one `Deps` field), `internal/jam/userui/api.go` (one line calling `h.statusRoutes(mux)`)

**Interfaces:**
- Consumes: `tracker.BoardLister`, `status.Classify`, `status.Place`, `status.WaitsOn`, and `StatusView` (Task 1).
- Produces:
  - In `Deps`: `Status StatusSource`, where `type StatusSource interface { Board(ctx context.Context, projectID string) (tracker.BoardLister, site.Site, string /*ownTeam*/, error) }`. It returns `ErrNoBoard` for a project with no requisitioner (the handler answers 404), and an error naming the connection when the team site's credential isn't demanded, can't be resolved, or has no `:`. The route takes the project's name, and the handler resolves it to the id, as `apiWork` resolves a unit's project.
  - In `internal/metafore/site`: `type Site struct { URL, Connection string; Header http.Header }` (the Access headers), `func (f *Fetcher) Map(ctx, s Site) (*status.Map, error)` `func (f *Fetcher) Requests(ctx, s Site) (map[string]status.Request, error)`, and `func (f *Fetcher) Pages(ctx, s Site) (map[string]PageRef, error)`, which reads the team site's `catalog.json` into page `label` → `{Title, URL}` for the Next version, the URL being the site's URL joined with the entry's site-relative `url`, as `links` joins them (`internal/jam/links/resolve.go`); extend `links`' catalog reader rather than writing a second one, if its shape allows. A 404 gives `nil, nil`. Each answer, a failure included, is cached for 60 s, so `changed` events don't fetch the team site again.
  - The route `GET /app/user/api/projects/{project}/status`, which answers `StatusView`.

- [ ] **Step 1: Write the failing tests:**
  - A member of the project gets 200, with each ticket classified, placed, and given its `WaitsOn`, and `Pages` taken from its `page:` labels, each with the title and URL from the team site's `catalog.json`. A non-member gets 404, and an unknown project gets 404.
  - The fetcher sends `Site.Header` on its requests and on no redirect to another host. A 200 whose content type isn't JSON is an error (the Access login page).
  - With no map (404 from the site, or an empty site URL), `MapMissing` is true and every ticket is on `_unplaced` (Review Focus 1).
  - When the tracker fails, the answer is 502 with the body `{"error":"tracker: …"}`, and when the site fails with a non-404 error, the answer is 502 with `{"error":"team site: …"}`. A 401, a 403, or a 200 that isn't JSON (the Access login page) says `team site: Cloudflare Access refused connection <name>'s token`. A credential error from `Board` answers 502 with `{"error":"team site: connection <name>: …"}`. A test checks that `Site.Header`'s values never appear in a log line (Review Focus 3).
  - A ticket done before the 48-hour window isn't in the answer.
- [ ] **Step 2:** Run `go test ./internal/jam/userui/ -run Status ./internal/metafore/site/`. Expected: FAIL.
- [ ] **Step 3:** Implement the fetcher and the handler. Check membership as `apiWork` does.
- [ ] **Step 4:** Run the same tests. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 5b: The project's `team-site` and the `cloudflare-access` connection

**Files:**
- Modify: `internal/jam/identity.go` (`Project.TeamSite`), `internal/jam/registry.go` (the connection kind), `config_files.go` (`ProjectFile`, and the connection-kind check as `repos` has it), `config_plan.go` (the plan), `registry_state.go` (`prepareRemoveConnection` returns `ErrConnectionInUse` for a connection that a `team-site` names, as for repos) and `storetest/registry.go`, `config_export.go` (export), `rooms.go` and `rooms_admin.go` (exclude `cloudflare-access` from room services), and their tests
- Modify: `metafore/books/architecture/usage/jam/projects.md`, `metafore/books/help/configuration/projects.md` (the field), and `usage/jam/config-git.md` (the connection kinds)

**Interfaces:**
- Produces: `type TeamSite struct { URL string; Connection ident.ID }`, with the JSON tags `url` and `connection`, both required, and `Project.TeamSite *TeamSite` (`team-site` in `project.yml`); the connection kind `cloudflare-access`.

- [ ] **Step 1: Write the failing tests:** a `project.yml` with `team-site: {url: https://…, connection: <name>}` parses, exports, and reads back the same; the plan rejects a connection that isn't of kind `cloudflare-access`, a URL that isn't `https://`, and deleting a connection that a `team-site` names; `cloudflare-access` isn't offered as a room service.
- [ ] **Step 2:** Run the config package tests. Expected: FAIL.
- [ ] **Step 3:** Implement, following how `docs-site` and `repos` are read, validated, and exported.
- [ ] **Step 4:** Run `just test`. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 6: The status page in the app

**Files:**
- Create: `web/app/src/status/StatusPage.tsx`, `IsoMap.tsx`, `iso.ts` (the projection and the layout of markers), `StatusLists.tsx`, `TicketCard.tsx`, `DrillWindow.tsx`, `AgentChats.tsx`, and `StatusPage.test.tsx`, `iso.test.ts`; `web/app/src/routes/Status.tsx`
- Don't modify `App.tsx`, `paths.ts`, or `useLiveEvents.ts`; Task 7 does.

**Interfaces:**
- Consumes: `StatusView` and `StatusTicket` from `api/types.ts` (Task 1); `GET /app/user/api/projects/{project}/status` (Task 5); `POST /app/user/api/messages` with `{to: "session:<name>", body}`.
- Produces: `export function Status()` in `routes/Status.tsx`, which reads `:project` from the route; and `statusQueryKey(project) = ["status", project]`.

- [ ] **Step 1: Write the failing tests:**
  - `iso.test.ts`: `markerSlots(district, n)` gives `n` points, all inside the district's top face, for `n` = 1, 12, and 60 (Review Focus 4).
  - `StatusPage.test.tsx`, with MSW serving a `StatusView` fixture:
    - the five meters show their counts, and clicking a meter hides that status's markers;
    - the lists show the tickets in the order done, progress, ready, blocked, plan;
    - a blocked row shows its `WaitsOn`;
    - clicking a marker opens the card, with **Open in Linear** linking to the ticket's URL;
    - clicking a district opens its window, with its tickets and its pages;
    - a 502 from the API shows the error text (Review Focus 3);
    - `MapMissing` shows the note "This project has no map yet" above the map;
    - sending in a chat tab posts `{to:"session:j.editor", body:"<text>\n\nPointing at: <identifier> <url>"}` when a ticket was the last thing clicked;
    - an `Outside` blocker is drawn as a marker on its district, and its card names the tickets it blocks;
    - a title holding `<img src=x onerror=alert(1)>` renders as text;
    - a page links to its `StatusPage.URL`, which the server resolved from the team site's `catalog.json` (the app's CSP allows no fetch from another origin), and a page with no URL shows as plain text; **Books** links to `DocsSite`. The spec board isn't in the Jam app yet, so the book site stands in for it until part A is built.
- [ ] **Step 2:** Run `cd web/app && npx vitest run src/status`. Expected: FAIL.
- [ ] **Step 3:** Implement, porting the mockup's drawing: districts drawn back to front, labels on a layer above the markers, done tickets as small dots, and in-progress pins that pulse. The agent tabs are the standing sessions of the project, from the rail's `Agents` section. Their history is the DM conversation, read as the Inbox reads it.
- [ ] **Step 4:** Run `npm run check`. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 7: Wire it up

Blocked by Tasks 1 to 6 and 5b.

**Files:**
- Modify:
  - `cmd/jam/main.go`: set `userDeps.Status` with an adapter over `trackers.forProject`, which returns the tracker if it implements `tracker.BoardLister`, together with the project's `team-site` as a `site.Site` and its own team key or repository, its credential resolved as `serveTrackerOpener` resolves a tracker's.
  - `web/app/src/App.tsx`: the route `p/:project/status`, and `p/:project` redirecting to it.
  - `web/app/src/paths.ts`: `statusPath(project)`.
  - `web/app/src/live/useLiveEvents.ts`: invalidate `["status", …]` on `changed`.
  - `internal/jam/appui/titlebar.go` and `web/app/src/shell/TitleBar.tsx`: a **Status** tab, shown when the member has a project.
  - `metafore/books/architecture/INDEX.md`, `nav.md`, and `web-app.md`: the two new pages.
  - `metafore/books/architecture/usage/jam/intercom-ui.md`: the URL table row.
- Create: `cmd/jam/status_adapter_test.go`

- [ ] **Step 1: Write the failing test:** the adapter returns `ErrNoBoard` for a project without a requisitioner; the tracker and the team site, with both Access headers, for a project with one; and an error naming the connection for a credential that isn't demanded.
- [ ] **Step 2:** Run `go test ./cmd/jam/ -run StatusAdapter`. Expected: FAIL.
- [ ] **Step 3:** Implement the wiring above.
- [ ] **Step 4:** Run `just test` and `cd web/app && npm run check`. Then, with `just local`, open `/app/user/p/<project>/status` for a project with a Linear requisitioner. Expected: everything passes, and the page shows the project's tickets.
- [ ] **Step 5:** Commit.
