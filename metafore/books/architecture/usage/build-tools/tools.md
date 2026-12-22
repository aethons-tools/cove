---
summary: What the build tools `adopt-base`, `gen-blessed`, and `gen-icons` do, where the release pipeline runs `gen-blessed`, and which pages own the details of `adopt-base` and `gen-blessed`.
read_when: You need what `adopt-base`, `gen-blessed`, or `gen-icons` changes in the repository, or why one did nothing.
owns: what `gen-icons` writes, and where the release pipeline runs `gen-blessed`. Does NOT own their command lines (the manual's build tools command syntax page), `adopt-base` and when to adopt a base (../../DEVELOPMENT.md#adopting-a-new-base), or what `gen-blessed` writes and how blessed bases are trusted (../../OVERVIEW.md).
prereqs: none
tier: leaf
updated: 2026-12-04
---

# What the build tools do

## `adopt-base`

`adopt-base` raises the blessed watermark in `internal/basedigest/blessed/watermark.txt`.
What it does, what it needs, and when to run it are in [Adopting a new base](../../DEVELOPMENT.md#adopting-a-new-base).

## `gen-blessed`

`gen-blessed` writes the list of blessed `jam-studio-base` digests, and their layer diff IDs, beside the watermark.
The release pipeline runs it before `go build`.
What it writes, and what it does without `GITHUB_TOKEN`, are in [The base image and the provenance gate](../../OVERVIEW.md#the-base-image-and-the-provenance-gate).

## `gen-icons`

`gen-icons` renders the Jam app's PNG icons from the J mark SVG into `internal/jam/uiassets/static/icons`,
and the VS Code extension's icons into `web/vscode/media`.
