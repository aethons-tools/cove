---
summary: Model-spec principal header rules (`principal.headers`) — extra headers the broker sets or list-appends on a principal's requests to its provider destination, after the credential; the `set`/`ensure-list-item` rule kinds, validation, which destination they apply to, and the admin UI line syntax.
read_when: You need a model-spec's principal to send an extra upstream header (e.g. the `oauth-2025-04-20` `anthropic-beta` for a non-pool subscription token), a header-rule write was refused, or a rule is not reaching (or is skipped at) the upstream.
owns: model-spec principal header rules — their schema, validation, broker application and UI syntax
prereqs: model-specs.md for the model-spec entity; header-specs.md for destination identity/apply headers
tier: leaf
updated: 2026-11-01
---

# Model-spec principal header rules

A [model-spec](model-specs.md)'s principal may carry **header rules**: extra
headers the [broker](serve.md#the-broker-model) applies to that principal's
requests. Use them for headers an upstream needs from _this kind of principal_—
for example a subscription token outside the [pool](pool.md) needs Anthropic's
`oauth-2025-04-20` beta on every request.

```yaml
principal:
  credential: solo-sub                  # a subscription token outside the pool
  headers:                              # at most 16 rules, applied in order
    - name: anthropic-beta
      ensure-list-item: oauth-2025-04-20
    - name: X-Team
      set: platform
```

Each rule has a `name` and **exactly one** action:

| Action | Effect on the forwarded request |
| - | - |
| `set: VALUE` | Replaces the header with `VALUE` (any value the cove sent is dropped). |
| `ensure-list-item: ITEM` | Treats the header as a comma-separated list and appends `ITEM` unless it is already there (items compare with surrounding whitespace trimmed); absent header → just `ITEM`. Repeated header lines count as one list and are rewritten as one comma-joined line, every item kept in order. Idempotent. |

## Where rules apply

Rules apply only on the **destination serving the spec's provider API**—the
destination that matched the request. For `type: claude` with
`provider: anthropic` that is any destination whose client environment (what the
[connector](connector.md) hands the cove) sets `ANTHROPIC_BASE_URL`: the legacy
`/anthropic/` route without `env`, or a destination whose `env` sets it,
whatever its name. A more specific sub-route (say `/anthropic/files/`) is its
own destination and gets no rules unless it sets `ANTHROPIC_BASE_URL` itself.
For `provider: vertex` it is any destination whose `env` sets
`ANTHROPIC_VERTEX_BASE_URL` ([](vertex.md)). A spec's rules never reach
another provider's destination. Other destinations a role reaches (git,
Linear, …) never see the rules. `bedrock` specs have no brokered provider
destination, so their rules apply nowhere today.

The broker resolves the actor's model-spec exactly as the connector does (one
spec per actor; a conflict or a missing bound spec applies no rules and logs a
WARN). It resolves it only for a provider-API request, per request from the
store's in-memory cache, so an edit applies to the next request. A spec without
rules forwards exactly as before.

**Order.** On the forwarded request the broker sets the credential, then
applies the rules in order—so a later rule sees what an earlier one (or the
cove) set, and an `ensure-list-item` after a `set` on the same header keeps its
item.

## The `oauth-2025-04-20` beta

The subscription pool's `oauth-2025-04-20` beta needs **no** rule: the broker
adds it for every pool credential, after the rules (see
[the pool's beta](pool.md#the-oauth-20-beta)). A subscription token outside the pool takes
it as an `ensure-list-item` rule on its spec (the legacy-flag scan writes it).

## Validation

At every write (a config plan of `model-specs/<name>.yml`, the admin UI on a branch, a snapshot import),
each rule is checked; a refusal names `principal.headers[i]` and never
echoes a value:

* `name` is a valid HTTP header name the proxy can carry—not hop-by-hop
  (`Connection`, `Te`, `Upgrade`, …) and not `Host`;
* `name` is never `Authorization`, `X-Api-Key`, `Cookie` or any `Proxy-*`
  header (credentials, sessions and the proxy's own headers), and does not end
  in `pass:c[+]` (keeps the [UI syntax](#in-the-admin-ui) unambiguous);
* exactly one of `set` / `ensure-list-item`, non-empty;
* the value is single-line (no CR, LF or NUL) without leading or trailing
  whitespace; an `ensure-list-item` is one item (no comma);
* at most 16 rules.

At apply time the broker re-checks each rule and also **skips** one that names
a header the destination's [identity-in or apply spec](header-specs.md) uses
(so a rule can never overwrite the credential or leak the identity). A skipped
rule logs a WARN naming the actor, destination, header and reason—never the
value. Values are not secrets, but they are kept out of logs anyway. These
WARN messages (and the unresolvable-spec one) are rate-limited: once per actor and
reason (per destination and header for a skip), again only when the reason
changes or after an hour.

## In the admin UI

The model-spec form has a **Principal header rules** `textarea`, one rule per line:

```
anthropic-beta += oauth-2025-04-20
X-Team = platform
```

`pass:c[NAME += ITEM]` is `ensure-list-item`; `NAME = VALUE` is `set` (`pass:c[+=]` needs no
surrounding spaces: names can't end in `pass:c[+]`). The line splits at the first `=`
(header names never contain one), so values may contain `=`. Whitespace around
the operator is syntax; trailing whitespace is kept as part of the value, so it
is refused rather than silently trimmed. The spec's page lists the rules in the same
syntax. See [Model-spec pages](ui-pages.md#model-spec-pages).
