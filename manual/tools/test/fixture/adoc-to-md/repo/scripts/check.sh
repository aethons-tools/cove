#!/bin/sh
# Checks the usage pages (docs/modules/ROOT/pages/usage/) and the projects area.
grep -r serve docs/modules/ROOT/pages/usage/
ls manual/modules/projects/pages/agent-context.adoc manual/modules/projects/nav.adoc
ls docs/modules/ROOT/pages/gone.adoc
