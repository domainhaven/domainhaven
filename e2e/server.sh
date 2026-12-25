#!/bin/sh
# Startet das von check.sh gebaute Programm mit einer frischen Kopie der
# Beispieldaten: ohne Anmeldung, ohne Sync und ohne RDAP, also ohne Netz.
set -eu
data=$(mktemp -d)
cp examples/preview/contacts.json "$data/"
# Dazu ein nicht mehr konfiguriertes Konto mit zwei Domains, für den Knopf,
# der sie alle archiviert
old='"account":"old-demo","source":"registrar","fetched_at":"2026-11-01T06:00:00Z"'
sed -e "s/^  \"domains\": \[/&{\"name\":\"old-one.example\",$old},{\"name\":\"old-two.example\",$old},/" \
	-e 's/^  "accounts": \[/&{"id":"old-demo","adapter":"inwx","label":"Old (demo)","error":"not configured","not_configured":true,"domains":2},/' \
	examples/preview/domains.json >"$data/domains.json"
sed 's/"rdap_enabled": *true/"rdap_enabled": false/' examples/preview/config.json >"$data/config.json"
export DOMAINHAVEN_AUTH=none DOMAINHAVEN_DATA_DIR="$data"
exec .checkwork/e2e/domainhaven serve -no-sync
