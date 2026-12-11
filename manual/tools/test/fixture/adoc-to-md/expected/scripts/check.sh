#!/bin/sh
# Checks the usage pages (docs/usage/) and the projects area.
grep -r serve docs/usage/
ls manual/book/projects/agent-context.md manual/book/projects/nav.md
ls docs/modules/ROOT/pages/gone.adoc
