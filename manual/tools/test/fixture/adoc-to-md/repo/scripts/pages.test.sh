#!/bin/sh
# A test that builds its own book: one of its pages isn't cove's, so it is left whole.
mkdir -p docs/modules/ROOT/pages
echo a >docs/modules/ROOT/pages/guide.adoc
echo b >docs/modules/ROOT/pages/not-cove.adoc
