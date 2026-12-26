# Checks

Every change to DomainHaven goes through the same automated checks for code
quality and security. Most of them run through
[`scripts/check.sh`](../scripts/check.sh), which starts each tool in a
Docker image pinned by digest: the same command runs locally and in CI, and
nothing needs to be installed besides Docker.

## Run the checks locally

From the repository root (Git Bash on Windows works as well):

```sh
scripts/check.sh                    # fmt, vet, lint, test, js, biome, types, vuln, vendored
scripts/check.sh lint               # one check
scripts/check.sh workflows image    # several checks
```

| Check | Tool | What it finds |
|---|---|---|
| `fmt` | `gofmt` | Go code that is not formatted |
| `vet` | `go vet` | suspicious Go constructs |
| `lint` | [golangci-lint](https://golangci-lint.run/) with `gosec` | security problems (file permissions, weak cryptography, integer overflows), unclosed HTTP bodies, requests without a context, error handling, performance; configured in [`.golangci.yml`](../.golangci.yml) |
| `test` | `go test -race` | failing tests and data races; reports the statement coverage per package and fails below the minimum in [`scripts/go-coverage.sh`](../scripts/go-coverage.sh) |
| `js` | `node --test` | failing JavaScript tests, syntax errors in `web/`, less than 100 % coverage of `web/assets/js/core*.js` |
| `biome` | [Biome](https://biomejs.dev/) | lint findings, warnings included, and unformatted files among the scripts of the UI; configured in [`biome.jsonc`](../biome.jsonc) |
| `types` | `tsc --noEmit` with `checkJs` | type errors in `web/assets/js/`; configured in [`tsconfig.json`](../tsconfig.json) |
| `e2e` | [Playwright](https://playwright.dev/) | not in the default run: failing browser tests of the UI in Chromium, Firefox and WebKit, each state also checked with [axe-core](https://github.com/dequelabs/axe-core) against WCAG 2.2 AA, see [UI tooling](architecture.md#ui-tooling); `BROWSERS=firefox` picks one |
| `vuln` | [govulncheck](https://go.dev/doc/security/vuln/) | known vulnerabilities in the Go standard library and modules that the code actually calls |
| `vendored` | `sha256sum` | a file under `web/lib/` that differs from its checksum in `web/vendored.txt` or is not listed there (see [Embedded libraries](#embedded-libraries)) |
| `advisories` | [OSV](https://osv.dev/), GitHub API | published advisories for the library versions in `web/vendored.txt` that are not listed as known; needs network, not part of the default run |
| `workflows` | [actionlint](https://github.com/rhysd/actionlint), [zizmor](https://docs.zizmor.sh/) | mistakes and security problems in the GitHub Actions workflows and the Dependabot configuration |
| `container` | [hadolint](https://github.com/hadolint/hadolint), [Docker build checks](https://docs.docker.com/build/checks/), `docker compose config` | hadolint findings from `warning` upwards and build check warnings in the `Dockerfile`, errors in `compose.yaml`; not part of the default run |
| `image` | [Trivy](https://trivy.dev/) | fixable `CRITICAL` and `HIGH` vulnerabilities in the container image, serious misconfigurations in the `Dockerfile` |
| `sbom` | Trivy | not a check: writes the SBOM (SPDX) and the findings (SARIF) of a built image to `sbom/<arch>/`, as the release copies them into the image (see [Releases](releases.md#known-vulnerabilities-sbom-findings-and-vex)); takes `SBOM_IMAGE` |
| `rescan` | Trivy | not a check: scans the SBOM of a release again (`RESCAN_SBOM`, `RESCAN_NAME`), as the weekly workflow does |
| `fuzz` | `go test -fuzz` | not in the default run: fuzzes every fuzz target for `FUZZTIME` (default `30s`), see [Fuzzing](#fuzzing) |
| `browser` | `node --test` in Chrome | not in the default run: hostile Markdown through Showdown and DOMPurify as `markdown-pages.js` chains them, see [Sanitizer chain](#sanitizer-chain) |

`image` builds the image as `domainhaven:check` first. Trivy then reads the
image from a file (`docker save`, `trivy image --input`); it gets the
repository read-only and never the Docker socket. Set `GH_TOKEN` to let
zizmor also run the audits that query GitHub; without it, zizmor runs offline.

`sbom` and `rescan` are not part of the default run. With
`SBOM_IMAGE=domainhaven:check scripts/check.sh sbom` the SBOM and the findings
of a local image go to `sbom/<arch>/`. `image`, `sbom` and `rescan` pass
`vex/domainhaven.openvex.json` to Trivy, so what the maintainers judged "not
affected" is left out.

Findings that are accepted on purpose are excluded where they occur, with a
`//nolint:<linter> // reason` comment on that line, never for a whole file or
linter. Test files are exempt from `gosec`, `noctx`, `bodyclose`, `errcheck`
and `prealloc`.

Go tests that wait for a timer or for other goroutines run in a
[`testing/synctest`](https://pkg.go.dev/testing/synctest) bubble: its clock
is fake and jumps ahead as soon as every goroutine in the bubble waits, and
`synctest.Wait` returns once they all do. These tests need no real waiting
and do not depend on how busy the machine is; this covers the sync
schedule, the time limits of an account, the update check, the sign-in delay
and ntfy. Waiting on a network connection does not count as waiting in a
bubble, so tests that start a real server on a port, as in
`cmd/domainhaven`, poll with a deadline instead.

## What runs where

| Workflow | When | Checks |
|---|---|---|
| [CI](../.github/workflows/ci.yml) | every pull request and push to `main` | `gofmt`, `go vet`, golangci-lint, `go test -race` with Go coverage, JavaScript tests, Biome, the type check, the browser tests in three engines, the sanitizer chain in Chrome, checksums of the embedded libraries, govulncheck, actionlint and zizmor, hadolint, Docker build checks, `docker compose config`, image build, smoke test with a read-only root file system, Trivy on image and `Dockerfile`; on a push to `main` with code changes, rebuilds the image for comparison and publishes `edge` only after all of these passed and the binary matches the rebuild ([Releases](releases.md#edge-image)) |
| [CodeQL](../.github/workflows/codeql.yml) | pull requests that change Go, `web/` or workflows; pushes to `main`; Mondays | CodeQL for Go, JavaScript and the workflows, with the `security-extended` queries |
| [Security](../.github/workflows/security.yml) | Mondays, and by hand | actionlint and zizmor, Trivy on image and `Dockerfile`, govulncheck (also as SARIF for code scanning), advisories for the embedded libraries, fuzzing of the parsers (one minute per target), without any code change: new vulnerabilities appear without a commit; verifies the SBOM attestations of the last three releases, scans them again and uploads the result to code scanning; new fixable `HIGH` or `CRITICAL` findings fail the run |
| [Scorecard](../.github/workflows/scorecard.yml) | pushes to `main`, changes to branch protection, Mondays | [OpenSSF Scorecard](https://scorecard.dev/) for the repository's security practices |
| [Release](../.github/workflows/release.yml) | version tags | the CI checks (embedded libraries included), the `container` check and Trivy as a gate, in jobs with read access, before the image is pushed; each platform gets its SBOM and findings (Trivy, in a read-only job), which go into the image and, as attestation, into the registry; `scan.sarif` is attached to the release before it is published |

In CI, tests, lint, workflow checks and the image job run only when code,
the image or `compose.yaml` changed (the list of paths is in
[`.github/scripts/code-changed.sh`](../.github/scripts/code-changed.sh)).
For a change to documentation only, these jobs are reported as skipped, which
counts as passed. govulncheck runs on every change.

Trivy fails only on vulnerabilities that an update can fix: one without a fix
would otherwise block every build until upstream acts. All findings, fixed
or not, are uploaded to code scanning.

Jobs that start a check tool can only read. The SBOM and the findings are made in a job that can only read; the job that
pushes and signs the image receives them as an artifact, starts no scanner
and attaches the SBOM to the image.

## Embedded libraries

The UI ships markdown-pages.js together with Showdown, showdown-forms and
DOMPurify as plain copies under `web/lib/` (see
[Architecture](architecture.md#vendored-ui)). Dependabot and Trivy do not see
these files, so they have their own checks:

- [`web/vendored.txt`](../web/vendored.txt) records, for every file under
  `web/lib/`, its SHA-256 checksum, its source and its version. `UPSTREAM.md`
  is the only file not listed.
- `scripts/check.sh vendored` (part of the default run, in CI and before a
  release) fails when a file's checksum differs from the record, or when a
  file is missing from the record or from `web/lib/`. It needs no Docker.
- `.gitattributes` marks `web/lib/**` as `-text`: Git stores and checks out
  these files byte for byte, so line endings never differ from upstream and
  the checksums are the same on every operating system.
- `scripts/check.sh advisories` looks up the published advisories for every
  source and version in the record: [OSV](https://osv.dev/) for `npm:`
  packages (it includes the GitHub advisories for npm), the repository's
  published security advisories on GitHub for `github:` sources. The
  [Security](../.github/workflows/security.yml) workflow runs it every
  Monday. A new advisory only fails that run; nothing is opened or posted.
  Advisories that were checked and are accepted for now are listed as
  `known <ID>` in the record, so they do not fail every week; the run notes
  a `known` entry that is no longer reported.

To update a library: copy the new upstream files unchanged, then update the
checksums and versions in `web/vendored.txt` (`sha256sum` prints them) and
the upstream commit in `web/lib/markdown-pages/UPSTREAM.md`.

## Coverage

`test` writes a coverage profile and
[`scripts/go-coverage.sh`](../scripts/go-coverage.sh) prints the share of
statements covered per package and in total. In CI the table also appears
in the summary of the run. The check fails when the total drops below the
minimum set in that script (90 %); the minimum sits below the current
value, so it catches a clear drop and not every small change. Raise it when
the coverage has grown for good. The JavaScript tests keep their own rule:
100 % of `web/assets/js/core*.js`.

## Benchmarks

The paths that grow with the portfolio have benchmarks with 100 and 1,000
generated domains: the pages (`render`), the domain list `GET /api/domains`
(`httpapi`), the JSON file (`store`), the calendar feed (`calendar`) and the
change history (`sync`). They are not part of the checks; run them before and
after a change to one of these paths, on an otherwise idle machine:

```bash
docker run --rm -v "$PWD:/src" -v dh-gocache:/root/.cache/go-build -v dh-gomod:/go/pkg/mod -w /src golang:1.27 go test -run '^$' -bench . ./...
```

In Git Bash on Windows, set `MSYS_NO_PATHCONV=1` and use `$(pwd -W)` instead
of `$PWD`.

## Tests in parallel

Tests call `t.Parallel()`. A package in which tests change something the whole
process shares, such as an environment variable (`t.Setenv`), the working
directory or a package variable, runs its tests one after another. This is the
case for `cmd/domainhaven`, where tests point the path of the image scan to
files of their own.

## Fuzzing

Fuzz tests feed random input to the code that handles text from outside:

| Target | Package | What it checks |
|---|---|---|
| `FuzzText` | `render` | escaped text contains only letters, digits, spaces and numeric entities and decodes back to the input without control characters |
| `FuzzEscapeText` | `calendar` | an iCalendar text value never leaves its line, stays within 75 octets per folded line and unescapes back to the input |
| `FuzzToASCII`, `FuzzToUnicode`, `FuzzPunycode` | `domainname` | an accepted domain name is canonical, both forms lead back to the same name, punycode round-trips |
| `FuzzParse`, `FuzzParseBootstrap` | `rdap` | RDAP answers and the IANA bootstrap file yield only clean, bounded values and HTTPS servers |
| `FuzzParseResponses` | `registrar/inwx`, `registrar/ionos`, `registrar/ovhcloud` | registrar answers yield only valid ASCII domain names, dates from 1985 on in UTC, normalised amounts and clean status texts |

`go test` in every run, in CI as well, runs the seeds of each target and
every input saved under `testdata/fuzz/` of the package. Real fuzzing runs
with `scripts/check.sh fuzz` (each target for `FUZZTIME`, default `30s`,
with `FUZZ_PARALLEL` workers, default 4) and every Monday in the
[*Security* workflow](../.github/workflows/security.yml), one minute per
target. An input that breaks a target is written to `testdata/fuzz/` of its
package (in the weekly run it is attached to the run as an artefact). Fix
the cause and commit the input, so that it runs with every test from then
on.

## Sanitizer chain

The UI turns Markdown into HTML with Showdown and cleans the result with
DOMPurify before it reaches the page (`markdown-pages.js`). Generated pages
already escape every value from registrars and RDAP (`FuzzText` above);
DOMPurify is the second line of defence. The test in
[`web/tests/browser/`](../web/tests/browser/) sends hostile Markdown through
exactly this chain in Chrome without a window: script tags, event handlers,
`javascript:` and `data:` links, SVG and MathML tricks that are known to
mutate when parsed again, and attempts through the extensions for tables,
footnotes, forms and heading ids. It fails when a payload runs, when the
result contains a dangerous tag or attribute, or when ordinary Markdown such
as links, emphasis and heading ids gets lost. So an update of the embedded
libraries cannot weaken the chain unnoticed.

DOMPurify needs a real browser DOM, so this test does not run with the
other JavaScript tests. In CI it uses the Chrome of the runner; locally
`scripts/check.sh browser` starts it in the Puppeteer image, which brings
Node.js and Chrome. To run it with another Chrome or Chromium, set
`CHROME_BIN`:

```sh
CHROME_BIN=/usr/bin/chromium node --test 'web/tests/browser/*.test.mjs'
```

## Results

Findings of CodeQL, zizmor, Trivy and Scorecard are uploaded as SARIF to the
repository's code scanning alerts (*Security* tab) for runs on `main` and
the weekly runs. In pull requests the findings show up in the job log;
CodeQL also annotates the changed lines. The Trivy gate of a release only
passes or fails; the same code was scanned on `main` before.

## Branch protection and repository settings

`main` accepts changes only through pull requests. A pull request can be
merged when the CI checks have passed; commits on `main` must be signed, and
`main` cannot be force-pushed or deleted. Secret scanning with push
protection, Dependabot security updates and private vulnerability reporting
are enabled. How to report a vulnerability: [SECURITY.md](../SECURITY.md).

## Updating the tools

Every tool runs in an image that is pinned by tag and digest:

- golangci-lint, Node.js, actionlint, zizmor, hadolint, Trivy and Chrome (the
  Puppeteer image for the sanitizer chain): one `FROM` line each
  in [`scripts/tools.Dockerfile`](../scripts/tools.Dockerfile). The file is
  never built; `check.sh` reads the image from the line whose stage name
  (after `AS`) is the tool, and stops when a line has no digest.
- Go: the image of the build stage in the [`Dockerfile`](../Dockerfile), so
  the checks use the Go version the image is built with.

Dependabot proposes updates for the GitHub Actions, the base images in the
`Dockerfile`, the tool images in `scripts/tools.Dockerfile` and Go modules,
each at the earliest seven days after their release; security updates come
at once. A pull request for a tool image changes tag and digest together.

govulncheck is a Go module and not an image: its version is pinned at the
top of [`scripts/check.sh`](../scripts/check.sh) and in the CI and release
workflows, and is updated by hand.
