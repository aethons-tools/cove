---
summary: The status codes and error messages of a kit import, track or sync from git, and the fix for each.
read_when: A `kit import`, `track` or `sync` (or the admin UI's Import from git) failed and you want to know what its message means and how to fix it.
owns: the kit-source admin API status codes and kit-source troubleshooting
prereqs: kits-git.md for the source syntax, credentials and limits
tier: leaf
updated: 2026-11-13
---
# Kits from git: errors and troubleshooting

What a failed kit fetch from git ([kits-git](kits-git.md)) reports, and how to fix it.

The command-line tool refuses a malformed source itself (exit 2); otherwise it exits 1
with the admin API's status and message. The API answers
**400** for a bad source or an invalid kit, **404** for an unknown kit,
**409** for `sync` of an untracked kit or a refused
[set ancestor](kits-path-parents.md#refusals), **502** for a fetch, auth, or limit
failure (the message is already redacted), and **500** for a store failure.

| Message | Fix |
| --- | --- |
| `auth failed for <prefix>: the token was rejected (401; …)` | The named credential's token is wrong or expired. |
| `auth failed for <prefix>: the token was accepted but may not read this repo (403; …)` | Valid token without access: a fine-grained PAT must be owned by the org with **Contents: read** (and org-approved); a classic PAT needs `repo` and, under SAML SSO, SSO authorization. |
| `kits.git cred <name> could not be resolved` | The credential's supply (`credentials.yml` command, minter) failed at fetch time; check it on the Jam host. |
| `auth required for <host> (add a kits.git entry)` | A private repo with no matching prefix: add one. |
| `repository … not found (if private, add a kits.git entry)` | Wrong URL, or private (forges often answer "not found" without auth). |
| `repository … not found (or kits.git cred <name> cannot read it)` | Wrong URL, or the named credential's token cannot read this repo. |
| `ref <ref> not found in …` | No such branch or tag; check spelling and that it is pushed. |
| `commit … not found in … (or the server does not serve commits by id)` | Unknown id, or the server refuses fetch-by-commit: use a branch or tag. |
| `<dir>: not a directory` / `<dir>: kit.yml missing at the root` | No such directory, or no `kit.yml` in it (check `//<dir>`). |
| `<dir>/<path>: symlinks are not allowed` | A symlink in the kit directory: commit the file itself. |
| `base.context… is no longer supported…` | The kit still uses a packed build context; see [the refusals](kits-directory.md#refusals). |
| `note "…": file must be a relative path inside the kit directory` / `note "…": file … is not in the kit` | A note's `file` escapes the directory or is missing: keep it relative, inside `<dir>`. |
| `exceeded the <n>-byte transfer limit` / `checkout too large` / `timed out after …` | The repo is too big or too slow for one fetch: move the kit to a smaller repo. |
| `kit has no tracked source (use kit track)` | `sync` needs `track` first. |
