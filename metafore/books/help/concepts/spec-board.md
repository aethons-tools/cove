---
id: ROOT/concepts/spec-board
conventions: [labels-are-in-sentence-case]
---

# The spec board

The **spec board** is where you and an agent write a change to your product's docs together.
You see each page as your docs site shows it, with the change in place:
changed text in orange, added text in green, and removed text struck through in red.
A page a request adds shows on the board right away, all in green, in its place among your docs' pages.
You select text and type to change it,
and you both edit at once.
Your docs keep each change as a _request_:
a proposal for the docs that your team reviews and agrees to before it's built.

Any Jam installation can use the spec board,
not only Jam's own team.
It comes in Jam's `protophor` plugin,
which gives an agent the skills and the tools it needs to write your docs and the changes you plan to them.

## How an agent gets it

An agent has the spec board when its role's model spec lists the `protophor@aethons-tools` plugin
([](model-spec.md)).
An operator adds it in the model spec's **Plugins**.

## How you open it

You ask an agent for a spec board in a conversation.
The agent starts the spec board in its studio
and posts a link to it in that conversation.
Anyone who can open the agent's previews can open the link.
In Jam, the project's status page also shows the board,
and tells the agent what you point at, so you can talk about it as you go.

## What it works on

The spec board works on docs written in Markdown,
kept in a Git repository that the agent can push to,
in the layout the `protophor` plugin sets out.
Each change is a request on your main branch.
When you're happy with one, tell the agent,
and it opens the request for review.

## What else it does

The `protophor` plugin does more than edit your docs:

* It builds your docs site, for you to publish,
  with a version for what's released, what's built, and what's planned,
  and a second copy for your customers without your team-only notes.
* It checks each request before review:
  broken links, style, and changes that clash with another request.
* When an agent names one of your pages in a conversation,
  the name links to the page on your docs site.
