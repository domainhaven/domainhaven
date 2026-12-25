# Upstream

Vendored copy of [markdown-pages.js](https://github.com/schreibtischhelden/markdown-pages.js)
release `v2.5.2` (commit `8c366ca`), with its MIT licence.

Only the files DomainHaven needs are copied:

- `markdown-pages.js`
- `assets/vendor/showdown/` (Showdown)
- `assets/vendor/dompurify/` (DOMPurify)
- `assets/vendor/showdown-forms/` (showdown-forms)

The version and SHA-256 checksum of every file are recorded in
[`web/vendored.txt`](../../vendored.txt); `scripts/check.sh vendored` and CI
fail when a file differs from that record. The files are byte-identical to
the upstream release: `.gitattributes` marks `web/lib/` as `-text`, so Git
never changes their line endings.

Do not edit these files. To update, replace them with a newer upstream copy,
update the versions and checksums in `web/vendored.txt`, and record the
upstream commit here and in the commit message. See
[Checks](../../../docs/checks.md#embedded-libraries).
