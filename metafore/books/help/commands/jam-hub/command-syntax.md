---
conventions: []
---

# `jam-hub` command syntax

```text
jam-hub
jam-hub version
```

`jam-hub` takes no flags.
Its settings come from its environment, which Cloud Run sets.
Started with no argument, it serves webhooks until Cloud Run stops it.
`jam-hub version` prints the version, and so does `jam-hub --version`.
With any other argument, `jam-hub` prints its usage line and exits with status 2.
