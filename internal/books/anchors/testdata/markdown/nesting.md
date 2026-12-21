::::mf-change{req=A id=1}
Outer.

:::mf-change{req=B id=1}
Inner :mf-insert{req=C id=1}.
:::

::::

:::mf-change{req=A id=2}
:::mf-change{req=A id=3}
Closes the outer one.
:::
:::

> - > :::mf-change{req=A id=4}
>   > deep
>   > :::

1. one
2. :::mf-change{req=A id=5}
   two
   :::
