---
summary: "The signal format — the JSON record every signal on the hub carries (its envelope and one block per source: `github`, `linear`, `gitlab`, `intercom`, `studio`, `board`, `unit`, `books`), the Pub/Sub attributes, and how a webhook is reduced to a signal. The `jam-hub` receiver is in jam-hub/receiver.adoc."
read_when: You are publishing or consuming a signal, writing an alarm's `on` filter and need what a signal names, or changing how a GitHub, Linear or GitLab webhook becomes a signal. For the `jam-hub` receiver, read jam-hub/receiver.adoc.
owns: the signal record (envelope, per-source blocks, limits, version), the Pub/Sub message attributes, and the webhook-to-signal reduction. Does NOT own the `jam-hub` receiver (jam-hub/receiver.adoc), what consumers do with a signal or the serve config (signal-hub.md), or the Google Cloud setup (jam-hub/gcp.adoc).
prereqs: signal-hub.md for the bus and its consumers
tier: leaf
updated: 2026-12-22
normative: true
---

# Signal format

A signal is one JSON object,
the body of one Pub/Sub message (or one in-memory message).
It names what changed and carries no content:
no message text, no comment or review body, no issue title.
Package `internal/signal` holds the format and the bus
(`signal.Hub`, [the bus](signal-hub.md#the-bus));
`jam serve` opens the bus,
and Jam's own components publish and consume signals on it
([what publishes](signal-hub.md#what-publishes-a-signal),
[what consumes](signal-hub.md#what-consumes-a-signal)).
The receiver, `jam-hub` ([the receiver](../jam-hub/receiver.md)), publishes the webhooks it takes.

## The envelope

```json
{
  "v": 1,
  "id": "github:3f1c…",
  "at": "2026-12-03T20:59:04Z",
  "source": "github",
  "connection": "gh-acme",
  "github": { "repo": "aethons-tools/cove", "event": "pull_request_review", "action": "submitted", "number": 812, "ref": "manual/goal-signal-hub", "sha": "9c0e…" }
}
```

* `v` MUST be `1`.
  A consumer MUST drop, with one warning per serve, a signal whose `v` it doesn't know.
* `id` MUST be unique per change:
  the webhook's delivery id (`X-GitHub-Delivery`, `Linear-Delivery`, GitLab's `Idempotency-Key` or else `X-Gitlab-Event-UUID`),
  or, for Jam's own signals, the squawk id, the session id and a sequence, or the board id and a sequence, or a books import's project id and commit.
  Consumers MAY use it to drop a duplicate.
* `at` is when the source says the change happened, in UTC.
* `source` is one of `github`, `linear`, `gitlab`, `intercom`, `studio`, `board`, `unit`, `books`,
  and exactly the block of that name MUST be present.
* `connection` is the connection the webhook was verified under
  (`github`, `linear` and `gitlab` only).
* `origin` names the Jam that published the signal
  (`runtime.signal-hub.subscription`'s last segment, or `local` with no hub),
  and is left out of a signal the receiver publishes;
  a webhook that arrives on Jam's own route carries that Jam's `origin`.
  A Jam MUST drop a signal whose `origin` is its own when it reads it from Pub/Sub:
  it already delivered it in-process.
* A signal MUST be at most 4 KiB.
  A list that would exceed it is cut, and the block gets `"truncated": true`.

## The blocks

| Block | Fields |
| - | - |
| `github` | `repo` (`owner/name`), `event` (the `X-GitHub-Event` header), `action` (when the event has one), `number` (the issue or pull request, when one is named), `numbers` (`check_suite`, `check_run`, `status`: the open pull requests it covers), `ref` (the branch or tag, without `refs/heads/`), `sha`, `state` or `conclusion` (when the event has one) |
| `linear` | `team` (the key), `issue` (the key, such as `COV-470`), `type` (`Issue`, `Comment`, `IssueLabel`), `action` (`create`, `update`, `remove`), `state` (the issue's state name, when it has one) |
| `gitlab` | `project` (the full path, lowercased), `issue` (the ticket key, `acme/ops/board#12`), `number` (the issue's `iid`), and, in the `github` block's shape, `event` (`issues`, `issue_comment`, `merge_request`, or `pipeline`), `action` (`opened`, `edited`, `closed`, `reopened`, `labeled`, `unlabeled`; a comment's `created` or `edited`; a merge request's `opened`, `updated`, `approved`, `unapproved`, `merged`, `closed`, or `reopened`), `state` (`open` or `closed`, issues only); a merge request's and a pipeline's `mr` (the merge request's key, `acme/ops/app!7`; a pipeline's only when it ran for one), and a pipeline's `sha`, `ref`, and `status` (GitLab's pipeline status, which the `github` block has no field for) |
| `intercom` | `channel`, `message` (the squawk id), `kind` (the channel's kind), `sessions` (the sessions among the message's audience), `unit` (a work log's unit, when it is one) |
| `studio` | `session`, `project`, `role`, `phase`, `activity`, `unit` (when the session has one), `changed` (what changed: some of `phase`, `activity`, `mission`, `focus`, `asks`, `alarms`, `previews`, `kept`) |
| `board` | `board`, `channel` (when the board is posted in one) |
| `books` | `project` (the project's id), `commit` (the commit the import that changed its books came from, `book_import`; for a `map_edit`, the commit the map was last imported from; none for a request's change) |

The `unit` block is `unit` (the unit's `wrk_` id), `projects` (its project, or each project a reference unit blocks), `key` (its issue's key, when it has one), and `kind` and `seq` (the last event appended; [work-unit-stream](work-unit-stream.md#the-store)).
Its `id` is the unit id and that `seq`.

A field that doesn't apply is left out, never `null`.

## Pub/Sub attributes

Each message also carries the attributes `source`, `v`,
and the subject a consumer filters on first:
`repo` (`github`), `team` (`linear`), `issue`, else `mr`, else `project` (`gitlab`), `channel` (`intercom`), `session` (`studio`), `board` (`board`), `unit` (`unit`), `project` (`books`).
The body is the source of truth;
the attributes only let a subscription filter, later, without parsing it.

## From a webhook to a signal

The receiver, and Jam's own `POST /hooks/tracker/<connection>` route,
run the same code (`internal/signal/webhook`):

1. Check the body's size (at most 5 MiB) and the signature:
   HMAC-SHA256 under the source's secret, in constant time,
   against `X-Hub-Signature-256` (GitHub) or `Linear-Signature` (Linear).
   GitLab signs nothing: its `X-Gitlab-Token` header MUST equal the secret, compared in constant time.
2. Reduce the payload to its block ([The blocks](#the-blocks)), and drop the rest.
3. Publish one signal.
   An event that names nothing a block can hold
   (GitHub's `ping`, for example) publishes nothing and is still answered `200`.
   From GitLab, an `Issue Hook`, a `Note Hook` on an issue (a confidential one too), a `Merge Request Hook`, and a `Pipeline Hook` publish;
   a note on a merge request, commit or snippet, and every other hook, publish nothing.
   A merge request's or a pipeline's signal has no `issue` and no `number`,
   so a `gitlab:<project>#<iid>` alarm entry matches issues only.
   GitLab's merge request actions map as `open` to `opened`, `update` to `updated`, `approval` and `approved` to `approved`,
   `unapproval` and `unapproved` to `unapproved`, `merge` to `merged`, `close` to `closed`, and `reopen` to `reopened`.
   GitLab reports a label change as one update, so it is `labeled` when any label was added, else `unlabeled`:
   a label swapped for another is only `labeled`, where GitHub sends both.

Neither ever logs a secret or a payload.
