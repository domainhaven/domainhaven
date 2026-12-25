#!/bin/sh
# Startet das von check.sh gebaute Programm mit einer frischen Kopie der
# Beispieldaten: ohne Anmeldung, ohne Sync und ohne RDAP, also ohne Netz.
set -eu
data=$(mktemp -d)
cp examples/preview/domains.json examples/preview/contacts.json "$data/"
sed 's/"rdap_enabled": *true/"rdap_enabled": false/' examples/preview/config.json >"$data/config.json"
export DOMAINHAVEN_AUTH=none DOMAINHAVEN_DATA_DIR="$data"
exec .checkwork/e2e/domainhaven serve -no-sync
