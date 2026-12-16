---
summary: "The session assistant's links duty—how Jam marks up references in a session's outbound posts as links: what it scans, what the model returns, the four checks, the `links` message part, the link map (tickets, pull requests, code, book pages, sessions), which commit a code link points at, and the code (`internal/jam/links`, `jam.OutboundLinks`)."
read_when: A reference in a session's message was or wasn't linked, a link went to the wrong place or commit, or you are changing the links duty or the link map.
owns: the links duty, the link map and its sources, the commit choice for code links, and the `links` message part. Does NOT own the other duties or the assistant's context—see session-assistant.md.
prereqs: session-assistant.md for the assistant; projects.md for `repos:` and `docs-site:`
tier: leaf
updated: 2026-12-11
---
# Session assistant links

With the links duty on,
Jam marks up the references in the session's markdown posts:
a `send` body, an `ask` question, a `report` summary, and the text posted at turn end.
It skips plain-text posts, fenced code blocks, existing links, and URLs.
Inline code spans are linked whole: ``[`path`](url)``.

The model never writes the message.
Jam sends it the text and the kinds in the link map,
and it answers with a list of references:
each one's start and end as UTF-8 byte offsets into the text, its kind, and its key,
such as `COV-485` or `internal/jam/wakeon.go:88`.
For each reference, Jam does the following:

1. Checks that the text between the offsets is the key, as written,
outside fenced code and existing links, not part of a longer word,
and in a code span only as the span's whole content.
2. Builds the URL from the link map.
3. Checks that the target exists, with the credential the link map names.
4. Wraps the text in a markdown link.

A reference that fails any step stays plain text,
and of two that overlap, the first stays.
The posted words never change: Jam only adds link syntax.
The posted body is the linked text;
its `links` part (`application/vnd.jam.links+json`,
`{"links": [{"start": 41, "end": 48, "kind": "ticket", "key": "COV-485", "url": "https://…"}]}`, offsets into the agent's original text,
for a report into its summary)
records what Jam added.
An ask whose links would make its question too long goes out as asked.

The duty's timeout ([assistant-specs](assistant-specs.md), `timeouts.links`) bounds the model's call and the checks together.
A failure, or running past it, sends the message unchanged
([failing open](session-assistant.md#failing-open));
the turn-end duplicate check compares the text without its links.

`internal/jam/links` holds the link map, the model's instruction and input, the reading of its answer, and the checks;
`jam.OutboundLinks` (`internal/jam/links_duty.go`) calls the assistant from the squawk path,
and `jam serve` turns it on.

## The link map

Links go only to targets the project already has:
its tracker, its `repos:`, its book site, and its own sessions.
So a reference can't probe a repo or service the project wasn't given.
The tracker is the project's [Requisitioner](requisitioner.md) connection;
the repos are the project's `repos:` list
([projects](projects.md)),
each with the GitHub connection whose credential Jam checks it with.
A connection that isn't live gives nothing.

| Kind | Written as | Links to | Checked with |
| --- | --- | --- | --- |
| `ticket` | `COV-485` (Linear); `group/project#12` (GitLab); in a GitHub-tracked project, `#12` too ([](session-assistant-links.md)) | the issue in the project's tracker | the tracker's connection (cached for 10 minutes) |
| `pr` | `owner/name#813` for a repo in `repos:`, or a bare `#813` ([](session-assistant-links.md)) | the pull request | the repo's connection |
| `code` | `path`, `path:line`, `path:start-end`, any of them with `@<commit or branch>` | the file in the first repo, at the commit the message refers to ([The commit a code link points at](#the-commit-a-code-link-points-at)) | the repo's connection |
| `page` | a book page's path, such as `usage/jam/wake-on.md` or, on an Antora site, `usage/jam/wake-on.adoc` | the page on the project's book site, `docs-site:` ([projects](projects.md)), in the book whose index has the path, at the book's first version that isn't a prerelease; a path in two books stays plain text ([](session-assistant-links.md)) | the site's index (cached for 10 minutes) |
| `session` | a session's label, such as `j.editor` | its [session view](session-view.md), `/app/user/s/<id>` | Jam's own records: the project's sessions that haven't ended, one per label |

A book site's index is the `catalog.json` that a book build writes at the site's root:
each page's source path, its book and version, and whether the version is a prerelease.
A source path is relative to its book's folder, such as `usage/jam/wake-on.md`.
Jam strips `.md` or `.adoc` from the key and from each source path, and compares what is left,
so both find a page that moved to Markdown.
When `catalog.json` answers 404, or its body isn't a catalog
(a host such as Cloudflare Pages can answer a missing file with a page and 200),
the site is an Antora site,
and Jam reads its search index, `search-index.js`, as before:
only `.adoc` keys resolve, and a version is a prerelease when the index says so.
Any other failure, such as a 5xx or a timeout, leaves the reference plain and isn't cached.
The assistant's hint for this kind (`internal/jam/links/links.go`) gives a `.md` path as its example.

A bare `#N` names a number in one GitHub repo:
the tracker's repo in a GitHub-tracked project,
else the first repo in `repos:`.
Jam asks that repo with its connection.
GitHub numbers issues and pull requests together,
so `#N` is a `pr` when GitHub says it's a pull request,
and a `ticket` only when the repo is the tracker's.
Otherwise, it stays plain text.
A Linear issue is never written as `#N`.
Jam caches what GitHub says a number is for 10 minutes.

## The commit a code link points at

A code link points at the commit the message refers to,
so its line numbers stay right after the file changes.
Jam picks the first of these that applies:

1. The commit or branch the reference itself names, `path@<commit or branch>`.
2. A commit hash the same message names (7 to 40 hex digits, not all of them digits).
3. The head commit of a pull request the same message names.
4. The head commit of the session's own open pull request
(:mf-change[[work-units](work-units.md)]{req=COV-766 id=19} records it).
5. The head of the repo's default branch when the message is sent.

A step whose commit isn't in the first repo is skipped, and Jam moves on to the next step.

Jam always writes a commit hash into the URL, never a branch,
so a link doesn't change after it is sent.
