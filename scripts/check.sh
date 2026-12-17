#!/bin/sh
# Führt die Prüfungen in Docker aus, ohne lokales Go oder Node.js. CI ruft
# dasselbe Skript auf: lokal grün heißt in CI grün.
#
#   scripts/check.sh            die Code-Prüfungen in dieser Reihenfolge:
#   scripts/check.sh fmt        gofmt
#   scripts/check.sh vet        go vet
#   scripts/check.sh lint       golangci-lint mit gosec (.golangci.yml)
#   scripts/check.sh test       go test -race mit Messung der Abdeckung
#                               (scripts/go-coverage.sh)
#   scripts/check.sh js         JavaScript-Tests (node --test, 100 % core.js)
#   scripts/check.sh vuln       govulncheck
#   scripts/check.sh vendored   Prüfsummen der Bibliotheken unter web/lib/
#                               gegen web/vendored.txt (ohne Docker)
#
#   scripts/check.sh advisories Sicherheitsmeldungen zu den Bibliotheken in
#                               web/vendored.txt (OSV, GitHub; braucht Netz)
#   scripts/check.sh workflows  actionlint und zizmor auf .github/
#   scripts/check.sh image      Image bauen, Image und Dockerfile mit Trivy
#                               prüfen
#   scripts/check.sh report     vulnerabilities.json für ein Release-Image
#                               (Trivy und govulncheck, docs/releases.md)
#   scripts/check.sh fuzz       jedes Fuzz-Ziel FUZZTIME lang (Standard 30s)
#   scripts/check.sh browser    Kette Showdown → DOMPurify in Chrome
#                               (web/tests/browser/)
#
# Läuft aus jedem Verzeichnis, auch in Git Bash unter Windows. Mit GH_TOKEN
# macht zizmor auch die Online-Prüfungen, und advisories fragt GitHub mit
# höherem Limit ab. Mit CHECK_SARIF_DIR (CI) schreiben
# workflows und image zusätzlich SARIF-Berichte für Code Scanning dorthin.
# Mit CHECK_IMAGE_BUILT=1 prüft image ein schon gebautes CHECK_IMAGE, statt
# selbst zu bauen (CI baut mit Buildx und lädt das Image vorher).
#
# report braucht REPORT_IMAGE (Image mit Tag oder Digest; fehlt es lokal,
# wird es geholt) und REPORT_VERSION (ohne v). Optional: REPORT_PREVIOUS,
# die bisherige Datei (generated_at bleibt, wenn die Funde gleich sind), und
# REPORT_OUT, wohin die Datei kommt (sonst .vulnreport/ im Repository).
set -eu

# govulncheck ist ein Go-Modul (go run), geprüft über die Checksummen-Datenbank
# von Go. Dependabot sieht die Version nicht; von Hand aktualisieren, auch in
# ci.yml und release.yml (docs/checks.md).
GOVULNCHECK_VERSION=v1.10.0

CHECK_IMAGE=${CHECK_IMAGE:-domainhaven:check}

# Git Bash soll Container-Pfade wie /src nicht umschreiben
export MSYS_NO_PATHCONV=1

repo=$(cd "$(dirname "$0")/.." && pwd)
# Docker Desktop unter Windows braucht C:/... statt /c/...
host_repo=$(cd "$repo" && { pwd -W 2>/dev/null || pwd; })

# from_image <Datei> <Stufe>: das Image der Zeile "FROM … AS <Stufe>". Ein
# Image ohne Digest ist ein Fehler: ein Tag allein kann jederzeit auf ein
# anderes Image zeigen.
from_image() {
	image=$(awk -v stage="$2" '{ sub(/\r$/, "") }
		$1 == "FROM" && $(NF - 1) == "AS" && $NF == stage { print $(NF - 2) }' "$repo/$1")
	case $image in
	*@sha256:*) echo "$image" ;;
	*)
		echo "$1: no image pinned by digest for stage \"$2\"" >&2
		return 1
		;;
	esac
}

# Werkzeug-Images mit Tag und Digest aus scripts/tools.Dockerfile; Dependabot
# aktualisiert sie dort.
GOLANGCI_LINT_IMAGE=$(from_image scripts/tools.Dockerfile golangci-lint)
NODE_IMAGE=$(from_image scripts/tools.Dockerfile node)
ACTIONLINT_IMAGE=$(from_image scripts/tools.Dockerfile actionlint)
ZIZMOR_IMAGE=$(from_image scripts/tools.Dockerfile zizmor)
TRIVY_IMAGE=$(from_image scripts/tools.Dockerfile trivy)
CHROME_IMAGE=$(from_image scripts/tools.Dockerfile chrome)
# Dasselbe Go-Image, mit dem das Dockerfile baut. Debian statt Alpine: der
# Race-Detektor braucht cgo und gcc
go_image=$(from_image Dockerfile build)

# Trivy-Version für vulnerabilities.json: der Tag zwischen Name und Digest
trivy_version=${TRIVY_IMAGE%@*}
trivy_version=${trivy_version##*:}

# Arbeitsverzeichnis für die Scans: das Image als Datei und die Zwischenstände
# von report. Steht in .gitignore und .dockerignore.
work=$repo/.vulnreport
host_work=$host_repo/.vulnreport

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
		"$GOLANGCI_LINT_IMAGE" \
		golangci-lint run ./...
}

check_test() {
	# Das Profil liegt im Arbeitsverzeichnis, das nicht ins Repository gehört
	go_run sh -c "mkdir -p .vulnreport && go test -race -covermode=atomic -coverprofile=.vulnreport/coverage.out ./... && scripts/go-coverage.sh .vulnreport/coverage.out"
}

# Jedes Fuzz-Ziel (func FuzzX in *_test.go) einzeln, FUZZTIME lang. go test
# kann nur ein Ziel je Aufruf fuzzen. Ein Fund landet als Eingabe unter
# testdata/fuzz/ des Pakets und läuft ab dann mit jedem go test.
check_fuzz() {
	go_run sh -c 'set -e
		grep -rl --include="*_test.go" "^func Fuzz" . | sort | while read -r file; do
			for target in $(sed -n "s/^func \(Fuzz[A-Za-z0-9_]*\)(.*/\1/p" "$file"); do
				echo "--> $(dirname "$file") $target"
				go test -run "^$" -fuzz "^$target\$" -fuzztime "$1" -parallel "$2" "$(dirname "$file")"
			done
		done' fuzz "${FUZZTIME:-30s}" "${FUZZ_PARALLEL:-4}"
}

check_js() {
	# Tests, node --check für jede .js-Datei unter web/ und volle Abdeckung von core.js
	docker run --rm -v "$host_repo:/src" -w /src "$NODE_IMAGE" \
		node --test --experimental-test-coverage \
		--test-coverage-include=web/assets/js/core.js \
		--test-coverage-lines=100 --test-coverage-branches=100 --test-coverage-functions=100 \
		'web/tests/*.test.mjs'
}

# Showdown → DOMPurify mit feindlichem Markdown in Chrome (ohne Fenster).
# DOMPurify braucht ein echtes DOM; das Image bringt Node und Chrome mit.
# --no-sandbox im Test, weil Chrome im Container keine eigene Sandbox
# aufbauen kann; die Seite ist die eigene Testseite.
check_browser() {
	docker run --rm -v "$host_repo:/src:ro" -w /src --entrypoint sh "$CHROME_IMAGE" -c \
		'CHROME_BIN=$(ls -d /home/pptruser/.cache/puppeteer/chrome/*/chrome-linux64/chrome | head -n 1) \
		node --test "web/tests/browser/*.test.mjs"'
}

check_vuln() {
	go_run go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" ./...
}

check_workflows() {
	docker run --rm -v "$host_repo:/src" -w /src \
		"$ACTIONLINT_IMAGE" -color
	# Ohne Token überspringt zizmor die Prüfungen, die GitHub abfragen
	if [ -n "${GH_TOKEN:-}" ]; then
		set -- -e GH_TOKEN "$ZIZMOR_IMAGE"
	else
		set -- "$ZIZMOR_IMAGE" --offline
	fi
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		docker run --rm -v "$host_repo:/src" -w /src "$@" \
			--min-severity low --format sarif .github \
			>"$CHECK_SARIF_DIR/zizmor.sarif" || true
	fi
	docker run --rm -v "$host_repo:/src" -w /src "$@" \
		--min-severity low .github
}

# save_image <Image>: legt das Image als Datei ins Arbeitsverzeichnis. Trivy
# liest es von dort (trivy image --input) und bekommt den Docker-Socket nicht:
# der Scanner sieht nur das Repository (nur lesend), die Datei und seinen
# Cache.
save_image() {
	mkdir -p "$work"
	docker save -o "$host_work/image.tar" "$1"
}

trivy() {
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		set -- -v "$CHECK_SARIF_DIR:/out" "$TRIVY_IMAGE" "$@"
	else
		set -- "$TRIVY_IMAGE" "$@"
	fi
	docker run --rm \
		-v "$host_repo:/src:ro" \
		-v dh-trivycache:/root/.cache/trivy \
		"$@"
}

check_image() {
	if [ "${CHECK_IMAGE_BUILT:-}" != 1 ]; then
		docker build -q -t "$CHECK_IMAGE" "$host_repo" >/dev/null
	fi
	save_image "$CHECK_IMAGE"
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		trivy image --scanners vuln --ignore-unfixed --format sarif --output /out/trivy-image.sarif \
			--input /src/.vulnreport/image.tar
	fi
	# Nur, was ein Update beheben kann; ungefixte CVEs würden dauerhaft blockieren
	trivy image --scanners vuln --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 \
		--input /src/.vulnreport/image.tar
	trivy config --severity CRITICAL,HIGH --exit-code 1 /src/Dockerfile
	rm -f "$work/image.tar"
}

check_report() {
	: "${REPORT_IMAGE:?set REPORT_IMAGE}" "${REPORT_VERSION:?set REPORT_VERSION}"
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
	save_image "$REPORT_IMAGE"
	docker run --rm \
		-v dh-trivycache:/root/.cache/trivy \
		-v "$host_work:/out" \
		"$TRIVY_IMAGE" \
		image --quiet --scanners vuln --format json --output /out/trivy.json --input /out/image.tar
	rm -f "$work/image.tar"

	# govulncheck prüft das Binary aus dem Image: was es wirklich aufruft
	cid=$(docker create "$REPORT_IMAGE")
	docker cp -q "$cid:/usr/local/bin/domainhaven" "$host_work/domainhaven"
	docker rm "$cid" >/dev/null
	go_run sh -c "go run golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION -mode=binary -format json .vulnreport/domainhaven >.vulnreport/govulncheck.json"

	set -- -trivy .vulnreport/trivy.json -govulncheck .vulnreport/govulncheck.json \
		-version "$REPORT_VERSION" -image "$name" -digest "$digest" \
		-tool "trivy=$trivy_version" -tool "govulncheck=$GOVULNCHECK_VERSION" \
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

# Jede Datei unter web/lib/ (außer UPSTREAM.md) steht mit ihrer Prüfsumme in
# web/vendored.txt, und zu jedem Eintrag dort gibt es die Datei. Braucht
# kein Docker: sha256sum (Linux, Git Bash) oder shasum (macOS).
check_vendored() {
	list=$repo/web/vendored.txt
	entries=$(awk '{ sub(/\r$/, "") } !/^#/ && NF && $1 != "known"' "$list")
	listed=$(printf '%s\n' "$entries" | awk '{ print "web/" $1 }' | sort)
	present=$(cd "$repo" && find web/lib -type f ! -name UPSTREAM.md | sort)
	if [ "$listed" != "$present" ]; then
		echo "Files under web/lib/ and in web/vendored.txt differ:" >&2
		printf '%s\n%s\n' "$listed" "$present" | sort | uniq -u >&2
		return 1
	fi
	if command -v sha256sum >/dev/null 2>&1; then
		set -- sha256sum
	else
		set -- shasum -a 256
	fi
	if ! printf '%s\n' "$entries" | awk '{ print $2 "  web/" $1 }' | (cd "$repo" && "$@" -c --quiet -); then
		echo "A file under web/lib/ does not match web/vendored.txt (docs/checks.md#embedded-libraries)." >&2
		return 1
	fi
	echo "$(printf '%s\n' "$listed" | wc -l | tr -d ' ') files match web/vendored.txt"
}

# Fragt OSV und GitHub nach Meldungen zu den Versionen in web/vendored.txt;
# eine unbekannte Meldung lässt die Prüfung scheitern, sonst nichts.
check_advisories() {
	if [ -n "${GH_TOKEN:-}" ]; then
		set -- -e GH_TOKEN
	fi
	docker run --rm "$@" -v "$host_repo:/src:ro" -w /src "$NODE_IMAGE" \
		node scripts/vendored-advisories.mjs web/vendored.txt
}

run() {
	echo "==> $1"
	"check_$1"
}

if [ $# -eq 0 ]; then
	set -- fmt vet lint test js vuln vendored
fi

for step in "$@"; do
	case $step in
	fmt | vet | lint | test | js | vuln | vendored | advisories | workflows | image | report | fuzz | browser) run "$step" ;;
	*)
		echo "unknown check: $step (fmt, vet, lint, test, js, vuln, vendored, advisories, workflows, image, report, fuzz, browser)" >&2
		exit 2
		;;
	esac
done
echo "==> all checks passed"
