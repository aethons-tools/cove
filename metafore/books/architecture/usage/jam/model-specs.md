---
summary: Model-specs—named, harness-typed descriptions of how a cove runs its agent (harness family + exact CLI version pin + runtime version-constraint, principal credential by name, model, permission policy, per-harness body incl. build-time plugins); the YAML schema and version-constraint syntax, validation, the version-split migration, what a spec builds into the image (harness layer), binding a role to one, the seeded claude-default, how a spec reaches the cove and what the claude harness applies, its file in the config repo, the `jam model-spec` verb and the admin API.
read_when: You are authoring, listing, changing or deleting a model-spec, binding a role to one, a model-spec write or delete was refused, a cove failed its claude version check, you are bumping the harness CLI version or plugins, or you need to know which spec fields a cove actually applies and when an edit takes effect.
owns: the model-spec entity—its schema, the version / version-constraint split and its migration, version-constraint syntax, validation rules, the spec's harness-layer build inputs, role binding and the claude-default seed, delivery to the cove and the claude harness's use of it, its `model-specs/<name>.yml` file, the `jam model-spec` verb and the `/admin/model-specs` admin API
prereqs: serve.md for serve-config `credentials:` and `pool:`; operators.md for `--app`/`--token`
tier: leaf
updated: 2026-12-13
---
# Model-specs

A **model-spec** is a named, stored description of _how a cove runs its agent_:
which harness (and command-line tool version), which principal it authenticates as, which model,
which permission policy, and which [session assistant](assistant-specs.md), if any. Every **role** resolves to one (unbound = `claude-default`);
Jam delivers the resolved spec to each of the role's coves, which apply it at their
next episode—except its harness command-line tool `version` and `claude.plugins`, which are
[built into the image](model-spec-harness.md). The permission
policy's `argv` mapping is in [](model-spec-policy.md).

## Schema

A common envelope plus exactly one per-harness body, keyed by `type`. `claude` is
the only harness family today.

```yaml
name: claude-default
type: claude                # harness family; implies the harness (required)
version: "2.1.287"          # required EXACT harness CLI release the image installs
version-constraint: ""      # optional runtime check (below); empty = exactly `version`
principal:
  credential: anthropic     # a serve-config credential NAME, or `pool` (required)
  headers: []               # broker header rules — model-spec-headers.md
model:                      # optional; empty = harness default
  id: claude-opus-5-5
  effort: ""
policy:
  mode: bypassPermissions   # optional; empty = bypassPermissions (legacy), NOT Claude's `default`
  allow: []                 # permission rules
  deny: []
note: ""                    # operator hint, ≤ 300 bytes
assistant: ""               # optional assistant-spec name; empty = no session assistant
claude:                     # the body matching `type` (required)
  provider: anthropic       # anthropic | vertex | bedrock (required)
  provider-env: {}          # non-secret env, e.g. Vertex project/region
  settings: {}              # Claude settings.json fragment (preferences only)
  plugins: []               # name@marketplace ids, installed at image build
```

## Validation

Every write (a config plan, a branch save, a snapshot [import](backup.md)) is checked; a refusal
names the field, and nothing is stored.

| Field | Rule |
| --- | --- |
| `name` | Required (same rule as destinations): in the config repo, the filename. It is the key. |
| `type` | Required; a known harness family (`claude`). |
| `version` | Required; an exact `X.Y.Z` release (digits only—no `v`, suffix or range: a range belongs in `version-constraint`). |
| `version-constraint` | Optional; a valid [version constraint](#version-constraints) that **admits `version`** (else every cove would fail its check). |
| `principal.credential` | Required. A [`credentials:`](serve.md#the-serve-config) name (or the pool's `cred-name`), or the keyword `pool`—accepted only when a [`pool:`](pool.md) is configured. |
| `principal.headers` | Header rules—see [Validation](model-spec-headers.md#validation). |
| `policy.mode` | Empty (= `bypassPermissions`), or one of Claude's modes `default`, `acceptEdits`, `bypassPermissions`, `dontAsk`. `plan` is refused: a cove runs `claude` headless with nobody to approve a plan, so it could never leave plan mode. |
| `policy.allow` / `deny` | No empty rules, and no leading or trailing whitespace on a rule. |
| `note` | ≤ 300 bytes. |
| `assistant` | Empty, or an existing [assistant spec](assistant-specs.md). |
| body | The body matching `type` must be set (`claude:` for `type: claude`). |
| `claude.provider` | Required; `anthropic`, `vertex` or `bedrock`. |
| `claude.provider-env` | Keys are env-var names; not `JAM_*`; not a protected variable (the proxy vars, `PATH`, `CLAUDE_CONFIG_DIR`, `GOOGLE_APPLICATION_CREDENTIALS`); not a credential-carrying variable (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK`). |
| `claude.settings` | A JSON object without the non-preference keys: `env`, `permissions`; the credential helpers `apiKeyHelper`, `awsAuthRefresh`, `awsCredentialExport`, `otelHeadersHelper`; `hooks`, `disableAllHooks`, `statusLine` (they run commands, and hooks can override the policy); the MCP selectors `enableAllProjectMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers`, `allowedMcpServers`, `deniedMcpServers` (the kit owns MCP servers); `enabledPlugins`, `extraKnownMarketplaces` (`claude.plugins` owns them); and the managed sandbox-policy keys `autoUpdates`, `disableRemoteControl`, `remoteControlAtStartup`, `skipDangerousModePermissionPrompt`, `bypassPermissionsModeAccepted`, `disableAutoMode` ([why](model-spec-harness.md#managed-settings-vs-preferences-cov-245)). |
| `claude.plugins` | No empty or duplicate entries; each `name@marketplace`, both halves `[A-Za-z0-9._-]` (they reach a build `RUN` line), and the marketplace a known one (today `aethons-tools` → `aethons-tools/protophor` and `claude-plugins-official` → `anthropics/claude-plugins-official`; adding one is a code change). |

**No secrets in a model-spec.** Credentials appear by name only (`principal`);
the real values stay in the [credentials file](credentials.md). Refusals never
echo an environment value, and audit logs carry only the operator, name, and type.

## Version constraints

`version` is what the image **installs**; the **runtime constraint** —
`version-constraint`, or exactly `version` when empty—is checked against
`claude --version` in the cove before each spec is applied
([below](#what-a-cove-applies)). Set a looser constraint (for example `2.x`) to let a
spec edit's new pin apply to running coves before their image is rebuilt:

| Constraint | Matches |
| --- | --- |
| `X.Y.Z` | exactly that release |
| `X.x` / `X.*` | any `X.*.*` |
| `X.Y.x` / `X.Y.*` | any `X.Y.*` |
| `>=X.Y.Z` (also `>=X`, `>=X.Y`) | that release or later |
| `*` / `x` | any (no check) |

A pre-release/build suffix on the installed version is ignored. Anything else
(`latest`, `~2.1`, a bare `2`) is refused at write.

## Binding a role

A role names its spec with `model-spec: NAME` in its file in the config repo
(or the role forms in the admin UI on a branch—[Roles](roster.md#roles)). Empty means
`claude-default`. The plan checks the name exists, and a
spec a role resolves to—explicitly, or `claude-default` via an unbound role—
cannot be deleted (refused naming the role).

**`claude-default`** is seeded at `jam serve` startup when absent (never
over the config repo's copy): type `claude`, provider `anthropic`,
`policy.mode: bypassPermissions`, version `modelspec.DefaultClaudeVersion` with
no separate constraint, plugins `[superpowers@claude-plugins-official]`, the claude-default preferences as `claude.settings` (moved out of the managed
settings, [Managed settings vs. preferences (COV-245)](model-spec-harness.md#managed-settings-vs-preferences-cov-245)),
no model/effort—exactly how coves ran before model-specs.
`DefaultClaudeVersion` is one Renovate-bumped constant: a bump moves **new**
seeds and raises that deliver no spec —
**not** a `claude-default` already stored. Bump that one yourself: edit
`harness-version` in `model-specs/claude-default.yml` and commit (or the
admin UI on a branch). Its principal is `pool` when a
[`pool:`](pool.md) is configured, else the `cred_name` of the destination named
`anthropic` (or else routed at `/anthropic/`). With neither, nothing is seeded
(a WARN, retried each startup) and unbound roles deliver no spec: their coves
keep the built-in defaults, with no version check.

What a spec's `version` and `plugins` build into the image, the image's managed
settings, and the one-time store migration, are in
[](model-spec-harness.md).

## What a cove applies

The resolved spec rides in the role's [connector](connector.md) (`model_spec`,
`GET /connector`), which jam-studio-agent re-fetches before every episode
([jam-studio-agent/attach](../jam-studio-agent/attach.md#jam-studio-agent-the-in-cove-client))—so an edit or a re-binding
takes effect at each cove's **next episode**, and the cove's `connector` status
shows `stale` until then. The spec carries names only, never a secret value,
and never `assistant`: the assistant runs in Jam, so a spec naming one reaches the cove as one naming none.
An actor whose roles resolve to different specs, or a binding to a missing spec,
is a connector conflict (409; a raise fails closed).

Before the first episode, and before any episode whose spec changed, the `claude`
harness **validates** it and fails the run loud on error: a non-`claude` type,
a `policy.mode` outside the preceding list (including `plan`), a missing `claude`
binary, or a version outside the constraint
(`model-spec "x" requires claude 3.x, but this image has claude 2.1.287—rebuild the image or change the spec's version / version-constraint`). Then each episode applies:

| Field | Applied as |
| --- | --- |
| `model.id` | `--model ID` |
| `model.effort` | `--effort LEVEL` (Claude Code's flag; `low`…`max`) |
| `claude.provider` | `vertex` → `CLAUDE_CODE_USE_VERTEX=1` (routed through a brokered vertex destination—[](vertex.md)); `bedrock` → `CLAUDE_CODE_USE_BEDROCK=1`; `anthropic` → nothing |
| `claude.provider-env` | set in the agent env—never over a key the connector sets (routing and identity stay Jam's) |
| `claude.settings` + `claude.plugins` | written to `/dev/shm/jam-agent-settings.json`—the settings, plus `enabledPlugins` for each plugin and `extraKnownMarketplaces` for their marketplaces—passed as `--settings` (only when either is non-empty, or the role sets a [cache lifetime](prompt-cache.md#the-cache-lifetime), which the file carries over the spec's) |
| `policy` | permission flags—see [](model-spec-policy.md) |

`claude.plugins` are _installed_ by the [harness layer](model-spec-harness.md),
not per episode. **Not applied yet:** `principal` on the cove side—the broker
resolves the credential and applies its [header rules](model-spec-headers.md). A Jam predating model-specs delivers none: no check,
built-in defaults.

## The `jam model-spec` verb

All subcommands go through the [admin API](serve.md#exposing-the-admin-api-fail-closed)
and take the usual `--admin-url`, `--app` and `--token` flags ([](operators.md)).

```
jam model-spec show <name>          # print as YAML
jam model-spec list                 # name, type, version, principal, provider
```

A spec is added, changed, or deleted by a commit to the config repo:
`model-specs/<name>.yml` ([config-git](config-git.md#layout)) carries the
preceding schema with `kind: model-spec` and `version: 1` on top, the harness
version as `harness-version` (`version` is the file's), and no `name:` (the
filename is it). Spec files are decoded strictly: an unknown key (for example a
typo like `notes:`) is an error rather than silently dropped.

## In the admin UI

The [admin console](ui-console.md) lists model-specs at `/app/admin/config/model-specs` and, on a branch,
creates, edits and deletes them through the same validation—see
[Model-spec pages](ui-pages.md#model-spec-pages).

## Admin API

| Method + path | Effect |
| --- | --- |
| `GET /admin/model-specs` | List (sorted by name). |
| `GET /admin/model-specs/{name}` | Show—404 if absent. |

Model-specs persist in the Postgres `model_specs` table (one `jsonb` doc per name)
and are included in [config backups](backup.md).
