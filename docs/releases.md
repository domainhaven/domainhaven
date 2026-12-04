# Releases

DomainHaven is released in versions. A version is a Git tag; the tag, the
milestone, the GitHub release and the container image all carry the same
number.

```
merged pull requests ──► milestone v0.1.0 ──► git tag v0.1.0 ──► release.yml:
                                                                  image 0.1.0, 0.1, latest
                                                                  GitHub release, milestone closed

code changes on main ──► nightly.yml (once a night) ──► image nightly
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

Pushes to `main` run the checks of the *CI* workflow but publish no image.
CI builds and smoke-tests the image only when code or the image changed
(Go files, `go.mod`/`go.sum`, `web/`, `Dockerfile`, `.dockerignore`,
`examples/preview/`, `.github/workflows/`, `.github/scripts/`, `scripts/`,
`.golangci.yml`); for changes to documentation only, the tests and the image
job are skipped. The list of paths lives in
[`.github/scripts/code-changed.sh`](../.github/scripts/code-changed.sh).

Merged pull requests are collected on `main` until the maintainer decides
that they are worth a version. Only then is a tag set, and only the tag
builds and publishes a release image. The one exception is the `nightly`
image (see [Nightly image](#nightly-image)).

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
`nightly` only from the *Nightly* workflow:

| Tag | Example | Moves |
|-----|---------|-------|
| `X.Y.Z` | `0.1.0` | never |
| `X.Y` | `0.1` | with every patch release of that minor version |
| `latest` | `latest` | with every release that is not a pre-release |
| `X.Y.Z-suffix` | `0.1.0-rc.1` | never; pre-releases get only this tag |
| `nightly` | `nightly` | at most once a night, when code on `main` changed |

Pin `X.Y.Z` for anything you keep running and update on purpose; `X.Y`
brings patch releases automatically. `latest` always points to a release,
never to `nightly`. `domainhaven version` reports the version without the
`v`, the commit and the commit date; a nightly image reports `nightly` and
the commit it was built from, a build from source `dev`. The footer of the
UI shows the same (`DomainHaven 0.1.0 · 1a2b3c4`). Only release images check
once a day whether a newer release exists and then show
`Update available: X.Y.Z`; nightly and source builds do not check (see
[Version and update check](architecture.md#version-and-update-check)).

Until `v0.1.0` is released, only `nightly` is published. Images built from
`main` before releases were introduced keep their commit tags, but they are
not updated any more.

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

## Nightly image

`nightly` is the newest code on `main`, for testing what comes next. It is
not meant for production: it can break or change without notice and gets no
release notes. The [*Nightly* workflow](../.github/workflows/nightly.yml)
runs every night at 02:17 UTC and can be started by hand:

1. It reads the revision label (`org.opencontainers.image.revision`) of the
   current `nightly` image. The published image itself records which commit
   it was built from, so a failed run cannot leave a marker that does not
   match the image.
2. If `main` has no code changes since that commit (same paths as in CI),
   the run ends successfully without building. Started by hand with
   *force*, it builds anyway.
3. Otherwise it runs the same checks as a release (format, vet,
   golangci-lint, tests, `govulncheck`, JavaScript tests), builds the image,
   smoke-tests it and scans it with Trivy, then publishes it for both platforms with SBOM and provenance and signs
   it with cosign.

The nightly workflow sets no Git tag, creates no release and never moves
`latest`. Verify a nightly image:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:nightly \
  --certificate-identity 'https://github.com/domainhaven/domainhaven/.github/workflows/nightly.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```
