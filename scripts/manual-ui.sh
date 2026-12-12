#!/usr/bin/env bash
# manual-ui.sh — fetch the team site's UI bundle (spring-io/antora-ui-spring,
# MPL-2.0, at the pin in standards/ui/spring.pin) to manual/build/ui-spring.zip
# (git-ignored) and verify its sha256, with the shared standards/scripts/ui.sh.
# The team playbooks point at that path; the customer manual
# (antora-playbook.jam.yml) uses manual/ui and never needs this.
# See metafore/books/architecture/manual-books.md.
#
#   scripts/manual-ui.sh    # no-op when the verified bundle is already there
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
exec "$root/standards/scripts/ui.sh" "$root/manual/build/ui-spring.zip"
