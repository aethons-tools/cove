---
conventions: []
---
# The command-line tools

Jam is one service and a few programs around it.
You use the Jam app in a browser for most of your work.
You use the command-line tools to run Jam, to run the hosts its studios live on, and to reach a studio from your own machine.

| Program | What it's for |
| --- | --- |
| [`jam`](jam/index.md) | Runs the Jam service, and is the command line that operators and members use against a Jam. |
| [`jam-colima`](jam-colima/index.md) | Runs a Studio Manager: the program on each host that holds studios. |
| [`jam-hub`](jam-hub/index.md) | Receives GitHub and Linear webhooks for a Jam that those services can't reach. |

Each program's section starts with its command syntax.

The one-command installer and `jam update` install `jam` and `jam-colima` together.
