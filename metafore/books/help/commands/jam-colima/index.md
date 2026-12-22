---
conventions: []
---

# `jam-colima`

`jam-colima` is the Studio Manager for a host that runs Colima.
It runs on each host that holds studios,
connects to your Jam,
and raises the studios that Jam asks for in the host's Colima virtual machine.

To add a host, an operator first registers a manager on the Jam with `jam manager add`, which prints the manager's token.
Then, on the host, you save the token where the manager's configuration says,
and start `jam-colima run`.

A manager's version must equal its Jam's.
After `jam update` replaces the program, restart `jam-colima run`.

For every command, see [](command-syntax.md).
