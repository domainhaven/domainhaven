#!/bin/sh
# Führt die Prüfungen in Docker aus, ohne lokales Go oder Node.js. CI ruft
# dasselbe Skript auf: lokal grün heißt in CI grün.
#
#   scripts/check.sh            die Code-Prüfungen in dieser Reihenfolge:
#   scripts/check.sh fmt        gofmt
#   scripts/check.sh vet        go vet
#   scripts/check.sh lint       golangci-lint mit gosec (.golangci.yml)
#   scripts/check.sh test       go test -race
#   scripts/check.sh js         JavaScript-Tests (node --test, 100 % core.js)
#   scripts/check.sh vuln       govulncheck
#
#   scripts/check.sh workflows  actionlint und zizmor auf .github/
#   scripts/check.sh image      Image bauen, Image und Dockerfile mit Trivy
#                               prüfen
#   scripts/check.sh report     vulnerabilities.json für ein Release-Image
#                               (Trivy und govulncheck, docs/releases.md)
#
# Läuft aus jedem Verzeichnis, auch in Git Bash unter Windows. Mit GH_TOKEN
# macht zizmor auch die Online-Prüfungen. Mit CHECK_SARIF_DIR (CI) schreiben
# workflows und image zusätzlich SARIF-Berichte für Code Scanning dorthin.
# Mit CHECK_IMAGE_BUILT=1 prüft image ein schon gebautes CHECK_IMAGE, statt
# selbst zu bauen (CI baut mit Buildx und lädt das Image vorher).
#
# report braucht REPORT_IMAGE (Image mit Tag oder Digest; fehlt es lokal,
# wird es geholt) und REPORT_VERSION (ohne v). Optional: REPORT_PREVIOUS,
# die bisherige Datei (generated_at bleibt, wenn die Funde gleich sind), und
# REPORT_OUT, wohin die Datei kommt (sonst .vulnreport/ im Repository).
set -eu

# Werkzeug-Versionen. Die Go-Version kommt aus go.mod. Dependabot sieht diese
# nicht; von Hand aktualisieren (docs/checks.md).
GOLANGCI_LINT_VERSION=v2.15.0
GOVULNCHECK_VERSION=v1.10.0
NODE_IMAGE=node:26-alpine
ACTIONLINT_VERSION=1.7.12
ZIZMOR_VERSION=1.33.1
TRIVY_VERSION=0.77.0

CHECK_IMAGE=${CHECK_IMAGE:-domainhaven:check}

# Git Bash soll Container-Pfade wie /src nicht umschreiben
export MSYS_NO_PATHCONV=1

repo=$(cd "$(dirname "$0")/.." && pwd)
# Docker Desktop unter Windows braucht C:/... statt /c/...
host_repo=$(cd "$repo" && { pwd -W 2>/dev/null || pwd; })

go_version=$(sed -n 's/^go \([0-9.]*\).*/\1/p' "$repo/go.mod")
# Debian statt Alpine: der Race-Detektor braucht cgo und gcc
go_image="golang:$go_version"

go_run() {
	docker run --rm \
		-v "$host_repo:/src" \
		-v dh-gocache:/root/.cache/go-build \
		-v dh-gomod:/go/pkg/mod \
		-w /src \
		"$go_image" "$@"
}

check_fmt() {
	go_run sh -c 'out=$(gofmt -l .); if [ -n "$out" ]; then echo "Not gofmt-formatted:"; echo "$out"; exit 1; fi'
}

check_vet() {
	go_run go vet ./...
}

check_lint() {
	docker run --rm \
		-v "$host_repo:/src" \
		-v dh-gomod:/go/pkg/mod \
		-v dh-lintcache:/root/.cache \
		-w /src \
		"golangci/golangci-lint:$GOLANGCI_LINT_VERSION" \
		golangci-lint run ./...
}

check_test() {
	go_run go test -race ./...
}

check_js() {
	# Tests, node --check für jede .js-Datei unter web/ und volle Abdeckung von core.js
	docker run --rm -v "$host_repo:/src" -w /src "$NODE_IMAGE" \
		node --test --experimental-test-coverage \
		--test-coverage-include=web/assets/js/core.js \
		--test-coverage-lines=100 --test-coverage-branches=100 --test-coverage-functions=100 \
		'web/tests/*.test.mjs'
}

check_vuln() {
	go_run go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" ./...
}

check_workflows() {
	docker run --rm -v "$host_repo:/src" -w /src \
		"rhysd/actionlint:$ACTIONLINT_VERSION" -color
	# Ohne Token überspringt zizmor die Prüfungen, die GitHub abfragen
	if [ -n "${GH_TOKEN:-}" ]; then
		set -- -e GH_TOKEN "ghcr.io/zizmorcore/zizmor:$ZIZMOR_VERSION"
	else
		set -- "ghcr.io/zizmorcore/zizmor:$ZIZMOR_VERSION" --offline
	fi
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		docker run --rm -v "$host_repo:/src" -w /src "$@" \
			--min-severity low --format sarif .github \
			>"$CHECK_SARIF_DIR/zizmor.sarif" || true
	fi
	docker run --rm -v "$host_repo:/src" -w /src "$@" \
		--min-severity low .github
}

trivy() {
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		set -- -v "$CHECK_SARIF_DIR:/out" "aquasec/trivy:$TRIVY_VERSION" "$@"
	else
		set -- "aquasec/trivy:$TRIVY_VERSION" "$@"
	fi
	docker run --rm \
		-v /var/run/docker.sock:/var/run/docker.sock \
		-v "$host_repo:/src:ro" \
		-v dh-trivycache:/root/.cache/trivy \
		"$@"
}

check_image() {
	if [ "${CHECK_IMAGE_BUILT:-}" != 1 ]; then
		docker build -q -t "$CHECK_IMAGE" "$host_repo" >/dev/null
	fi
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		trivy image --scanners vuln --ignore-unfixed --format sarif --output /out/trivy-image.sarif "$CHECK_IMAGE"
	fi
	# Nur, was ein Update beheben kann; ungefixte CVEs würden dauerhaft blockieren
	trivy image --scanners vuln --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 "$CHECK_IMAGE"
	trivy config --severity CRITICAL,HIGH --exit-code 1 /src/Dockerfile
}

check_report() {
	: "${REPORT_IMAGE:?set REPORT_IMAGE}" "${REPORT_VERSION:?set REPORT_VERSION}"
	work=$repo/.vulnreport
	host_work=$host_repo/.vulnreport
	rm -rf "$work"
	mkdir -p "$work"
	if ! docker image inspect "$REPORT_IMAGE" >/dev/null 2>&1; then
		docker pull -q "$REPORT_IMAGE" >/dev/null
	fi
	# Digest aus der Registry; ein nur lokal gebautes Image hat keinen, dann die Image-ID
	digest=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$REPORT_IMAGE" |
		sed -n 's/.*@//p' | head -n 1)
	if [ -z "$digest" ]; then
		digest=$(docker image inspect --format '{{.Id}}' "$REPORT_IMAGE")
	fi
	name=${REPORT_IMAGE%@*}
	case ${name##*/} in *:*) name=${name%:*} ;; esac

	# Image samt Basis (OS-Pakete) und Go-Binary; alle Schweregrade, auch ohne Korrektur
	docker run --rm \
		-v /var/run/docker.sock:/var/run/docker.sock \
		-v dh-trivycache:/root/.cache/trivy \
		-v "$host_work:/out" \
		"aquasec/trivy:$TRIVY_VERSION" \
		image --quiet --scanners vuln --format json --output /out/trivy.json "$REPORT_IMAGE"

	# govulncheck prüft das Binary aus dem Image: was es wirklich aufruft
	cid=$(docker create "$REPORT_IMAGE")
	docker cp -q "$cid:/usr/local/bin/domainhaven" "$host_work/domainhaven"
	docker rm "$cid" >/dev/null
	go_run sh -c "go run golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION -mode=binary -format json .vulnreport/domainhaven >.vulnreport/govulncheck.json"

	set -- -trivy .vulnreport/trivy.json -govulncheck .vulnreport/govulncheck.json \
		-version "$REPORT_VERSION" -image "$name" -digest "$digest" \
		-tool "trivy=$TRIVY_VERSION" -tool "govulncheck=$GOVULNCHECK_VERSION" \
		-o .vulnreport/vulnerabilities.json
	if [ -n "${REPORT_PREVIOUS:-}" ] && [ -f "$REPORT_PREVIOUS" ]; then
		cp "$REPORT_PREVIOUS" "$work/previous.json"
		set -- "$@" -previous .vulnreport/previous.json
	fi
	go_run go run ./cmd/vulnreport "$@"
	if [ -n "${REPORT_OUT:-}" ]; then
		cp "$work/vulnerabilities.json" "$REPORT_OUT"
	fi
}

run() {
	echo "==> $1"
	"check_$1"
}

if [ $# -eq 0 ]; then
	set -- fmt vet lint test js vuln
fi

for step in "$@"; do
	case $step in
	fmt | vet | lint | test | js | vuln | workflows | image | report) run "$step" ;;
	*)
		echo "unknown check: $step (fmt, vet, lint, test, js, vuln, workflows, image, report)" >&2
		exit 2
		;;
	esac
done
echo "==> all checks passed"
