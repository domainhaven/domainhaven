#!/bin/sh
# Startet ein Image wie im Betrieb (read-only, ohne Capabilities) mit den
# Beispieldaten und prüft Healthcheck, Basic Auth und eine gerenderte Seite.
# Aufruf: smoke-test.sh IMAGE   (läuft im Runner, Container heißt "dh")
set -eu

image="$1"
data="$(mktemp -d)"
cp examples/preview/config.json examples/preview/domains.json "$data/"
# Der Container läuft als 65532 und schreibt Seiten und Cache nach /data
sudo chown -R 65532:65532 "$data"
docker run -d --name dh --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:8080:8080 -v "$data:/data" \
  -e DOMAINHAVEN_AUTH_USER=ci -e DOMAINHAVEN_AUTH_PASSWORD=ci-only-password \
  "$image" serve -no-sync
for _ in $(seq 1 30); do
  curl -fsS http://127.0.0.1:8080/healthz && break
  sleep 1
done
curl -fsS http://127.0.0.1:8080/healthz
docker exec dh /usr/local/bin/domainhaven healthcheck
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/)" = 401
curl -fsS -u ci:ci-only-password http://127.0.0.1:8080/ | grep -q '<main id="main">'
curl -fsS -u ci:ci-only-password http://127.0.0.1:8080/pages/overview.md | grep -q 'example'
