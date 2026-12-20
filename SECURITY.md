# Security policy

## Supported versions

Security fixes go into `main` and into the next release. Until `v0.1.0` is
released, only the `edge` image is published; it is rebuilt from `main`
with every push that changes code. After that, fixes come with a new patch or minor
version: update to the newest release (see [Releases](docs/releases.md)).

## Reporting a vulnerability

Please do **not** open a public issue for a security problem.

Report it privately through GitHub instead:
**Security → Report a vulnerability** in this repository
(<https://github.com/domainhaven/domainhaven/security/advisories/new>).

Helpful details:

- what is affected (Go code, web interface, container image, workflows);
- the version or image tag, and how you run DomainHaven;
- steps to reproduce, or a proof of concept;
- the impact you expect.

Please do not include real registrar credentials or API keys in the report.

You will get an answer within a week. Once a fix is released, the advisory
is published and you are credited, unless you prefer otherwise.

## What is checked automatically

Every change runs through static analysis (golangci-lint with gosec,
CodeQL), the race detector, `govulncheck`, a Trivy scan of the container
image and the `Dockerfile`, and an audit of the workflows (actionlint,
zizmor). The scans repeat weekly, and no image is published with a fixable
critical or high vulnerability. Details: [Checks](docs/checks.md).

Every release image carries its SBOM, the findings of a scan from the time of
the build and the maintainers' VEX decisions (`/usr/share/sbom/`), and the SBOM
is attested in the registry; the SBOMs of the latest releases are scanned
again weekly (see
[Releases](docs/releases.md#known-vulnerabilities-sbom-findings-and-vex)).
Releases are immutable: once published, their tag and assets do not change,
and `gh release verify` checks them (see
[Releases](docs/releases.md#releasing-a-version)). A running release checks
published advisories daily, reads the findings from its image and reports what affects it
through ntfy (see [Version and updates](README.md#version-and-updates)).
