#!/bin/sh
# Führt die Prüfungen in Docker aus, ohne lokales Go oder Node.js. CI ruft
# dasselbe Skript auf: lokal grün heißt in CI grün.
#
#   scripts/check.sh            die Code-Prüfungen (fmt vet lint test js biome
#                               types vuln vendored):
#   scripts/check.sh fmt        gofmt
#   scripts/check.sh vet        go vet
#   scripts/check.sh lint       golangci-lint mit gosec (.golangci.yml)
#   scripts/check.sh test       go test -race mit Messung der Abdeckung
#                               (scripts/go-coverage.sh)
#   scripts/check.sh js         JavaScript-Tests (node --test, 100 % core*.js)
#   scripts/check.sh biome      Biome: Linter und Formatter (biome.jsonc)
#   scripts/check.sh types      Typprüfung der Skripte der Oberfläche (tsc,
#                               tsconfig.json)
#   scripts/check.sh vuln       govulncheck
#   scripts/check.sh vendored   Prüfsummen der Bibliotheken unter web/lib/
#                               gegen web/vendored.txt (ohne Docker)
#
#   scripts/check.sh advisories Sicherheitsmeldungen zu den Bibliotheken in
#                               web/vendored.txt (OSV, GitHub; braucht Netz)
#   scripts/check.sh workflows  actionlint und zizmor auf .github/
#   scripts/check.sh container  Dockerfile mit hadolint und docker build --check,
#                               compose.yaml mit docker compose config
#   scripts/check.sh image      Image bauen, Image und Dockerfile mit Trivy
#                               prüfen
#   scripts/check.sh sbom       SBOM (Trivy) und Funde (Trivy, SARIF) eines
#                               gebauten Images nach sbom/<arch>/, wie CI sie
#                               ins Image kopiert (docs/releases.md)
#   scripts/check.sh rescan     SBOM eines Releases neu scannen (Trivy, SARIF)
#   scripts/check.sh fuzz       jedes Fuzz-Ziel FUZZTIME lang (Standard 30s)
#   scripts/check.sh e2e        Playwright-Tests der Oberfläche (e2e/) in
#                               Chromium, Firefox und WebKit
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
# sbom nimmt CHECK_IMAGE (oder SBOM_IMAGE) und legt die Dateien für die
# Plattform des Images ab: sbom/<arch>/domainhaven.spdx.json und scan.sarif.
# rescan braucht RESCAN_SBOM (Pfad im Repository) und RESCAN_NAME; der Bericht
# geht nach CHECK_SARIF_DIR/trivy-sbom-<RESCAN_NAME>.sarif, und HIGH oder
# CRITICAL mit Korrektur lassen den Schritt scheitern.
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
PLAYWRIGHT_IMAGE=$(from_image scripts/tools.Dockerfile playwright)
ACTIONLINT_IMAGE=$(from_image scripts/tools.Dockerfile actionlint)
ZIZMOR_IMAGE=$(from_image scripts/tools.Dockerfile zizmor)
HADOLINT_IMAGE=$(from_image scripts/tools.Dockerfile hadolint)
TRIVY_IMAGE=$(from_image scripts/tools.Dockerfile trivy)
CHROME_IMAGE=$(from_image scripts/tools.Dockerfile chrome)
# Dasselbe Go-Image, mit dem das Dockerfile baut. Debian statt Alpine: der
# Race-Detektor braucht cgo und gcc
go_image=$(from_image Dockerfile build)

# Arbeitsverzeichnis: das Image als Datei und Zwischenstände. Steht in .gitignore und .dockerignore.
work=$repo/.checkwork
host_work=$host_repo/.checkwork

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
	go_run sh -c "mkdir -p .checkwork && go test -race -covermode=atomic -coverprofile=.checkwork/coverage.out ./... && scripts/go-coverage.sh .checkwork/coverage.out"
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
	# Tests, node --check für jede .js-Datei unter web/ und volle Abdeckung von core*.js
	docker run --rm -v "$host_repo:/src" -w /src "$NODE_IMAGE" \
		node --test --experimental-test-coverage \
		--test-coverage-include='web/assets/js/core*.js' \
		--test-coverage-lines=100 --test-coverage-branches=100 --test-coverage-functions=100 \
		'web/tests/*.test.mjs'
}

# npm_run <Image> <Volume> <Befehl>: die Werkzeuge aus package-lock.json
# (exakte Versionen mit Prüfsummen) im Image installieren und den Befehl
# ausführen. node_modules liegt in einem Volume, getrennt je Image, weil
# Alpine und Debian verschiedene Binärpakete brauchen.
npm_run() {
	image=$1 volume=$2
	shift 2
	docker run --rm --ipc=host ${CI:+-e CI} \
		-v "$host_repo:/src" \
		-v "$volume:/src/node_modules" \
		-v dh-npmcache:/root/.npm \
		-w /src "$image" sh -c "npm ci --ignore-scripts --no-audit --no-fund --loglevel=error >/dev/null && $1"
}

check_biome() {
	npm_run "$NODE_IMAGE" dh-nodemodules "npx biome ci --error-on-warnings"
}

check_types() {
	npm_run "$NODE_IMAGE" dh-nodemodules "npx tsc -p tsconfig.json"
}

# Playwright gegen das Programm mit den Beispieldaten (e2e/server.sh). Je
# Browser ein eigener Lauf und damit eine frische Instanz. BROWSERS wählt aus.
check_e2e() {
	tag=${PLAYWRIGHT_IMAGE%@*}
	version=${tag##*:v}
	version=${version%-*}
	if ! grep -q "\"@playwright/test\": \"$version\"" "$repo/package.json"; then
		echo "Playwright image ($version) and @playwright/test in package.json differ; update both together." >&2
		return 1
	fi
	# Ohne VCS-Stempel: in CI gehört der Checkout nicht dem Benutzer des
	# Containers, und git verweigert dort die Auskunft
	go_run env CGO_ENABLED=0 go build -buildvcs=false -o .checkwork/e2e/domainhaven ./cmd/domainhaven
	npm_run "$PLAYWRIGHT_IMAGE" dh-nodemodules-playwright \
		"rc=0; for b in ${BROWSERS:-chromium firefox webkit}; do echo \"== \$b\"; npx playwright test -c e2e/playwright.config.mjs --project=\$b || rc=1; done; exit \$rc"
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
	# Mit CHECK_SARIF_DIR zusätzlich SARIF für Code Scanning (nur erreichbarer Code);
	# govulncheck endet mit -format sarif immer mit 0
	if [ -n "${CHECK_SARIF_DIR:-}" ]; then
		go_run go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" -format sarif ./... \
			>"$CHECK_SARIF_DIR/govulncheck.sarif"
	fi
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

# Dockerfile und compose.yaml, ohne ein Image zu bauen. hadolint scheitert ab
# "warning", die Build-Checks bei jedem Verstoß. compose config braucht nur eine
# Version (Pflichtvariable); die Secret-Dateien müssen dafür nicht existieren.
check_container() {
	docker run --rm -v "$host_repo:/src:ro" -w /src "$HADOLINT_IMAGE" \
		hadolint --failure-threshold warning Dockerfile
	docker build --check "$host_repo"
	DOMAINHAVEN_VERSION=0.0.0 docker compose -f "$host_repo/compose.yaml" config --quiet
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
		trivy image --scanners vuln --ignore-unfixed --vex /src/vex/domainhaven.openvex.json --format sarif --output /out/trivy-image.sarif \
			--input /src/.checkwork/image.tar
	fi
	# Nur, was ein Update beheben kann; ungefixte CVEs würden dauerhaft blockieren
	trivy image --scanners vuln --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 \
		--vex /src/vex/domainhaven.openvex.json \
		--input /src/.checkwork/image.tar
	trivy config --severity CRITICAL,HIGH --exit-code 1 /src/Dockerfile
	rm -f "$work/image.tar"
}

# sbom [Image]: SBOM (SPDX, Trivy) und Funde (SARIF, Trivy) eines gebauten
# Images, abgelegt unter sbom/<arch>/ für die Plattform des Images. Das
# Dockerfile kopiert sie als letzte Schicht ins Image (COPY sbom/<arch>/*).
# Beide Werkzeuge lesen das Image als Datei, ohne Docker-Socket. Trivy nimmt
# die VEX-Datei aus dem Repository, so fehlen die Funde, die ein Mensch als
# "nicht betroffen" bewertet hat. Auch ohne Korrektur: LOW bis CRITICAL,
# die Instanz zeigt, was beim Build bekannt war.
check_sbom() {
	image=${SBOM_IMAGE:-$CHECK_IMAGE}
	arch=$(docker image inspect --format '{{.Architecture}}' "$image")
	rm -rf "$repo/sbom/$arch"
	mkdir -p "$repo/sbom/$arch"
	save_image "$image"
	# Trivy erzeugt die SBOM selbst: aus Syfts SPDX erkennt trivy sbom das
	# Betriebssystem nicht und fände nichts
	docker run --rm \
		-v "$host_work:/in:ro" -v "$host_repo/sbom/$arch:/out" \
		-v dh-trivycache:/root/.cache/trivy \
		"$TRIVY_IMAGE" image --quiet --format spdx-json --input /in/image.tar \
		--output /out/domainhaven.spdx.json
	docker run --rm \
		-v "$host_repo/vex:/vex:ro" -v "$host_repo/sbom/$arch:/out" \
		-v dh-trivycache:/root/.cache/trivy \
		"$TRIVY_IMAGE" sbom --quiet --vex /vex/domainhaven.openvex.json \
		--format sarif --output /out/scan.sarif /out/domainhaven.spdx.json
	rm -f "$work/image.tar"
	echo "sbom/$arch: $(ls "$repo/sbom/$arch" | tr '\n' ' ')"
}

# rescan: neuer Scan einer SBOM (RESCAN_SBOM, Pfad im Repository) gegen die
# aktuelle Trivy-Datenbank. Der Bericht (SARIF, Code Scanning) geht nach
# CHECK_SARIF_DIR; behebbare CRITICAL/HIGH lassen den Schritt scheitern, nach
# dem Bericht.
check_rescan() {
	: "${RESCAN_SBOM:?set RESCAN_SBOM}" "${RESCAN_NAME:?set RESCAN_NAME}" "${CHECK_SARIF_DIR:?set CHECK_SARIF_DIR}"
	vex=/src/vex/domainhaven.openvex.json
	trivy sbom --quiet --vex "$vex" --format sarif --output "/out/trivy-sbom-$RESCAN_NAME.sarif" "/src/$RESCAN_SBOM"
	trivy sbom --quiet --vex "$vex" --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 "/src/$RESCAN_SBOM"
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
	set -- fmt vet lint test js biome types vuln vendored
fi

for step in "$@"; do
	case $step in
	fmt | vet | lint | test | js | biome | types | e2e | vuln | vendored | advisories | workflows | container | image | sbom | rescan | fuzz | browser) run "$step" ;;
	*)
		echo "unknown check: $step (fmt, vet, lint, test, js, biome, types, e2e, vuln, vendored, advisories, workflows, container, image, sbom, rescan, fuzz, browser)" >&2
		exit 2
		;;
	esac
done
echo "==> all checks passed"
