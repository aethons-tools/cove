---
summary: The fixture's plan, with the design's example.
---
# Plan

:::mf-del{req=COV-1000}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :mf-ins[by way of the :mf-del[token]{req=COV-1004}:mf-ins[session token]{req=COV-1004} broker,]{req=COV-1001} through the broker.
:::
:::mf-ins{req=COV-1000}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :mf-del[from several]{req=COV-1002}:mf-ins[from two]{req=COV-1002} different strategies.
:::
:::mf-ins{req=COV-1000}
* Check the API status history for the past 90 days.
:::
:::mf-del{req=COV-1000}
* A per-role check of the tooling gap.
:::

The runs report to the :mf-del[weekly   review]{req=fixes}:mf-ins[weekly reviews]{req=fixes},
and the
plan ends there.
