#!/bin/sh
# Gibt "true" aus, wenn sich zwischen BASE und HEAD Code oder das Image
# geändert hat, sonst "false". Nur Doku (*.md, docs/) zählt nicht.
# Ohne brauchbare Basis (leer, 000…, nicht im Verlauf) gilt alles als
# geändert: lieber einmal zu oft bauen als eine Änderung verpassen.
#
# Aufruf: code-changed.sh BASE [HEAD]   (braucht den vollen Git-Verlauf)
set -eu

base="${1:-}"
head="${2:-HEAD}"

# Die Pfadliste steht nur hier; ci.yml nutzt es für Tests, Image und edge
pattern='\.go$|^go\.(mod|sum)$|^web/|^vex/|^Dockerfile$|^compose\.yaml$|^\.dockerignore$|^examples/preview/|^\.github/(workflows|scripts)/|^scripts/|^e2e/|^package(-lock)?\.json$|^biome\.jsonc$|^tsconfig\.json$|^\.golangci\.yml$|^\.gitattributes$'

if [ -z "$base" ] || ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
  echo "No usable base commit (${base:-none}); treating everything as changed." >&2
  echo true
  exit 0
fi

# Drei Punkte: Änderungen von HEAD seit dem gemeinsamen Vorfahren mit BASE
files="$(git diff --name-only "${base}...${head}")"
echo "Changed files ${base}...${head}:" >&2
echo "${files:-  (none)}" >&2

if printf '%s\n' "$files" | grep -Eq "$pattern"; then
  echo true
else
  echo false
fi
