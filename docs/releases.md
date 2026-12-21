# Releases

DomainHaven is released in versions. A version is a Git tag; the tag, the
milestone, the GitHub release and the container image all carry the same
number.

```
merged pull requests ──► milestone v0.1.0 ──► git tag v0.1.0 ──► release.yml:
                                                                  image 0.1.0, 0.1, latest
                                                                  draft release
                                                                  scan.sarif at the release, SBOM attestations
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
   draft with `scan.sarif`, attests the SBOMs
   ([known vulnerabilities](#known-vulnerabilities-sbom-findings-and-vex)),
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
in place; what changes after the release (new findings) lives in Code
Scanning, not at the release. Check a release and a downloaded asset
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
[known vulnerabilities](#known-vulnerabilities-sbom-findings-and-vex) of the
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

Each release image carries an SPDX SBOM (also embedded, see
[Known vulnerabilities](#known-vulnerabilities-sbom-findings-and-vex)) and build provenance and is signed
keylessly with cosign through the identity of the *Release* workflow. The
signatures of release and edge images are stored in the Sigstore bundle
format; verify them with cosign 3 or later, as cosign 2 reports "no
signatures found":

```sh
cosign verify ghcr.io/domainhaven/domainhaven:0.1.0 \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Known vulnerabilities (SBOM, findings and VEX)

Every release image carries what is needed to say which vulnerabilities it
contains, in standard formats, so that a running instance can report them
through ntfy (see [Version and updates](../README.md#version-and-updates))
without a connection of its own. The Trivy gate above still decides whether
an image is published.

| What | Format | Where |
|---|---|---|
| Contents of the image (packages, Go modules) | SPDX SBOM, one per platform | `/usr/share/sbom/domainhaven.spdx.json` in the image; the same file as a signed attestation of each platform image in the registry |
| Vulnerabilities known **when the image was built** | SARIF (Trivy) | `/usr/share/sbom/scan.sarif` in the image; `linux/amd64` as the asset `scan.sarif` of the release |
| "Not affected" decisions of the maintainers | OpenVEX | [`vex/domainhaven.openvex.json`](../vex/domainhaven.openvex.json) in the repository and `/usr/share/sbom/domainhaven.openvex.json` in the image |
| Vulnerabilities found **later** | SARIF in GitHub Code Scanning | one category per release (`trivy-sbom-vX.Y.Z`) and `govulncheck` |

- **Build:** the job *Trivy gate, SBOM and findings* of
  [`release.yml`](../.github/workflows/release.yml) builds each platform
  once and writes the SBOM and the findings with `scripts/check.sh sbom`
  (Trivy, with the VEX file, so what the maintainers judged "not affected"
  is left out). It only reads. The job that pushes the image copies both
  files, and the VEX file, as the last layer. The embedded SBOM describes the
  image without that layer; it cannot describe itself. The signed
  attestation in the registry is the authoritative copy: `cosign attest`
  binds each platform's SBOM to the digest of that platform's image.
- **Release:** `scan.sarif` is attached to the draft release, and the release
  notes list the findings as a hidden block (`<!-- domainhaven-findings` …
  `-->`, one line `ID package` per finding). A published release stays
  unchanged, so both show the state of the build, not of today.
- **Weekly:** the job *Re-scan released SBOMs* of
  [`security.yml`](../.github/workflows/security.yml) takes the attested SBOM
  of the last three releases (pre-releases excluded) from the registry,
  verifies the attestation against the identity of the *Release* workflow,
  scans it with a fresh database and uploads the result to Code Scanning.
  Alerts, dismissals and their history live there; nothing is committed. A
  new fixable `HIGH` or `CRITICAL` finding makes the run fail, which is the
  message to the maintainers; no issue is opened. Whether a patch release or
  an advisory follows is the maintainers' decision. The same workflow
  uploads the govulncheck result of `main` (only code that is called).
- **VEX:** a statement in the VEX file needs `status`, `justification` (for
  `not_affected`) and `impact_statement`, and `version` rises with every
  change. `govulncheck -format openvex` gives a starting point; review it
  before it goes in. The file is read from the repository, never with
  `--vex oci`: Trivy does not check the signature of VEX attestations in
  the registry.
- **Instances** read `scan.sarif` and the date of the SBOM from the image,
  with no connection and in every update check mode, `off` included (see
  [Version and updates](../README.md#version-and-updates)). Each `HIGH` or
  `CRITICAL` finding is a notice on the overview that names the date of the
  image build. With `security` or `all` they count every finding except
  `LOW`, and say *fixed in X.Y.Z* when the notes of the newest release no
  longer list it. A vulnerability that is published after the build is
  **not** in the file: it reaches an instance through a newer image, or
  through a published GitHub security advisory, which the same check reads.
  The log names the build date at start (`known_up_to`).
- **Locally:** `scripts/check.sh sbom` (with `SBOM_IMAGE=<image>`) writes the
  same two files to `sbom/<arch>/` (see [Checks](checks.md)).
- **Edge images** carry the SBOM, the findings and the VEX file too, but no
  attestation: `edge` moves with every code change. Instances running an
  edge image show the findings of their image, as with `off`.

Check the attestation of a platform image:

```sh
cosign verify-attestation ghcr.io/domainhaven/domainhaven@sha256:<platform digest> \
  --type spdxjson \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The platform digests are listed by `docker buildx imagetools inspect
ghcr.io/domainhaven/domainhaven:0.1.0`.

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
