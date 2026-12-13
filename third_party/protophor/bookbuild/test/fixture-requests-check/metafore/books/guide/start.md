---
summary: The fixture's start page, with an anchor for each finding.
---
# Start

:::mf-change{req=COV-1 id=1}
Install the tool.

::mf-insert{req=COV-1 id=2}
:::

:::mf-delete{req=COV-1 id=3}
Old advice, with :mf-change[a word]{req=COV-2 id=1} that COV-2 changes.
:::

Run it :mf-insert{req=COV-1 id=3} twice.

Then :mf-change[stop it]{req=COV-9 id=1}.

Ask :mf-insert{req=COV-1 id=9} for help.

:::mf-change{req=COV-3 id=1}
Read the notes.
:::

::mf-note{req=COV-1 id=4}

```markdown
:mf-insert{req=COV-8 id=1} is in code, so it isn't an anchor.
```
