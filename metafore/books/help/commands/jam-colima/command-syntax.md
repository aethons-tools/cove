---
conventions: []
---
# `jam-colima` command syntax

```text
jam-colima [global flags] <command> [flags]
```

`jam-colima` takes the same global flags as `jam`: see [`jam` global flags](../jam/command-syntax.md#global-flags).
`jam-colima help` lists the commands, and `jam-colima version` prints the version.

| Command | What it does |
| --- | --- |
| `jam-colima run [--config <path>]` | Run the Studio Manager until you stop it. Without `--config`, it reads `config.yml` in its configuration directory. |
| `jam-colima colima setup-docker [--config <path>] [--profile <name>] [--sysbox-version <version>] [--dry-run]` | Prepare the Colima virtual machine for studios that run Docker. With `--dry-run`, it shows the change without making it. |
| `jam-colima colima check-docker [--config <path>] [--profile <name>]` | Check that the Colima virtual machine is ready for studios that run Docker. |

`--sysbox-version` is the Sysbox release that `setup-docker` installs.
It must be 0.7.1 or later, and it defaults to 0.7.1.

`--profile` names the Colima virtual machine to prepare.
Without it, the commands use the one in the manager's configuration file, or the `default` profile when there's no configuration file.
