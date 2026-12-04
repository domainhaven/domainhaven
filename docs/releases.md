# Releases

DomainHaven is released in versions. A version is a Git tag; the tag, the
milestone, the GitHub release and the container image all carry the same
number.

```
merged pull requests ──► milestone v0.1.0 ──► git tag v0.1.0 ──► release.yml:
                                                                  image 0.1.0, 0.1, latest
                                                                  GitHub release, milestone closed
                                                                  vulnerabilities.json at the release

push to main with code changes ──► ci.yml: image edge, sha-1a2b3c4
                                   prune-images.yml (weekly): sha- images older than 30 days
```

- Release notes: [GitHub releases](https://github.com/domainhaven/domainhaven/releases)
- Images: [package page](https://github.com/domainhaven/domainhaven/pkgs/container/domainhaven)

## Versions

[Semantic Versioning](https://semver.org/) with a `v` prefix on tags. The
first version is `v0.1.0`.

- **Major:** people running DomainHaven have to change something.
- **Minor:** new features that existing setups can ignore.
- **Patch:** fixes only.

Before `v1.0.0`, a minor version may also contain breaking changes; they are
listed under *Breaking changes*. Pre-releases use a suffix
(`v0.1.0-rc.1`): they get a GitHub release marked as pre-release, only the
image tag `0.1.0-rc.1`, and they do not close the milestone.

## When a version is released

Pushes to `main` run the checks of the *CI* workflow and publish no release
image. CI builds and smoke-tests the image only when code or the image changed
(Go files, `go.mod`/`go.sum`, `web/`, `Dockerfile`, `.dockerignore`,
`examples/preview/`, `.github/workflows/`, `.github/scripts/`, `scripts/`,
`.golangci.yml`); for changes to documentation only, the tests and the image
job are skipped. The list of paths lives in
[`.github/scripts/code-changed.sh`](../.github/scripts/code-changed.sh).

Merged pull requests are collected on `main` until the maintainer decides
that they are worth a version. Only then is a tag set, and only the tag
builds and publishes a release image. The one exception are the `edge` and
`sha-<commit>` images of every push with code changes (see
[Edge image](#edge-image)).

## Milestones

Milestones are kept as things happen, not planned ahead:

- When a pull request is merged, it is added to the open milestone for the
  next version, for example `v0.1.0`.
- If no milestone is open, it is created at that moment.
- Nothing is added to a milestone before it is merged.
- Before tagging, the maintainer may rename the milestone to the chosen
  number, for example from `v0.1.0` to `v0.2.0`. The milestone must be named
  exactly like the tag.

## Labels

| Label | Release-note section |
|---|---|
| `breaking` | Breaking changes |
| `enhancement` | New features |
| `bug` | Fixes |
| `documentation` | Documentation |
| `skip-changelog` | left out |

Pull requests without one of these labels end up under *Other changes*. The
categories are set in [`.github/release.yml`](../.github/release.yml).

## Release notes

The *Release* workflow assembles the notes from four parts:

1. **Highlights:** the message of the annotated tag, without its first line;
   a few hand-written points for the people who run DomainHaven.
2. **Milestone:** the closed issues and merged pull requests of the
   milestone named like the tag, with their labels.
3. **Pull requests:** GitHub's generated notes, grouped by label, with a
   full-changelog link.
4. **Commits:** every commit since the previous tag, collapsed.

## Releasing a version

1. Check the milestone: rename it to the chosen version if needed, and move
   open issues to the next milestone.
2. Make sure `main` is green (*CI* workflow).
3. Write the highlights into a file: the first line is the title, then a
   blank line and the bullet points.

   ```text
   DomainHaven v0.1.0

   - Search, filter and sort the domain list.
   - Fixed: …
   ```

   Put paths and placeholders in backticks; GitHub drops text in angle
   brackets such as `<name>` as an HTML tag. Do not start a line with `#`;
   Git removes such lines from the tag message.

4. Tag, signed and annotated, and push the tag:

   ```sh
   git tag -s v0.1.0 -F notes.txt
   git push origin v0.1.0
   ```

5. The [*Release* workflow](../.github/workflows/release.yml) runs the
   checks, publishes and signs the image, creates the GitHub release and
   closes the milestone.

A tag without a matching milestone still gets a release, with a warning and
without milestone items. A lightweight tag (without `-a` or `-s`) gives a
release without highlights.

## Image tags

Images are published to `ghcr.io/domainhaven/domainhaven` for `linux/amd64`
and `linux/arm64`. Release tags come only from the *Release* workflow,
`edge` and `sha-<commit>` only from the *CI* workflow on `main`:

| Tag | Example | Moves |
|-----|---------|-------|
| `X.Y.Z` | `0.1.0` | never |
| `X.Y` | `0.1` | with every patch release of that minor version |
| `latest` | `latest` | with every release that is not a pre-release |
| `X.Y.Z-suffix` | `0.1.0-rc.1` | never; pre-releases get only this tag |
| `edge` | `edge` | with every push to `main` that changes code |
| `sha-<commit>` | `sha-1a2b3c4` | never; deleted after 30 days unless among the newest ten |

Pin `X.Y.Z` for anything you keep running and update on purpose; `X.Y`
brings patch releases automatically. `latest` always points to a release,
never to `edge`. `domainhaven version` reports the version without the
`v`, the commit and the commit date; an `edge` or `sha-<commit>` image
reports `edge` and the commit it was built from, a build from source `dev`.
With sign-in on, the footer of the UI shows the same
(`DomainHaven 0.1.0 · 1a2b3c4`, `DomainHaven edge · 1a2b3c4`). Only
release images check once a day whether a newer release exists and send it
to ntfy; edge and source builds do not check, so they never report a
release as an update (see
[Version and update check](architecture.md#version-and-update-check)). The
same check sends published security advisories and the
[known vulnerabilities](#known-vulnerabilities-vulnerabilitiesjson) of the
running release to ntfy.

Until `v0.1.0` is released, only `edge` and `sha-<commit>` are published.
Images built from `main` before releases were introduced keep their commit
tags (the full commit next to `sha-<commit>`, so the weekly cleanup leaves
them alone), but they are not updated any more.

Before anything is pushed, the image and the `Dockerfile` are scanned with
Trivy; a fixable critical or high vulnerability stops the release (see
[Checks](checks.md)).

Each release image carries an SPDX SBOM and build provenance and is signed
keylessly with cosign through the identity of the *Release* workflow:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:0.1.0 \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Known vulnerabilities (vulnerabilities.json)

Every release carries an asset `vulnerabilities.json`: the known
vulnerabilities in its image, so that a running instance can report them
through ntfy (see [Version and updates](../README.md#version-and-updates)).
It is for transparency; the Trivy gate above still decides whether an image
is published.

- **Release:** after the GitHub release exists, the job *Attach
  vulnerabilities.json* of [`release.yml`](../.github/workflows/release.yml)
  pulls the published image by digest, scans it and uploads the file.
- **Weekly:** the job *Re-scan released images* of
  [`security.yml`](../.github/workflows/security.yml) scans the images of the
  last three releases (pre-releases excluded) again with a fresh vulnerability
  database. It replaces the file only when the findings changed, so new CVEs
  reach instances without a new release or a code change.
- **Scanners:** Trivy on the whole image (base image packages and the Go
  binary, every severity, with or without a fix) and govulncheck on the
  binary taken from the image (only code that the binary calls). A
  vulnerability both report in the same module is one finding with both
  sources.
- **Locally:** `REPORT_IMAGE=… REPORT_VERSION=… scripts/check.sh report`
  writes the same file to `.vulnreport/` (see [Checks](checks.md)).
- **Edge images** get no file: `edge` moves with every code change, and the
  Trivy gate of CI runs before each push. Instances running `edge` or a
  `sha-` image show no notice.

The file, schema version 1:

```json
{
  "schema_version": 1,
  "version": "0.1.0",
  "image": "ghcr.io/domainhaven/domainhaven",
  "digest": "sha256:…",
  "generated_at": "2026-12-07T05:31:12Z",
  "tools": { "govulncheck": "v1.10.0", "trivy": "0.77.0" },
  "findings": [
    {
      "id": "CVE-2026-2222",
      "aliases": ["GO-2026-0001"],
      "severity": "HIGH",
      "package": "stdlib",
      "installed_version": "v1.27.1",
      "fixed_version": "1.27.3",
      "sources": ["govulncheck", "trivy"],
      "url": "https://avd.aquasec.com/nvd/cve-2026-2222"
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `schema_version` | `1`. A change to the format gets a new number; instances read only the number they know and otherwise show nothing. |
| `version` | the scanned version without `v` |
| `image`, `digest` | the scanned image and its digest (the index over all platforms; the scan itself uses `linux/amd64`) |
| `generated_at` | when the list last changed (UTC); a weekly scan with the same result keeps it |
| `tools` | scanners and their versions |
| `findings` | sorted by severity, then `id`; an empty list when nothing is known |
| `findings[].id`, `aliases` | `CVE-…`, `GHSA-…` or `GO-…`, and other names of the same vulnerability |
| `findings[].severity` | `CRITICAL`, `HIGH`, `MEDIUM`, `LOW` or `UNKNOWN` (govulncheck findings that Trivy does not rate) |
| `findings[].package` | package or Go module (`stdlib` for Go itself) |
| `findings[].installed_version`, `fixed_version` | version in the image and the first version of that package with the fix; `fixed_version` is empty while there is none |
| `findings[].sources` | `trivy`, `govulncheck` or both |
| `findings[].url` | details, when the scanner names a page |

An instance counts every finding except `LOW` and says *fixed in X.Y.Z*
when the newest release's file no longer lists it.

## Edge image

`edge` is the newest code on `main`, for testing what comes next;
`sha-<commit>` is the image of one commit on `main` (the first seven
characters of the commit). They are not meant for production: they can
break or change without notice and get no release notes.

```sh
docker pull ghcr.io/domainhaven/domainhaven:edge
docker pull ghcr.io/domainhaven/domainhaven:sha-1a2b3c4
```

The job *Publish edge image* of the [*CI* workflow](../.github/workflows/ci.yml)
publishes both for every push to `main` that changes code (the same paths
as above). Pull requests, forks and runs started by hand publish nothing.

1. It runs only after every other CI job of that push has passed: format,
   vet, golangci-lint, tests, `govulncheck`, JavaScript tests, actionlint
   and zizmor, and the image job with smoke test and Trivy gate.
2. It builds the image for both platforms with SBOM and provenance, pushes
   it as `sha-<commit>` and signs it with cosign. A `sha-` tag that exists
   already (a re-run) is not built again, so it never changes.
3. It points `edge` at the same digest, so one signature covers both tags.
   CI runs on `main` finish in push order, and `edge` is left alone if it
   already points at a newer commit, so an older push never replaces a
   newer `edge`.

The images carry the OCI labels `org.opencontainers.image.revision` (the
commit) and `org.opencontainers.image.version` (`edge`). The binary reports
the version `edge`. CI sets no Git tag, creates no release and never moves
`latest`. Verify an edge image:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:edge \
  --certificate-identity 'https://github.com/domainhaven/domainhaven/.github/workflows/ci.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Cleanup

The [*Prune images* workflow](../.github/workflows/prune-images.yml) runs on
Mondays at 04:41 UTC and deletes `sha-` images older than 30 days; the ten
newest `sha-` images always stay. It deletes a package version only when
every tag on it has the form `sha-<seven hex characters>`, so `edge`,
`latest`, `X.Y.Z`, `X.Y` and the images from before releases (which also
carry the full commit) are never touched. With an image it deletes the
parts that belong only to it: the manifests of its platforms and
attestations and its cosign signature. The job has only `packages: write`
and uses GitHub's package API through `gh api`
([`.github/scripts/prune-images.sh`](../.github/scripts/prune-images.sh)).

Started by hand, it only lists what it would delete unless *dry run* is
switched off.
