#!/bin/sh
# Wertet ein Profil von "go test -coverprofile" aus: Abdeckung der
# Anweisungen je Paket und gesamt. Liegt die Gesamtabdeckung unter
# GO_COVERAGE_MIN, endet das Skript mit einem Fehler. In GitHub Actions
# kommt die Tabelle zusätzlich in die Zusammenfassung des Laufs.
#
# Aufruf: scripts/go-coverage.sh PROFIL   (braucht go im PATH)
set -eu

profile=${1:?usage: go-coverage.sh PROFILE}
# Untergrenze für die Gesamtabdeckung in Prozent, unter dem Stand vom
# 2026-12-17 (93,3 %); sie fängt einen deutlichen Rückgang ab, nicht jede
# Schwankung.
# Anheben, wenn die Abdeckung dauerhaft steigt (docs/checks.md).
min=${GO_COVERAGE_MIN:-90}

module=$(go list -m)
# Profilzeilen: datei.go:start,ende anweisungen treffer
table=$(awk -v module="$module" 'NR > 1 {
	split($1, loc, ":")
	pkg = loc[1]
	sub(/\/[^\/]*$/, "", pkg)
	if (pkg == module) pkg = "."
	else sub("^" module "/", "", pkg)
	total[pkg] += $2
	if ($3 > 0) covered[pkg] += $2
} END {
	for (p in total) printf "%s %.1f\n", p, (total[p] ? 100 * covered[p] / total[p] : 0)
}' "$profile" | sort)
overall=$(go tool cover -func="$profile" | awk '/^total:/ { sub(/%/, "", $NF); print $NF }')

echo "Go coverage by package (statements):"
printf '%s\n' "$table" | awk '{ printf "  %-28s %6.1f %%\n", $1, $2 }'
echo "Total: $overall % (minimum $min %)"

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### Go coverage: $overall %"
		echo
		echo "| Package | Statements covered |"
		echo "|---|---:|"
		printf '%s\n' "$table" | awk '{ printf "| `%s` | %.1f %% |\n", $1, $2 }'
	} >>"$GITHUB_STEP_SUMMARY"
fi

if awk -v a="$overall" -v b="$min" 'BEGIN { exit !(a < b) }'; then
	echo "::error::Go coverage $overall % is below the minimum of $min %" >&2
	exit 1
fi
