---
conventions: []
---

# `jam` command syntax

```text
jam [global flags] <command> [<subcommand>] [flags] [args]
```

Global flags go before the command.
A command's own flags and arguments go after it, in any order.
A flag takes one dash or two: `-app` and `--app` are the same flag.
An argument or flag that takes the id of an account or a session also takes its short id, such as `ses_aa1032`,
except in `jam ssh`, `jam ssh-config`, `jam ssh-proxy`, and `jam studio share`, `unshare` and `access`.
`jam help` lists the commands, and `jam <command> [<subcommand>] -h` lists a command's flags.
`jam version` prints the version, and so does `jam --version`.

## Global flags

| Flag | Effect |
| - | - |
| `--dry-run` | Show what a command would do, without doing it. `update`, `config sync`, `studio teardown`, `revoke`, and `ssh-config --prune` support it. `ssh-config --prune` also takes [a `--dry-run` flag of its own](#ssh-ssh-config-and-ssh-proxy) after the command. `ssh-config --write` refuses it. |
| `--log-mode attended\|unattended` | Choose how `jam` logs. By default, it works this out itself. |
| `--log-level debug\|info\|warn\|error` | Set the lowest level of message that `jam` prints. The default is `info`. |
| `--no-log-file` | Don't write the debug log file. By default, `jam` writes it to `~/.cache/jam/<profile>.log`, where `<profile>` is the profile that the command uses. |
| `--full-ids` | Show full ids, such as `acc_01m4bc9ffp1qfb6n7etm099k4k`, where `jam` shows a name or a short id, such as `acc_aa0042`. By default, a list shows a person, a project, or a connection by its name, and an account, a room, or a session by its short id. |

## Choose a Jam

Every command except `serve`, `update`, `pool`, `push`, `mint`, `logout`, and `whoami` talks to a Jam.
By default, a command uses the `default` profile, and the Jam address that `jam login --admin-url` saved for it.
Without a saved address, it uses `\http://127.0.0.1:8081`.
These flags change which Jam it uses and how it signs in:

| Flag | Effect |
| - | - |
| `--app <profile>` | Use a saved profile: its Jam address from `~/.config/jam/settings.yml`, and its sign-in. The default profile is `default`. |
| `--admin-url <url>` | Use the Jam at this address, instead of the one that the profile names. |
| `--token <token>` | Use an operator token instead of your sign-in. The `JAM_ADMIN_TOKEN` environment variable does the same. |
| `--participant` | Use your member sign-in, from `jam login --participant`. Only the commands that reach a studio take this flag. |
| `--operator` | Use your operator sign-in or token. Only the commands that reach a studio take this flag. |

The commands that reach a studio are `ssh`, `ssh-config`, `ssh-proxy`, `vscode install`, and `studio share`, `unshare`, and `access`.
They take `--app` and `--admin-url`, and choose a sign-in with `--participant` or `--operator`, not `--token`.
Without either flag, they use the VS Code extension's sign-in or your member sign-in when you have one, and your operator sign-in otherwise.
`login`, `logout`, and `whoami` take only the flags in their own section.

Most other commands take `--app`, `--admin-url`, and `--token`.
The following sections list only the flags that a command adds to these.

## Commands

| Command | What it does |
| - | - |
| [`serve`](#serve) | Run the Jam service. |
| [`update`](#update) | Update `jam` and `jam-colima` to the latest release. |
| [`push`](#push) | Make a key pair for push notifications. |
| [`pool`](#pool) | Add or list the subscription accounts that studios share. |
| [`mint`](#mint) | Mint a short-lived GitHub or Anthropic token. Jam runs this itself. |
| [`login`, `logout`, `whoami`](#login-logout-and-whoami) | Sign in to a Jam, sign out, and show who you're signed in as. |
| [`ssh`, `ssh-config`, `ssh-proxy`](#ssh-ssh-config-and-ssh-proxy) | Reach a studio over SSH. |
| [`vscode`](#vscode) | Install the Jam VS Code extension. |
| [`books`](#books) | Check the generated copies of a project's books in a checkout against their manifests. |
| [`config`](#config) | Keep the Jam's configuration in a git repository. |
| [`export`, `import`](#export-and-import) | Back up the Jam's configuration, and restore it into an empty Jam. |
| [`kit`](#kit) | List, show, and compare kits, and bring kits in from git. |
| [`destination`](#destination) | List destinations. |
| [`model-spec`](#model-spec) | List and show model specs. |
| [`assistant-spec`](#assistant-spec) | List and show assistant specs. |
| [`context`](#context) | Show the agent context of a role, a project, or the Jam. |
| [`egress`](#egress) | Show the outside domains that a role's studios can reach. |
| [`project`](#project) | List projects, and show a project's members, escalation policy, and chat service. |
| [`user`, `account`](#user-and-account) | Manage users and their accounts on connected services. |
| [`room`, `connection`](#room-and-connection) | List a project's rooms, and the Jam's connections to other services. |
| [`role`](#role) | List and inspect roles, and show the image that a role's studios run. |
| [`enroll`, `revoke`](#enroll-and-revoke) | Enroll an identity, and revoke one. |
| [`grant`, `ungrant`, `actors`](#grant-ungrant-and-actors) | Grant roles, remove them, and list who has which. |
| [`manager`](#manager) | Add, list, rotate, and revoke Studio Managers. |
| [`attention`](#attention) | List the things that need an operator's attention. |
| [`studio`](#studio) | Raise, list, upgrade, inspect, and tear down studios, and share a studio with other people. |
| [`standing`](#standing) | List, reset, and upgrade a role's standing sessions. |
| [`session`](#session) | Request, list, and release your personal sessions. |

`jam cove` is an older name for `jam studio`.

## `serve`

```text
jam serve --config <file> [--config <file>]...
```

Run the Jam service until you stop it.
`--config` names a serve configuration file.
To layer files, repeat the flag: each file overrides the ones before it.
The first file can leave out the host settings, or set defaults for them that a later file, such as `jam.local.yml`, overrides.
The exceptions are `dev-identity` and `config`, which only a later file can set.
If a required setting is missing from every file, `serve` doesn't start, and its error names every file it read.

## `update`

```text
jam update [--version <tag>]
```

Install the latest release of `jam` and `jam-colima` over the ones that you have.
To install a particular release, pass `--version <tag>`, or set the `JAM_VERSION` environment variable.
To see what it would install without installing it, run `jam --dry-run update`.

## `push`

```text
jam push keygen
```

Print a new key pair for push notifications: a `private:` line and a `public:` line.

## `pool`

```text
jam pool add --store <file> --name <account> [--from-file <file>]
jam pool list --store <file>
```

| Command | What it does |
| - | - |
| `pool add` | Add a subscription account to the pool. It reads the account's `claudeAiOauth` credentials block from `--from-file`, or from standard input without it. |
| `pool list` | List the accounts in the pool. |

`--store` names the pool's file on the Jam host, and is required.
`pool` works on that file directly, so it doesn't take the flags in [Choose a Jam](#choose-a-jam).

## `mint`

```text
jam mint github --app-id <id> --install-id <id> --repo <owner>/<name> [--app-key-file <file>]
jam mint anthropic --auth0-tenant <domain> --auth0-client-id <id> --auth0-audience <audience>
    --anthropic-org <id> --anthropic-rule <fdrl_id> --anthropic-service-account <svac_id>
    [--anthropic-workspace <id>]
```

Mint one short-lived token and print it.
Jam runs `jam mint` itself, for a credential whose kind is `mint`.
Flags carry only values that aren't secret.
Each subcommand reads its one secret from the environment, except that `mint github` can read its key from the file that `--app-key-file` names.

`mint github` takes these:

| Flag or variable | What it is |
| - | - |
| `--app-id` | The GitHub App's ID. |
| `--install-id` | The App's installation ID. |
| `--repo` | The repository, as `owner/name`, that the token is for. |
| `--app-key-file` | The file that holds the App's private key. |
| `JAM_MINT_GITHUB_APP_KEY` | The App's private key itself, instead of `--app-key-file`. |

`mint anthropic` takes these:

| Flag or variable | What it is |
| - | - |
| `--auth0-tenant` | The Auth0 tenant's domain, for example `tenant.us.auth0.com`. |
| `--auth0-client-id` | The Auth0 machine-to-machine client's ID. |
| `--auth0-audience` | The Auth0 API identifier, which becomes the token's audience. |
| `--anthropic-org` | The Anthropic organization's ID. |
| `--anthropic-rule` | The Anthropic federation rule's ID, which starts with `fdrl_`. |
| `--anthropic-service-account` | The Anthropic service account's ID, which starts with `svac_`. |
| `--anthropic-workspace` | Optional: the Anthropic workspace's ID. |
| `JAM_MINT_AUTH0_CLIENT_SECRET` | The Auth0 client's secret. |

## `login`, `logout`, and `whoami`

```text
jam login [--app <profile>] [--admin-url <url>] [--participant] [--force]
jam logout [--app <profile>] [--participant]
jam whoami [--app <profile>]
```

| Command | What it does |
| - | - |
| `login` | Sign in to a Jam in your browser, and save the sign-in under the profile. `--admin-url` names the Jam, and the profile remembers it. If the profile already has a sign-in of that kind to that Jam that's valid for at least 5 more minutes, `login` keeps it and says who you're signed in as and until when. To sign in again anyway, such as when Jam refuses a sign-in that hasn't expired, add `--force`. |
| `logout` | Forget the profile's sign-in. |
| `whoami` | Show who the profile is signed in as: its operator sign-in, its member sign-in, or both, each with when it expires. |

Without `--participant`, `login` and `logout` work on your operator sign-in.
With it, they work on your member sign-in, which the commands that reach a studio use.

## `ssh`, `ssh-config`, and `ssh-proxy`

```text
jam ssh [--participant|--operator] <studio> [<ssh argument>...]
jam ssh-config [--write] [--participant|--operator] <studio>
jam ssh-config --prune [--dry-run]
jam ssh-proxy [--participant|--operator] <studio>
```

| Command | What it does |
| - | - |
| `ssh` | Open an SSH session in a studio. It renews the studio's SSH certificate if it needs to, then runs `ssh jam-<studio>` with any arguments that you add. |
| `ssh-config` | Print the `Host jam-<studio>` block that lets `ssh` and your editor reach a studio. With `--write`, it adds the block to `~/.ssh/config` instead, in place of any earlier block for that studio. `--write` has no dry run: with the global `--dry-run`, it refuses, writes nothing, and exits with status 2. |
| `ssh-config --prune` | Remove the blocks, certificates, and saved host keys of studios that their Jam no longer has. It also removes any blocks written before the rename. With `--dry-run`, it only lists what it would remove. |
| `ssh-proxy` | Connect `ssh` to a studio through Jam. The block that `ssh-config` writes runs it for you. It renews the studio's certificate when less than one hour is left, and the renewal applies from the next connection. |

`jam ssh` takes its own flags only before `<studio>`: everything after `<studio>` goes to `ssh`.
`ssh-config` has its own `--dry-run` flag, which goes after the command.

## `vscode`

```text
jam vscode install [--code <command>] [--no-launcher] [--participant|--operator]
```

Install the Jam VS Code extension that the Jam serves.
After that, the extension offers its own updates.

| Flag | Effect |
| - | - |
| `--code <command>` | Install with this VS Code command, for example `code-insiders`. The default is `code`. |
| `--no-launcher` | Don't add the Jam Hub launcher to your applications. |

## `books`

```text
jam books verify
```

Check each book's generated copy in a checkout against its manifest.
Run it from the repository's root:
it finds each `.manifest` file in the checkout,
and reports a file that has no line in its manifest, a line whose file is missing, and a file whose hash differs from its line's.
It prints each difference on its own line and exits with status 1,
or exits with status 0 when every copy matches.
It reads only the checkout, so it doesn't need to reach a Jam.
A repository's gate runs it.

## `config`

```text
jam config write <dir> [--all] [--force]
jam config diff [--dir <path> | --git <source>]
jam config sync [--yes]
jam config status
```

| Command | What it does |
| - | - |
| `config write` | Write the Jam's configuration as files into `<dir>`, a git checkout. With `--all`, it writes every object, not only the ones that the repository manages. With `--force`, `<dir>` can be outside a git checkout. |
| `config diff` | Show what applying a configuration would change, without applying it. `--dir` names a checkout on your machine. `--git` names a source, as `<repo>[//<dir>]@<ref>`. Without either, it plans the repository that the Jam follows. |
| `config sync` | Apply the repository that the Jam follows. It asks you to confirm first, unless you pass `--yes`. |
| `config status` | Show the repository that the Jam follows, and where it stands. |

## `export` and `import`

```text
jam export [--format json|yaml] [<file>]
jam import [--format json|yaml] [<file>]
```

`export` writes the Jam's configuration (its actors, roles, kits, destinations, model specs, assistant specs, projects, users and their accounts, connections, rooms, and standing sessions) to `<file>`, or to standard output without one.
Only you can read the file that it writes.
The default format is JSON.

`import` reads a file that `export` wrote, from `<file>` or from standard input, into a Jam that has no configuration.
It refuses a Jam that has any.
Without `--format`, it works out the format from the file.

For either command, a `<file>` of `-` means standard output or standard input.

## `kit`

```text
jam kit list
jam kit show <kit> [--version <n>] [--own]
jam kit versions <kit>
jam kit diff <kit> [--from <n>] [--to <n>]
jam kit import --git <source> [--name <kit>]
jam kit track <kit> --git <source>
jam kit untrack <kit>
jam kit sync <kit>
```

| Command | What it does |
| - | - |
| `kit list` | List the kits. |
| `kit show` | Show a kit as studios get it, with what it inherits merged in. `--version` picks a version, and `0`, the default, is the current one. `--own` shows only what the kit itself sets. |
| `kit versions` | List a kit's versions, and where each came from. |
| `kit diff` | Compare two versions of a kit. `--to` defaults to the current version, and `--from` to the one before `--to`. |
| `kit import` | Bring a kit in from git once. `--name` names the kit. Without it, the kit takes its name from the source. |
| `kit track` | Bring a kit in from git, and keep it following that source. |
| `kit untrack` | Stop a kit following its source. |
| `kit sync` | Bring a tracked kit up to date with its source now. |

`<source>` is `<repo>[//<dir>]@<ref>`.

## `destination`

```text
jam destination list
```

List the destinations.

## `model-spec`

```text
jam model-spec list
jam model-spec show <model spec>
```

List the model specs, or show one: its harness, version, principal, model, and policy.

## `assistant-spec`

```text
jam assistant-spec list
jam assistant-spec show <assistant spec>
```

List the assistant specs, or show one as YAML.
An assistant spec is the session assistant that a model spec names.
`list` shows each one's name, model, provider, duties, and the model specs that use it.

## `context`

```text
jam context show --role [<project>/]<role>
jam context show --project <project>
jam context show --jam
```

Show the agent context, as YAML, that the Jam, a project, or a role adds.
Name exactly one of `--role`, `--project`, and `--jam`.

## `egress`

```text
jam egress show --role <role> [--project <project>]
```

Show the outside domains that a role's studios can reach.
`--project` defaults to the `default` project.

## `project`

```text
jam project list
jam project member list <project>
jam project escalation list <project>
jam project chat-service show --project <project>
```

| Command | What it does |
| - | - |
| `project list` | List the projects. |
| `project member list` | List a project's members. |
| `project escalation list` | Show a project's escalation policy. |
| `project chat-service show` | Show a project's chat service. |

## `user` and `account`

```text
jam user list
jam user show <user>
jam user oidc <user> [<issuer>:<subject>...]
jam account list [--connection <connection>]
jam account add --connection <connection> (--uid <id> | --handle <handle>) [--label <label>] [--user <user>]
jam account link <account> <user>
jam account unlink <account>
```

| Command | What it does |
| - | - |
| `user list` | List the users. |
| `user show` | Show a user and their accounts. |
| `user oidc` | Set the sign-in identities that a user signs in with, as `<issuer>:<subject>`. The list replaces the user's identities, and an empty list removes them all. |
| `account list` | List accounts on connected services. `--connection` lists only one connection's accounts. |
| `account add` | Add an account on a connection. Give `--uid`, the service's ID for the person, or `--handle`, the name that mentions them, or both. `--label` sets the name that Jam shows, and `--user` links the account to a user. |
| `account link` | Link an account to a user. |
| `account unlink` | Remove an account's link to its user. |

## `room` and `connection`

```text
jam room list <project>
jam connection list
```

`room list` lists a project's rooms.
`connection list` lists the Jam's connections to other services, such as a Linear workspace or a Discord bot.

## `role`

```text
jam role list [--project <project>]
jam role inspect [<project>/]<role> [--manager <manager>] [--json] [--section <section>]...
jam role images [<project>/]<role>
```

| Command | What it does |
| - | - |
| `role list` | List a project's roles. `--project` defaults to the `default` project. |
| `role inspect` | Show everything that a studio of the role gets. |
| `role images` | Show the image that the role's studios run on each Studio Manager. |

For `role inspect` and `role images`, a `<role>` without a project is in the `default` project.

`role inspect` takes these flags:

| Flag | Effect |
| - | - |
| `--manager <manager>` | Read the image's details from this Studio Manager. The default is the default manager. |
| `--json` | Print JSON. |
| `--section <section>` | Show only these sections. Repeat the flag, or separate sections with commas. The sections are `identity`, `context`, `egress`, `destinations`, `env`, `model`, `kit`, `seed`, `mcp`, and `policy`. |

## `enroll` and `revoke`

```text
jam enroll --id <id> [--role <role>] [--project <project>] [--base-url <url>] [--json]
jam revoke --id <id>
```

`enroll` enrolls an identity, then prints a shell snippet with its token.
`--role` defaults to `guest`, and `--project` to the `default` project.
`--base-url` is the Jam address that the snippet uses.
It defaults to the profile's `base-url` setting, and `enroll` needs one unless you pass `--json`.
`--json` prints the ID and token as JSON instead.

`revoke` removes an identity.

## `grant`, `ungrant`, and `actors`

```text
jam grant --id <actor> --role <role> [--project <project>]
jam ungrant --id <actor> --role <role> [--project <project>]
jam actors
```

`grant` gives an actor a role in a project, and `ungrant` takes it away.
`--project` defaults to the `default` project.
`actors` lists the actors and their roles.

## `manager`

```text
jam manager add <manager>
jam manager list
jam manager rotate <manager>
jam manager revoke <manager> [--force]
```

| Command | What it does |
| - | - |
| `manager add` | Add a Studio Manager, and print the token that it connects with. |
| `manager list` | List the Studio Managers. |
| `manager rotate` | Give a Studio Manager a new token, and print it. |
| `manager revoke` | Remove a Studio Manager. With `--force`, Jam also forgets the manager's studios. |

## `attention`

```text
jam attention list [--all]
```

List the things that need an operator's attention.
`--all` adds the ones resolved in the last seven days.

## `studio`

```text
jam studio raise --id <studio> --role <role> [--project <project>] [--unit <unit>]
    [--prompt-file <file>] [--manager <manager>]... [--placement-timeout <duration>]
jam studio list
jam studio status --id <studio> --activity <activity>
jam studio upgrade --id <studio> [--force] [--wait [--wait-timeout <duration>]]
jam studio teardown <studio>
jam studio inspect <studio> [--diff] [--json] [--section <section>]...
jam studio share <studio> --with user:<name> --rights <rights> [--for <duration>]
jam studio unshare <studio> --with user:<name>
jam studio access <studio>
```

| Command | What it does |
| - | - |
| `studio raise` | Raise a studio for a role. |
| `studio list` | List the studios, with each one's name, role, unit of work, phase, activity, holder, connector, image, Studio Manager, and any pending upgrade. |
| `studio status` | Report a studio's activity: `running`, `holding`, `waiting`, `blocked`, or `done`. |
| `studio upgrade` | Restart a studio on its role's current image, once the studio isn't busy. |
| `studio teardown` | Tear down a studio. `--id <studio>` works too. |
| `studio inspect` | Show everything that a studio got when it was raised. It takes the same `--json` and `--section` flags as [`role inspect`](#role). `--diff` adds what would differ if its role raised it now. |
| `studio share` | Let a user reach a studio. |
| `studio unshare` | Stop a user reaching a studio. |
| `studio access` | List who can reach a studio. |

`studio raise` takes these flags:

| Flag | Effect |
| - | - |
| `--project <project>` | The role's project. The default is the `default` project. |
| `--unit <unit>` | The unit of work that the studio is for, for example an issue's key. |
| `--prompt-file <file>` | The file that holds the agent's first prompt. |
| `--manager <manager>` | A Studio Manager that the studio can run on. Repeat the flag to name more, in order of preference. By default, any manager can take it. |
| `--placement-timeout <duration>` | How long to look for a Studio Manager that takes the studio, for example `2m`. By default, `raise` doesn't wait. |

`studio upgrade` takes these flags:

| Flag | Effect |
| - | - |
| `--force` | Restart the studio even if it's busy, or already runs the current image. |
| `--wait` | Wait until the upgrade is done, and report the result. |
| `--wait-timeout <duration>` | How long `--wait` waits. The default is 15 minutes. |

`studio share` takes these flags:

| Flag | Effect |
| - | - |
| `--with user:<name>` | The user to share the studio with. |
| `--rights <rights>` | What the user can do, separated by commas: `preview`, `ssh`, or both. |
| `--for <duration>` | How long the share lasts, as hours and minutes, such as `4h` or `90m`, or as days, such as `7d`. The default is eight hours, and the most is seven days. |

## `standing`

```text
jam standing list --role <role> [--project <project>]
jam standing reset <session> --role <role> [--project <project>]
jam standing upgrade <session> --role <role> [--project <project>] [--force] [--wait [--wait-timeout <duration>]]
```

| Command | What it does |
| - | - |
| `standing list` | List a role's standing sessions. |
| `standing reset` | Reset a standing session. Jam deletes its studio and state, and raises it again from the start. |
| `standing upgrade` | Restart a standing session on its role's current image, once the session is idle. |

`--project` defaults to the `default` project.
`standing upgrade` takes the same `--force`, `--wait`, and `--wait-timeout` flags as [`studio upgrade`](#studio).
With `--force`, it doesn't wait for the session to be idle.

## `session`

```text
jam session request --role <role> [--project <project>] [--prompt-file <file>]
    [--manager <manager>]... [--placement-timeout <duration>]
jam session list [--project <project>]
jam session release <session>
```

| Command | What it does |
| - | - |
| `session request` | Request a personal session of a role. It takes the same `--project`, `--prompt-file`, `--manager`, and `--placement-timeout` flags as [`studio raise`](#studio). |
| `session list` | List your personal sessions in a project. `--project` defaults to the `default` project. |
| `session release` | Release a personal session. |

:::internal
**Notes for the team**

The architecture book's `jam` section map (`usage/jam/INDEX.md`) names the page that describes how each command works.
:::
