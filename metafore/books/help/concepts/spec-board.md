---
id: ROOT/concepts/spec-board
conventions: [labels-are-in-sentence-case]
---
# The spec board

:::mf-change{req=COV-674 id=1}
The **spec board** is where you and an agent write a change to your product's docs together.
You both type in the same page at once,
see the page as your docs site shows it,
and leave comments for each other.
When the change is ready,
you propose it,
and the agent opens it for review.

Any Jam installation can use the spec board,
not only Jam's own team.
It comes with Jam as a skill:
instructions and a tool that an agent uses when its task calls for them.

## How an agent gets it

Every studio built on Jam's own image has the spec board
([](kit.md)).
A kit that starts from another image doesn't have it.

## How you open it

You ask an agent for a spec board in a conversation.
The agent starts the spec board in its studio
and posts a link to it in that conversation.
Anyone who can open the agent's previews can open the link.

## What it works on

The spec board works on docs written in Markdown, or in AsciiDoc and built with Antora,
kept in a Git repository that the agent can push to.
Each change is a branch,
and proposing it opens a pull request.

## Docs in Markdown

For docs in Markdown, Jam does more than edit them:

* It builds your docs site, for you to publish,
with a version for what's released, what's built, and what's planned,
and a second copy for your customers without your team-only notes.
* It checks each change before you propose it:
broken links and unmarked changes to the plan.
* When an agent names one of your pages in a conversation,
the name links to the page on your docs site.

New ways of working on the docs, such as editing a page where it shows, come to docs in Markdown only.

:::
