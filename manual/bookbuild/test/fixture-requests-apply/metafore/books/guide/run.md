---
title: Run the tool
---
# Run the tool

Run :mf-change[the old check]{req=COV-2000 id=1} before you start.

:::mf-change{req=COV-2000 id=2}
Install the tool:mf-insert{req=COV-2002 id=1},
then   run it twice.
:::

Keep   these bytes,   and this line's trailing spaces.  
::mf-insert{req=COV-2000 id=3}

* First
* Second

  :::mf-delete{req=COV-2000 id=4}
  Remove this paragraph.
  :::

> Quoted.
>
> :::mf-change{req=COV-2003 id=1}
> Old quote.
> :::

Words:mf-insert{req=COV-2000 id=5} end, and :mf-change[a fix]{req=fixes id=1} here.

```md
:mf-change[code is never an anchor]{req=COV-2000 id=9}
```

The :mf-change[stale part]{req=COV-2004 id=1} last.
