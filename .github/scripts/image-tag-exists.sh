#!/bin/sh
# Gibt es dieses Tag eines Images schon in GHCR? Fragt die Registry ohne
# Anmeldung, das Paket ist öffentlich.
#
#   image-tag-exists.sh ghcr.io/<owner>/<name> <tag>
#
# Exit 0: das Tag existiert. Exit 1: es existiert nicht. Exit 2: die Registry
# hat anders geantwortet als mit 200 oder 404; der Aufrufer weiß dann nichts
# und darf nicht weitermachen, als gäbe es das Tag nicht.
set -eu

image=$1
tag=$2
registry=${image%%/*}
name=${image#*/}
if [ "$registry" != ghcr.io ] || [ "$name" = "$image" ]; then
	echo "image-tag-exists.sh: only images on ghcr.io are supported: $image" >&2
	exit 2
fi

# Auch für anonyme Abfragen verlangt GHCR ein Token
token=$(curl -fsS --retry 3 "https://ghcr.io/token?service=ghcr.io&scope=repository:$name:pull" |
	sed -n 's/.*"token":"\([^"]*\)".*/\1/p') || token=""
if [ -z "$token" ]; then
	echo "image-tag-exists.sh: no token from ghcr.io for $name" >&2
	exit 2
fi

# Ein Tag kann auf einen Index (mehrere Plattformen) oder ein einzelnes
# Manifest zeigen
accept="application/vnd.oci.image.index.v1+json"
accept="$accept, application/vnd.docker.distribution.manifest.list.v2+json"
accept="$accept, application/vnd.oci.image.manifest.v1+json"
accept="$accept, application/vnd.docker.distribution.manifest.v2+json"
code=$(curl -sS --retry 3 -o /dev/null -w '%{http_code}' \
	-H "Authorization: Bearer $token" -H "Accept: $accept" \
	"https://ghcr.io/v2/$name/manifests/$tag") || code=""

case $code in
200) exit 0 ;;
404) exit 1 ;;
*)
	echo "image-tag-exists.sh: unexpected answer from ghcr.io for $name:$tag: ${code:-none}" >&2
	exit 2
	;;
esac
