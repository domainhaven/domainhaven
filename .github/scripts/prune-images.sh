#!/bin/sh
# Löscht alte sha-<kurz>-Images aus GHCR (docs/releases.md#cleanup).
#
# Gelöscht wird eine Paketversion nur, wenn
#   - alle ihre Tags die Form sha-<7 Hex-Zeichen> haben (edge, latest, X.Y.Z,
#     X.Y oder ein anderes Tag schützt sie),
#   - sie älter als KEEP_DAYS Tage ist und
#   - sie nicht zu den KEEP_LAST neuesten sha-Versionen gehört.
# Mit ihr gehen die Teile, die nur zu ihr gehören: die Manifeste der
# Plattformen und Attestierungen (ohne Tag) und ihre cosign-Signatur
# (Tag sha256-<Digest>, .sig oder .att, samt deren Manifesten ohne Tag).
#
# Umgebung: GH_TOKEN (packages: write), OWNER, PACKAGE, IMAGE; DRY_RUN=true
# zeigt nur, was gelöscht würde. docker muss bei ghcr.io angemeldet sein.
set -eu

KEEP_DAYS=${KEEP_DAYS:-30}
KEEP_LAST=${KEEP_LAST:-10}
DRY_RUN=${DRY_RUN:-false}
api="orgs/$OWNER/packages/container/$PACKAGE/versions"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Alle Versionen als ein JSON-Array
gh api --paginate "$api?per_page=100" | jq -s 'add // []' >"$work/versions.json"
echo "Package versions: $(jq length "$work/versions.json")"

cutoff=$(date -u -d "-$KEEP_DAYS days" +%Y-%m-%dT%H:%M:%SZ)

# Zu löschende Indizes: nur sha-Tags, nach den KEEP_LAST neuesten, älter als cutoff
jq -r --argjson keep "$KEEP_LAST" --arg cutoff "$cutoff" '
  [ .[] | (.metadata.container.tags // []) as $t
    | select(($t | length) > 0 and all($t[]; test("^sha-[0-9a-f]{7}$"))) ]
  | sort_by(.created_at) | reverse | .[$keep:]
  | .[] | select(.created_at < $cutoff) | .name
' "$work/versions.json" >"$work/targets"

if [ ! -s "$work/targets" ]; then
  echo "Nothing to delete (keeping the last $KEEP_LAST sha images and all younger than $KEEP_DAYS days)."
  exit 0
fi

# Digests der Manifeste, auf die ein Index verweist
children() {
  docker buildx imagetools inspect --raw "$IMAGE@$1" 2>/dev/null \
    | jq -r '.manifests[]?.digest' || true
}

: >"$work/delete"
while read -r digest; do
  echo "$digest" >>"$work/delete"
  children "$digest" >>"$work/delete"
  # cosign: Signatur-Tag sha256-<hex>, .sig oder .att
  sigtag="sha256-${digest#sha256:}"
  jq -r --arg s "$sigtag" '
    .[] | (.metadata.container.tags // []) as $t
    | select(($t | length) > 0 and all($t[]; . == $s or . == ($s + ".sig") or . == ($s + ".att")))
    | .name
  ' "$work/versions.json" | while read -r sig; do
    echo "$sig"
    children "$sig"
  done >>"$work/delete"
done <"$work/targets"

# Nur Versionen löschen, die es gibt und die (bis auf die Ziele selbst) kein
# Tag tragen, das sie schützt: Kinder und Signaturen haben keines außer dem
# Signatur-Tag
sort -u "$work/delete" >"$work/delete.sorted"
jq -r --rawfile want "$work/delete.sorted" --rawfile targets "$work/targets" '
  ($want | split("\n") | map(select(. != ""))) as $w
  | ($targets | split("\n") | map(select(. != ""))) as $tg
  | .[] | select(.name as $n | $w | any(. == $n))
  | (.metadata.container.tags // []) as $t
  | select((.name as $n | $tg | any(. == $n)) or ($t | length) == 0
      or all($t[]; test("^sha256-[0-9a-f]{64}(\\.sig|\\.att)?$")))
  | "\(.id) \(.name) \($t | join(","))"
' "$work/versions.json" >"$work/plan"

echo "Deleting $(wc -l <"$work/targets") sha image(s), $(wc -l <"$work/plan") package version(s) in all:"
cat "$work/plan"

if [ "$DRY_RUN" = true ]; then
  echo "Dry run: nothing deleted."
  exit 0
fi

while read -r id name _; do
  gh api -X DELETE "$api/$id" >/dev/null
  echo "Deleted $id ($name)"
done <"$work/plan"
