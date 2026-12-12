---
conventions: []
internal: true
---
# Build tools command syntax

Run each build tool from the root of the `cove` repository.

## `adopt-base`

```text
just adopt-base <tag> [--pr] [--reason "<text>"]
```

| Flag | Effect |
| --- | --- |
| `--pr` | Branch, commit, push, and open a pull request. |
| `--reason "<text>"` | Add a note, in parentheses, to the watermark's comment. |

`adopt-base` needs a `GITHUB_TOKEN` with the `read:packages` scope.

## `gen-blessed`

```text
just gen-blessed
go run ./cmd/gen-blessed [<dir>]
```

`<dir>` is the directory that holds `watermark.txt`, which `gen-blessed` reads and writes beside.
By default, it's the watermark's directory in the repository.
`gen-blessed` reads `GITHUB_TOKEN`.
Without it, `gen-blessed` does nothing.

## `gen-icons`

```text
just icons
```

`gen-icons` takes no arguments.
