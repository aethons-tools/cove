---
summary: "Section index for the three build tools in `cmd/` that the team runs while building and releasing Jam: `adopt-base`, `gen-blessed`, and `gen-icons`."
read_when: You are building or releasing Jam and need what one of the build tools does, or which page owns it.
owns: the map of the build-tool docs
prereqs: ../../DEVELOPMENT.md for the build and release process
tier: section
updated: 2026-12-04
---
# Build tools

The build tools aren't released.
You run each one from the repository root through `just`, or the release pipeline runs it.
Their command lines are in the manual (`metafore/books/help/commands/build-tools/command-syntax.md`).

| Doc | Read when |
| --- | --- |
| [tools](tools.md) | You need what `adopt-base`, `gen-blessed`, or `gen-icons` changes in the repository, or why one did nothing. |
| [Adopting a new base](../../DEVELOPMENT.md#adopting-a-new-base) | You are raising the blessed watermark for a breaking base image. |
