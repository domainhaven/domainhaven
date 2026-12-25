# Werkzeug-Images für scripts/check.sh, lokal wie in CI. Diese Datei wird nie
# gebaut: check.sh liest nur die FROM-Zeilen und findet ein Image über den
# Namen hinter AS. Jede Zeile nennt Tag und Digest; ohne Digest bricht
# check.sh ab. Dependabot hält beide aktuell (.github/dependabot.yml,
# docs/checks.md).
#
# Das Go-Image steht nicht hier: check.sh nimmt das der Build-Stufe im
# Dockerfile. govulncheck ist ein Go-Modul, seine Version steht in check.sh.
FROM docker.io/golangci/golangci-lint:v2.16.0@sha256:8e228091f8898f4c47250baee41ec2a45efe3a4e8d34872a3d041b05ce86ff93 AS golangci-lint
FROM docker.io/library/node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS node
# Chromium, Firefox und WebKit für die Browser-Tests (check.sh e2e); die Version
# muss zu @playwright/test in package.json passen, check.sh prüft das
FROM mcr.microsoft.com/playwright:v1.66.1-noble@sha256:6e51ecafc37cbc4a35e851b5610767561f89e7f0de7d2e91032b74a24f854199 AS playwright
FROM docker.io/rhysd/actionlint:1.7.12@sha256:b1934ee5f1c509618f2508e6eb47ee0d3520686341fec936f3b79331f9315667 AS actionlint
FROM ghcr.io/zizmorcore/zizmor:1.33.1@sha256:ecd3ffe6158de1322e05a044ed43749bee12b1dccb7e1a7859bc6ac4b2a1c516 AS zizmor
FROM docker.io/hadolint/hadolint:v2.17.0@sha256:fcfb13bca1f605f3eb57d6afe57feb3451d1d4cbdfee1d3bdeeb3e7275b0f569 AS hadolint
FROM docker.io/aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36 AS trivy
# Node und Chrome für den Browser-Test der Kette Showdown → DOMPurify
# (check.sh browser); das Image des Puppeteer-Projekts, Puppeteer selbst wird
# nicht benutzt
FROM ghcr.io/puppeteer/puppeteer:26.3.0@sha256:a17db30d6972c4bfb849c04a6be562f0695cf8d907fe4e5e848bc768236020a4 AS chrome
