# Containers

:::mf-change{req=A id=1}
Changed text.

* a list
* in it
:::

::::mf-delete{req=A id=2}
:::note[A *label* :mf-insert{req=B id=1}]{.warn #x}
Inner note.
:::
After the note.
::::

  :::mf-change{req=A id=3}   
  Indented content
    keeps its extra indent.
  :::   

- An item

  :::mf-change{req=A id=4}
  In an item.
  :::
- Another item
  :::mf-delete{req=A id=5}
  Interrupts.

> :::mf-change{req=A id=6}
> Quoted.
>
> More.
> :::

> :::mf-delete{req=A id=7}
> Unclosed in a quote.
Lazy?

:::mf-change{req=A id=8}

:::

:::mf-change{req=A id=9}
```
:::
```
:::

:::mf-change{req="A B" id='1 0' title="a &amp; b"}
Quoted attributes.
:::

:::mf-change{req=A id=10} trailing text
Not a directive.
:::

:::mf-change[label
continues]{req=A id=11}
Not a directive either.
:::

:::mf-delete{req=A id=12}
Unclosed at the end.

