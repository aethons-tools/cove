---
conventions: []
internal: true
---
# Build tools

The build tools are three programs that the team runs while building and releasing Jam.
They aren't released, and nobody runs them on a Jam host.

| Program | What it's for |
| --- | --- |
| `adopt-base` | Raises the blessed base image watermark to a new `jam-studio-base` image. |
| `gen-blessed` | Writes the list of blessed base images that a release of Jam trusts. |
| `gen-icons` | Renders the Jam app's icons and the VS Code extension's icons. |

For how to run each one, see [](command-syntax.md).
The architecture book describes what each one writes, in its build tools section (`usage/build-tools/INDEX.md`).
