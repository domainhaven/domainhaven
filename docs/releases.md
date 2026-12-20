# Releases

DomainHaven is released in versions. A version is a Git tag; the tag, the
milestone, the GitHub release and the container image all carry the same
number.

```
merged pull requests ──► milestone v0.1.0 ──► git tag v0.1.0 ──► release.yml:
                                                                  image 0.1.0, 0.1, latest
                                                                  draft release
                                                                  v0.1.0/vulnerabilities.json in the branch vulnerability-reports
                                                                  release published, milestone closed

push to main with code changes ──► ci.yml: image edge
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
builds and publishes a release image. The one exception is the `edge` image
of every push with code changes (see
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
   checks, publishes and signs the image, creates the GitHub release as a
   draft, stores `vulnerabilities.json` in the branch
   [`vulnerability-reports`](#known-vulnerabilities-vulnerabilitiesjson),
   then publishes the release and closes the milestone.

A tag without a matching milestone still gets a release, with a warning and
without milestone items. A lightweight tag (without `-a` or `-s`) gives a
release without highlights.

A version is published once. The workflow starts by asking the registry for
the image tag of the version (`0.1.0` for `v0.1.0`) and stops when it
exists; runs for the same tag never overlap. A tag that is pushed a second
time therefore publishes nothing. If a run fails after the image was
pushed, continue it with *Re-run failed jobs*: that repeats only what
failed and what depends on it. *Re-run all jobs* would stop at the first
check, because the image exists by then.

Releases are immutable (GitHub's *immutable releases*): once a release is
published, its tag and assets stay as they are, and GitHub records a
release attestation; title and notes can still be edited. The workflow
therefore keeps the release a draft until everything that belongs to it is
in place, and keeps `vulnerabilities.json`, which changes after the
release, in a branch of its own. Instances see a new release only once its
`vulnerabilities.json` is there. Check a release and a downloaded asset
with the GitHub CLI:

```sh
gh release verify v0.1.0 -R domainhaven/domainhaven
gh release verify-asset v0.1.0 ./file -R domainhaven/domainhaven
```

A published release that is deleted takes its version number with it: the
tag can then be deleted, but not set again. A failed pre-release
(`v0.1.0-rc.1`) is followed by the next one (`v0.1.0-rc.2`).

## Image tags

Images are published to `ghcr.io/domainhaven/domainhaven` for `linux/amd64`
and `linux/arm64`. Release tags come only from the *Release* workflow,
`edge` only from the *CI* workflow on `main`:

| Tag | Example | Moves |
|-----|---------|-------|
| `X.Y.Z` | `0.1.0` | never |
| `X.Y` | `0.1` | with every patch release of that minor version |
| `latest` | `latest` | with every release that is not a pre-release |
| `X.Y.Z-suffix` | `0.1.0-rc.1` | never; pre-releases get only this tag |
| `edge` | `edge` | with every push to `main` that changes code |

Pin `X.Y.Z` for anything you keep running and update on purpose; `X.Y`
brings patch releases automatically. `latest` always points to a release,
never to `edge`. `domainhaven version` reports the version without the
`v`, the commit and the commit date; an `edge` image reports
`edge` and the commit it was built from, a build from source `dev`.
With sign-in on, the footer of the UI shows the same
(`DomainHaven 0.1.0 · 1a2b3c4`, `DomainHaven edge · 1a2b3c4`). Only
release images check once a day whether a newer release exists and send it
to ntfy; edge and source builds do not check, so they never report a
release as an update (see
[Version and update check](architecture.md#version-and-update-check)); they
report their own age instead, from 30 days on (see
[Edge image](#edge-image)). The
same check sends published security advisories and the
[known vulnerabilities](#known-vulnerabilities-vulnerabilitiesjson) of the
running release to ntfy.

Until `v0.1.0` is released, only `edge` is published. The tags of builds
of `main` before this scheme (`nightly`, the full commit and
`sha-<commit>`) have been removed. The early `latest` stays as it is, with
the commit tags of its build, until the first release moves `latest` to it.
Builds without a tag stay in the registry and can still be pulled by
digest.

Before anything is pushed, the image and the `Dockerfile` are scanned with
Trivy; a fixable critical or high vulnerability stops the release (see
[Checks](checks.md)). The scan runs in a job that can only read. The job
that pushes and signs the image starts no scanner, builds without a build
cache and signs in to the registry only right before the push. It runs in
the GitHub environment `release`, which accepts only tags matching `v*`.

Each release image carries an SPDX SBOM and build provenance and is signed
keylessly with cosign through the identity of the *Release* workflow. The
signatures of release and edge images are stored in the Sigstore bundle
format; verify them with cosign 3 or later, as cosign 2 reports "no
signatures found":

```sh
cosign verify ghcr.io/domainhaven/domainhaven:0.1.0 \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Known vulnerabilities (vulnerabilities.json)

Every release has a file `vulnerabilities.json`: the known vulnerabilities
in its image, so that a running instance can report them through ntfy (see
[Version and updates](../README.md#version-and-updates)). It is for
transparency; the Trivy gate above still decides whether an image is
published.

The files live in the branch
[`vulnerability-reports`](https://github.com/domainhaven/domainhaven/tree/vulnerability-reports),
one per release at `vX.Y.Z/vulnerabilities.json`, not at the release: the
file is renewed every week, and a published release stays unchanged. The
branch shares no history with `main` and holds nothing else; every change
is a commit, signed by GitHub, so its history shows when the findings of a
version changed.

- **Release:** the job *Scan the released image* of
  [`release.yml`](../.github/workflows/release.yml) pulls the published image
  by digest, scans it and writes the file. The job *Store
  vulnerabilities.json* commits it to the branch; only then does *Publish
  release* publish the draft.
- **Weekly:** the job *Re-scan released images* of
  [`security.yml`](../.github/workflows/security.yml) scans the images of the
  last three releases (pre-releases excluded) again with a fresh vulnerability
  database. Only when the findings changed does the job *Store the new
  vulnerabilities.json* commit the new file, so new CVEs reach instances
  without a new release or a code change.
- **Two jobs each:** the scanning job can only read and hands the file over
  as an artifact; the storing job may write to the repository contents,
  has no checkout and does nothing but the commit through the GitHub API.
- **Instances** read the file of their own version, and that of the newest
  release, through the GitHub API (`/contents/vX.Y.Z/vulnerabilities.json`
  of the branch), with the `ETag` of the last answer. A version without a
  file shows no notice.
- **Scanners:** Trivy on the whole image (base image packages and the Go
  binary, every severity, with or without a fix) and govulncheck on the
  binary taken from the image (only code that the binary calls). A
  vulnerability both report in the same module is one finding with both
  sources.
- **Locally:** `REPORT_IMAGE=… REPORT_VERSION=… scripts/check.sh report`
  writes the same file to `.vulnreport/` (see [Checks](checks.md)).
- **Edge images** get no file: `edge` moves with every code change, and the
  Trivy gate of CI runs before each push. Instances running an edge
  image show no notice.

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

`edge` is the newest code on `main`, for testing what comes next. It is not
meant for production: it can break or change without notice and gets no
release notes.

```sh
docker pull ghcr.io/domainhaven/domainhaven:edge
```

An edge image does not check for updates or security notices. So that it
does not grow old unnoticed, it reports its own age once it is more than 30
days old, counted from the date of the commit it was built from, which the
program carries; no network is used. The log gets one line at `WARN`, at
start or at the moment a running instance gets that old:

```text
level=WARN msg="this build has no version number and is old; it does not check for updates or security notices" version=edge commit_date=2026-10-21 age_days=45 fix="pull the current image and start the container again, or switch to a released version"
```

The UI shows a notice with the same message where it shows the version
(sign-in on, or `DOMAINHAVEN_ENV=dev`); a dismissed notice comes back after
another 30 days. Nothing is sent to ntfy. A build from source reports its
age the same way when it was built with a date (`--build-arg DATE=…`);
without one it has nothing to count from and stays silent.

There is no tag per commit. Earlier edge builds are kept in the registry;
to stay on one, pin it by digest. The label
`org.opencontainers.image.revision` names the commit an image holds:

```sh
docker buildx imagetools inspect ghcr.io/domainhaven/domainhaven:edge \
  --format '{{ json .Image }}' | grep -o '"org.opencontainers.image.revision":"[0-9a-f]*"' | head -n 1
docker buildx imagetools inspect ghcr.io/domainhaven/domainhaven:edge   # Digest: sha256:…
docker pull ghcr.io/domainhaven/domainhaven@sha256:…
```

The job *Publish edge image* of the [*CI* workflow](../.github/workflows/ci.yml)
publishes it for every push to `main` that changes code (the same paths as
above). Pull requests, forks and runs started by hand publish nothing.

1. It runs only after every other CI job of that push has passed: format,
   vet, golangci-lint, tests, `govulncheck`, JavaScript tests, actionlint
   and zizmor, the image job with smoke test and Trivy gate, and the
   rebuild in step 4.
2. It leaves `edge` alone if `edge` already holds this commit (a re-run) or
   a newer one. CI runs on `main` also finish in push order, so an older
   push never replaces a newer `edge`.
3. Otherwise it builds the image for both platforms with SBOM and
   provenance, without a build cache, and pushes it by digest.
4. The job *Rebuild edge for comparison* has built the same commit a second
   time, on its own runner, without a build cache and with the same build
   arguments (`VERSION=edge`, the commit and its commit date). The binary
   in the pushed image must be bit-for-bit identical to that rebuild, for
   both platforms. If one differs, the job stops: nothing is signed and
   `edge` stays where it is. The pushed image then stays in the registry
   without a tag and without a signature.
5. Only then does it sign the image with cosign and point `edge` at the
   signed digest.

The build is reproducible, so anyone can repeat step 4 for an edge image:
read the commit from the label `org.opencontainers.image.revision`, check
it out and build it with the same arguments. `DATE` is the commit date in
strict ISO 8601 form. The binary is the same as the one in the image:

```sh
git checkout <commit>
docker buildx build --no-cache --platform linux/amd64 \
  --build-arg VERSION=edge --build-arg COMMIT="$(git rev-parse HEAD)" \
  --build-arg DATE="$(git log -1 --format=%cI)" \
  --output type=tar,dest=rebuild.tar .
tar -xOf rebuild.tar usr/local/bin/domainhaven | sha256sum
```

The job runs in the GitHub environment `edge`, which accepts only `main`.
The environment does not change the signing identity: the certificate
names the workflow file and the branch, as in the command below.

The images carry the OCI labels `org.opencontainers.image.revision` (the
commit) and `org.opencontainers.image.version` (`edge`). The binary reports
the version `edge`. CI sets no Git tag, creates no release and never moves
`latest`. CI deletes nothing from the registry. Verify an edge image:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:edge \
  --certificate-identity 'https://github.com/domainhaven/domainhaven/.github/workflows/ci.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```
