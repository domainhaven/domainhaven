# Preview data

A small, fictional data set to look at the user interface without any
registrar account. All names are example domains; none of them is real
portfolio data.

- `domains.json`: four domains of a demo INWX account, two of a demo IONOS
  account, two of a demo OVHcloud account (one expired and suspended), two
  domains entered by hand without RDAP (`sample-shop.test`, `sample-blog.invalid`) and one
  entered by hand with RDAP data (`studio.example`). The RDAP details in
  `domains.json` are invented: reserved names have no RDAP service. The two
  `sample-*` names stand for top-level domains without RDAP.
- `contacts.json`: the contacts and name servers the detail pages show, as
  a sync would fetch them from RDAP: published, redacted and missing
  contacts, and registries without RDAP. All names are invented.
- `config.json`: no registrar accounts; RDAP stays on so that the *Add domain*
  page can look domains up.

Start DomainHaven with this data from the repository root. `serve -no-sync`
does not sync; it renders the pages from `domains.json` once and serves them.
The volume `domainhaven-preview` is reset from the example files at every
start.

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD:/src" -w /src \
  -v domainhaven-preview:/data \
  -e DOMAINHAVEN_AUTH=none \
  golang:1.27 sh -c 'cp examples/preview/config.json examples/preview/domains.json examples/preview/contacts.json /data/ && go run ./cmd/domainhaven serve -no-sync'
```

Open <http://localhost:8080>. `DOMAINHAVEN_AUTH=none` switches the sign-in
off for this local preview, so the header shows *authentication is off*; see
[Authentication](../../README.md#authentication) before using it anywhere
else. The lookup on the *Add domain* page needs internet access for the
public suffix list and RDAP; everything else works offline. Reserved names
such as `portfolio.example` have no RDAP service and are not on the public
suffix list, so the lookup refuses them; try it with a domain of your own.
