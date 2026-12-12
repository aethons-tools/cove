---
summary: "Section index for the architecture decision records (ADRs): one page per decision, with its context, its options, the decision, and what would reopen it."
read_when: You are about to reopen a design choice, or you want to know why Jam doesn't do something that seems obvious.
owns: the map of the decision records
prereqs: none
tier: section
updated: 2026-12-11
---
# Decision records

Each architecture decision record (ADR) states one decision,
the evidence behind it,
and the condition that would reopen it.
When a decision changes,
a new record replaces the old one and links back to it.

| Record | Status | Read when |
| --- | --- | --- |
| [](0001-strands-harness.md) | Deferred | You are considering an agent harness other than Claude Code (Strands Agents, the Agent SDK), Jam-held session state, or running a role on the subscription pool outside Claude Code. |
| [](0002-signal-hub.md) | Proposed | You are about to move the signal hub off Google Cloud Pub/Sub, replace `gocloud.dev/pubsub`, put content in a signal, or bring back a separate in-process notifier. |
| [](0003-markdown-books.md) | Accepted | You are about to bring back AsciiDoc or Antora, move the books to a site framework, add a Markdown extension to the books, retire the spec board's AsciiDoc support, or move another book to Markdown. |
