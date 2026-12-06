#!/usr/bin/env bash
# Seed a development or CI instance with a realistic corpus: CoDNA's own docs.
#
#   deploy/dev/seed.sh admin@codna.local   (the person who will own the corpus)
#
# The corpus is the project's documentation, imported into wiki:codna/. It is
# the right fixture for the same reason it is the right documentation: the
# pages link to each other heavily, so backlinks, share suggestions and link
# resolution all have real edges to work on, and search has real prose.
#
# One script for local development and CI, so the browser tests run against
# the same documents in both places. A CI seed that drifted from the local
# one is how a test passes on one machine and fails on the other.
set -euo pipefail

OWNER="${1:-${CODNA_BOOTSTRAP_EMAIL:-${CODNA_ADMIN_EMAIL:-admin@codna.local}}}"
CODNA="${CODNA_BIN:-./bin/codna}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/wiki/codna/adr"

cp "$ROOT"/docs/*.md "$stage/wiki/codna/"
cp "$ROOT"/docs/adr/*.md "$stage/wiki/codna/adr/"
# The ADR index is a README in the repository; in the wiki it is a page.
if [ -f "$stage/wiki/codna/adr/README.md" ]; then
  mv "$stage/wiki/codna/adr/README.md" "$stage/wiki/codna/adr/index.md"
fi

# The overview is the repository README, re-addressed. Its links point at
# docs/..., which from wiki:codna/overview is ./... -- rewritten so they
# resolve instead of landing as pending links to pages that do not exist.
# Its screenshots live in the repository, not in the corpus, so they are left
# out: in the wiki they are two broken images and two 404s on every visit.
{
  printf -- '---\ntitle: "CoDNA: Overview"\ntags: [codna, overview]\n---\n\n'
  sed -e 's#(docs/adr/)#(./adr/index.md)#g' \
      -e 's#(docs/#(./#g' \
      -e '/<img src="docs\/images\//d' \
      "$ROOT/README.md"
} > "$stage/wiki/codna/overview.md"

"$CODNA" import --as "$OWNER" "$stage"
