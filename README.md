# DomainHaven

[![CI](https://github.com/domainhaven/domainhaven/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/domainhaven/domainhaven/actions/workflows/ci.yml)
[![CodeQL](https://github.com/domainhaven/domainhaven/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/domainhaven/domainhaven/actions/workflows/codeql.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/domainhaven/domainhaven/badge)](https://scorecard.dev/viewer/?uri=github.com/domainhaven/domainhaven)

DomainHaven brings a domain portfolio spread across several registrars into
one place: expiry dates, lock status, auto-renew and costs.

## What

DomainHaven is a self-hosted, open-source tool. It reads your domains from
each registrar's API, adds domains from registrars without an API by hand,
and shows everything in one web interface with upcoming deadlines. The
domain list shows each domain with its registrar and a days-left badge, as a
dense table or a compact list, with search, filters and sorting; an
Attention column shows only what needs a look.

## Why

Domains end up at different registrars over the years. Each registrar has its
own dashboard, its own renewal dates and its own prices, so a lapsed lock or a
missed expiry is easy to overlook. DomainHaven gives you a single, current
overview without handing your registrar credentials to a third party.

## How

DomainHaven is a single Go binary that runs as one container:

- A built-in scheduler syncs all registrar accounts at a fixed interval.
- The data is stored as JSON files in one volume and rendered to Markdown
  pages.
- A small web server serves the interface and a JSON API. The API serves the
  data and adds domains entered by hand.
- Domains without a registrar API are entered by hand and completed from
  RDAP, the registries' public registration data service.

## Run with Docker

> **For now, use `ghcr.io/domainhaven/domainhaven:edge`.** No version has
> been released yet. The `latest` tag in the registry is an outdated build
> from before releases were set up; once the first version is released,
> `latest` and the version tags are the right choice.

Every released version is published as a signed multi-arch image
(`linux/amd64`, `linux/arm64`) at `ghcr.io/domainhaven/domainhaven`. Release
images are built when a version is tagged (see [Releases](docs/releases.md)):

| Tag | Example |
|-----|---------|
| the version | `0.1.0` |
| major and minor, moves with patch releases | `0.1` |
| `latest`: the newest release | `latest` |
| `edge`: the newest code on `main` | `edge` |

`edge` is published for every push to `main` that changes code and moves
with `main`. It is meant for trying out what comes next, not for
production: it can break or change without notice. Earlier edge builds stay
in the registry; to keep one, pin it by digest
(`ghcr.io/domainhaven/domainhaven@sha256:…`). Its label
`org.opencontainers.image.revision` names the commit it was built from.
An `edge` build does not check for updates or security notices. To keep it
from growing old unnoticed, it warns in the log and with a notice in the UI
once it is more than 30 days old (see
[Version and updates](#version-and-updates)).

For anything you keep running, including `compose.yaml`, pin a version so
you update on purpose. The versions are listed on the
[releases page](https://github.com/domainhaven/domainhaven/releases) and the
[package page](https://github.com/domainhaven/domainhaven/pkgs/container/domainhaven).

```sh
docker pull ghcr.io/domainhaven/domainhaven:0.1.0
```

The first version is `v0.1.0`. Until it is released, use `edge` (for
example in the commands below, instead of `0.1.0`) or build the image
yourself as below.

To build the image yourself instead, run `docker build -t domainhaven:local .`
in the repository root.

The image is distroless, runs as a non-root user (UID 65532) and works with a
read-only root file system. All data lives in the volume at `/data`:

```sh
password=$(openssl rand -base64 24)   # 32 random characters
echo "$password"                      # keep it in your password manager

docker run -d --name domainhaven --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true \
  --log-opt max-size=10m --log-opt max-file=3 \
  -p 127.0.0.1:8080:8080 -v domainhaven-data:/data \
  -e DOMAINHAVEN_AUTH_USER=admin -e DOMAINHAVEN_AUTH_PASSWORD="$password" \
  ghcr.io/domainhaven/domainhaven:0.1.0
```

Open <http://localhost:8080> and sign in as `admin` with the generated
password. DomainHaven does not start with a sign-in password shorter than
twelve characters (see [Authentication](#authentication)). The two
`--log-opt` options keep the container log at three files of 10 MB at most
(see [Logs](#logs)). `/healthz` needs no sign-in. The
image has no shell and no `curl`; its health check runs
`domainhaven healthcheck`, which calls `/healthz` on the local listen
address and exits with `0` or `1`.

DomainHaven belongs behind a reverse proxy with TLS. It speaks plain HTTP,
and Basic Auth sends the password with every request, so the port is bound
to `127.0.0.1` on purpose and the proxy is the only way in from other
machines. Publishing the port directly, on the internet or on a network you
do not control, is not a supported setup. Tell DomainHaven the address your
browser opens, for example
`-e DOMAINHAVEN_BASE_URL=https://domains.portfolio.example`: it answers only under
its own host names (see [Host names](#host-names)). With an `https://`
address, every response carries `Strict-Transport-Security`, so the browser
keeps to HTTPS for this name. With an `http://` address whose host is
outside your own network (not `localhost`, not a private or loopback
address, not a name without a dot or under `.local`, `.lan`, `.home.arpa`
or `.internal`), `serve` warns at start that the password and the portfolio
would cross the network unencrypted. To log the address of
the client rather than the proxy's, see
[Client address behind a reverse proxy](#client-address-behind-a-reverse-proxy).

## Run with Docker Compose

[`compose.yaml`](compose.yaml) is an example for self-hosting with a
read-only root file system, no capabilities, `no-new-privileges`, resource
limits, a named volume for `/data` and the port on `127.0.0.1` only. The
sign-in is read from Docker secrets through the `_FILE` variables:

```sh
cp .env.example .env              # set DOMAINHAVEN_VERSION=edge for now
mkdir -p secrets
printf 'admin' > secrets/auth_user
openssl rand -base64 24 > secrets/auth_password   # 32 random characters
cat secrets/auth_password         # the sign-in password: keep it in your password manager
docker compose up -d
docker compose ps                 # shows "healthy" after a few seconds
```

`.env` and `secrets/` are ignored by git; keep them out of the repository.
For registrar credentials, add more secrets in the same way and set their
`_FILE` variables, for example `DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE` (see the
commented lines in `compose.yaml`). That is enough: DomainHaven detects the
account from the variable names, no `config.json` needed (see
[Add a registrar account](#add-a-registrar-account)). A label comes from the
`_LABEL` variable of the account. For your own
variable names, add or adopt the account on the **Registrars** page, which
writes `config.json` in the volume for you. A `config.json` written by hand
works as well, for example with
`docker compose cp config.json domainhaven:/data/config.json` and a restart.

If you pass credentials through `env_file:` or `.env` instead of secrets,
put each value in single quotes, for example
`DOMAINHAVEN_INWX_MAIN_PASSWORD='p4$$word#1'`. Compose replaces `$name` in
unquoted and double-quoted values, so a password with `$` reaches INWX
changed and the login fails. `docker run --env-file` does the opposite and
keeps quotes as part of the value, so do not quote values there.

`DOMAINHAVEN_VERSION` holds the image tag, for example
`DOMAINHAVEN_VERSION=0.1.0` (see [Run with Docker](#run-with-docker)). Until
the first version is released, set `DOMAINHAVEN_VERSION=edge`.
For a locally built image, tag it as `ghcr.io/domainhaven/domainhaven:dev`
and set `DOMAINHAVEN_VERSION=dev`.

Behind a reverse proxy, also set `DOMAINHAVEN_BASE_URL` in `.env` to the
address your browser opens, for example
`DOMAINHAVEN_BASE_URL=https://domains.portfolio.example`, and, if the proxy sends
another name to the container, `DOMAINHAVEN_ALLOWED_HOSTS` (see
[Host names](#host-names)). To see the address of the client in the log
instead of the proxy's, list the proxy in `DOMAINHAVEN_TRUSTED_PROXIES` (see
[Client address behind a reverse proxy](#client-address-behind-a-reverse-proxy)).

### Verify an image

Images are signed with [cosign](https://docs.sigstore.dev/) without a key,
through the GitHub Actions identity of the release workflow for the version
tag, and carry an SBOM and build provenance as attestations. Verify them
with cosign 3 or later: the signatures are stored in the Sigstore bundle
format, which cosign 2 does not find ("no signatures found").

```sh
cosign verify ghcr.io/domainhaven/domainhaven:0.1.0 \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
docker buildx imagetools inspect ghcr.io/domainhaven/domainhaven:0.1.0 \
  --format '{{ json .SBOM }}'
```

`edge` images are signed through the CI workflow on
`main` instead:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:edge \
  --certificate-identity 'https://github.com/domainhaven/domainhaven/.github/workflows/ci.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Logs

DomainHaven writes its log to stderr and nothing else; the container keeps
no log files. Docker collects it:

```sh
docker compose logs -f domainhaven     # follow
docker compose logs --since 1h domainhaven
docker logs domainhaven                # without Compose
```

Every start of `serve` opens with a banner and the start line, whatever the
log level, so the log always shows which environment and version run:

```text
======================================================================
----------------------------------------------------------------------
.----------.
| ,---.    |       _                _      _
| |    \   |    __| |___ _ __  __ _(_)_ _ | |_  __ ___ _____ _ _
| |     |  |   / _` / _ \ '  \/ _` | | ' \| ' \/ _` \ V / -_) ' \
| |     *  |   \__,_\___/_|_|_\__,_|_|_||_|_||_\__,_|\_/\___|_||_|___
| '==      |
'----------'
----------------------------------------------------------------------
======================================================================
time=2026-12-04T14:08:40.350Z level=INFO msg=starting env=prod version=0.1.0 commit=0123456 addr=[::]:8080 ...
```

With `DOMAINHAVEN_LOG_FORMAT=json` the banner is left out so that every line
stays one JSON object; the start line is still written.

The time stamps in the log are in UTC. The image ships the time zone data, so
`TZ` takes any IANA name: `compose.yaml` passes `TZ` on from your shell or
`.env` (default `UTC`), with `docker run` add `-e TZ=Europe/Berlin`. A time
stamp then ends in the offset, such as `+01:00`, instead of `Z`. `TZ` changes
the log only: DomainHaven stores, calculates and shows every date and time in
UTC, also in the UI, the notifications and the calendar.

By default (`DOMAINHAVEN_ENV=prod`) the log level is `warn`: apart from the
start line and the audit lines for changes, the log shows only problems and
warnings, such as a failed account sync, a rejected sign-in or calendar key,
a request under a [host name](#host-names) that is not allowed, a request
refused because [too many came at the same time](#concurrent-requests),
`DOMAINHAVEN_AUTH=none`, incomplete credentials, a variable whose name
DomainHaven does not know, [trusted proxies](#client-address-behind-a-reverse-proxy)
that include every address or very large networks, and a build without a
version number that has grown old. With notifications on, the line
`notifications on` with the ntfy server is written at every log level as
well.

**Changes are always logged.** Every change made through the UI or the API
writes one line with `audit=true`, at every log level, also `warn` and
`error`:

- a registrar account added, changed or removed on the Registrars page
  (`account.add`, `account.update`, `account.remove`),
- a domain added, archived or restored (`domain.add`, `domain.archive`,
  `domain.restore`),
- a new calendar link (`calendar.link_renewed`),
- a new [dashboard key](#homepage-dashboard) (`summary.key_renewed`).

The line carries `action`, `outcome` and the account or the domain, never a
secret. A change that worked is written as `INFO`, one that was refused or
failed as `WARN`. To see only these lines:

```sh
docker compose logs domainhaven | grep 'audit=true'
```

With `DOMAINHAVEN_LOG_LEVEL=info` the log also shows the normal course of
events:

- **Start:** environment (`env=prod` or `env=dev`), version, listen
  address, data directory, sign-in mode, sync interval, RDAP on or off,
  log level and format. For each account detected from the environment,
  `account detected from environment` with the variable names, and at
  `WARN` `incomplete credentials` with the missing ones or `variable not recognised` for a name that matches no secret. Then
  one line per
  account with its id, adapter, endpoint and origin, and
  `notifications on` with the ntfy server, the reminder days and whether a
  token and a base URL are set (never the topic or the token; this line is
  written at every log level), or
  `notifications off`. With `DOMAINHAVEN_AUTH=none` a warning follows, and
  with `DOMAINHAVEN_ENV=dev` a `DEV – do not run publicly` warning.
- **Sync:** `sync started` with the reason (`start`, `schedule` or
  `request`), one line per account (`account synced` with the number of
  domains and the duration, or `account sync failed` at `WARN` with the
  error and a `hint`), and `sync finished` with the totals and `next_run`.
  With notifications on, `expiry reminder sent`, `sync failure notification
  sent` and `sync recovery notification sent`, or the same with `not sent`
  at `WARN` and the reason.
- **HTTP:** one `http request` line per request with method, path, status,
  bytes, duration in milliseconds and the remote address. The query string,
  headers, credentials and request bodies are never logged, so neither is
  the key of the [calendar link](#calendar-subscription) or the
  [dashboard key](#homepage-dashboard); a wrong key gives
  `calendar token rejected` or `summary key rejected` at `WARN` with the
  remote address. `/healthz`,
  which the container health check calls every 30 seconds, appears only at
  `debug`. Behind a reverse proxy the remote address is the proxy's, unless
  the proxy is listed in `DOMAINHAVEN_TRUSTED_PROXIES`: then `remote` is the
  client from `X-Forwarded-For` and `via` the proxy, in this line and in the
  warnings below (see
  [Client address behind a reverse proxy](#client-address-behind-a-reverse-proxy)).
- **Sign-in:** `authentication failed` at `WARN` with the remote address
  and the path, never the user name or the password, and `sign-in refused`
  when a sign-in got `429` because too many were being checked (see
  [Authentication](#authentication)). These two,
  `calendar token rejected` and `summary key rejected` cannot fill the log:
  the first one is written at
  once with its details, all further ones of the same kind are counted and
  written as one line per minute with `count` and `window=1m0s`.
- **Busy:** `request refused: too many requests at the same time` at `WARN`
  with the remote address and the limit, when a request got `503` (see
  [Concurrent requests](#concurrent-requests)); summarised per minute in
  the same way.
- **Limits:** `request refused: look-up quota used up` and
  `request refused: manual sync too soon` at `WARN` with the remote address,
  when a look-up, a new manual domain or a manual sync got `429` (see
  [Look-ups and manual syncs](#look-ups-and-manual-syncs)); summarised per
  minute in the same way.
- **Shutdown:** `shutting down` when `docker stop` sends `SIGTERM`, then
  `stopped`.
- **Audit:** lines with `audit=true` for every sync run, every account
  result and every domain look-up (`sync.run`, `sync.account`,
  `sync.manual`, `domain.lookup`); a failed one is written at `WARN`. The
  audit lines for changes do not wait for `info`, see above and
  [docs/architecture.md](docs/architecture.md#logging).

Secret values never reach the log: they are held in a type that prints
`[REDACTED]`, and responses of registrar APIs are not logged.

`DOMAINHAVEN_LOG_LEVEL=error` keeps only errors, besides the start line and
the audit lines for changes. `debug`, the default with
`DOMAINHAVEN_ENV=dev`, is for finding a fault and adds, still without any secret value:

- **Configuration:** `effective config` and `effective account config` with
  the settings in force, and for each secret only whether it is set and
  through which variable (for example `set via DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE`
  or `not set (...)`). Files behind `_FILE` are not read for this.
- **Sync per domain:** `domain synced` with account, domain and `change`
  (`added`, `removed`, `changed` with the changed `fields`, or `unchanged`).
- **RDAP:** `rdap request` with domain, server from the IANA bootstrap,
  status and duration; `rdap cache hit` for a recent answer from memory;
  `rdap fill` with the fields filled for a registrar domain, and
  `rdap fill skipped` for a top-level domain without RDAP;
  `reference data from cache` or `reference data downloaded` for the
  bootstrap file and the public suffix list. RDAP answers are never logged.
- **Pages:** `pages rendered` with the page names, the number of domains and
  the duration.
- **HTTP:** the `http request` line also shows `proto`, `request_bytes`,
  `user_agent`, `header_names` (the names only, never values, so no
  `Authorization` or `Cookie` content) and `query` (whether there was a query
  string, not its content). `/healthz` appears as well.
- **Registrar APIs:** one line per INWX, IONOS or OVHcloud request with
  method or path, status and duration; INWX request parameters with secrets
  replaced. Responses are not logged.

To filter the text format by level:

```sh
docker compose logs domainhaven | grep -E 'level=(WARN|ERROR)'
```

`DOMAINHAVEN_LOG_FORMAT=json` writes one JSON object per line with the keys
`time`, `level` and `msg` plus the fields above, for log collectors such as
Loki, Vector or Fluent Bit:

```sh
docker compose logs --no-log-prefix domainhaven | jq 'select(.level == "WARN" or .level == "ERROR")'
```

Errors that stop `serve` before the configuration is loaded, such as an
invalid `config.json`, are printed as a plain line in both formats.

[`compose.yaml`](compose.yaml) rotates the log with the `json-file` driver:
at most three files of 10 MB each (`max-size`, `max-file`). Without such
options, Docker's default `json-file` driver keeps the log of a container
until it is removed. With `docker run`, pass the same options, as the
example under [Run with Docker](#run-with-docker) does:

```sh
docker run ... --log-driver json-file --log-opt max-size=10m --log-opt max-file=3 ...
```

## Run from source

With Docker and the official Go image, without building an image. For local
development this switches the sign-in off (see
[Authentication](#authentication)), runs in the
[development environment](#environment-prod-and-dev) and binds the port to
`127.0.0.1` only:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD:/src" -w /src \
  -v domainhaven-data:/data \
  -e DOMAINHAVEN_AUTH=none -e DOMAINHAVEN_ENV=dev \
  golang:1.27 go run ./cmd/domainhaven serve
```

## Configuration

Every setting can be given as an environment variable, so a Compose file is
enough and `config.json` in the data directory stays optional. A variable
that is set wins over the key of the same setting in `config.json`; an empty
one counts as not set. An invalid value stops the start with a message that
names the variable.

| Variable | `config.json` | Default | Purpose |
|----------|---------------|---------|---------|
| `DOMAINHAVEN_DATA_DIR` | – | `/data` | Data directory (also `serve -data-dir`) |
| `DOMAINHAVEN_LISTEN_ADDR` | `listen_addr` | `:8080` | Listen address |
| `DOMAINHAVEN_ENV` | – | `prod` | `prod` or `dev`; see [Environment: prod and dev](#environment-prod-and-dev) |
| `DOMAINHAVEN_LOG_LEVEL` | `log_level` | `warn` (`debug` with `DOMAINHAVEN_ENV=dev`) | `debug`, `info`, `warn` or `error` (see [Logs](#logs)) |
| `DOMAINHAVEN_LOG_FORMAT` | `log_format` | `text` | `text` or `json` (see [Logs](#logs)) |
| `DOMAINHAVEN_AUTH` | – | `basic` | `basic` requires the sign-in below; `none` switches it off |
| `DOMAINHAVEN_AUTH_USER` | – | – | Sign-in user (required with `basic`) |
| `DOMAINHAVEN_AUTH_PASSWORD` | – | – | Sign-in password (required with `basic`; at least twelve characters unless `DOMAINHAVEN_ENV=dev`) |
| `DOMAINHAVEN_BASE_URL` | `base_url` | – | Address of the UI as your browser opens it, for links in notifications and calendar events (see [Notifications](#notifications)); its host is one of the [host names](#host-names) the instance answers under |
| `DOMAINHAVEN_ALLOWED_HOSTS` | – | – | More host names the instance answers under, comma-separated, without scheme, port or path (see [Host names](#host-names)) |
| `DOMAINHAVEN_TRUSTED_PROXIES` | – | – | IP addresses and networks (CIDR) of your reverse proxies, comma-separated; only for requests from them does the log take the client address from `X-Forwarded-For` (see [Client address behind a reverse proxy](#client-address-behind-a-reverse-proxy)) |
| `DOMAINHAVEN_SYNC_INTERVAL` | `sync_interval` | `6h` | Time between two syncs, at least `1m`, such as `90m` or `12h` (see [Sync](#sync)) |
| `DOMAINHAVEN_ACCOUNT_TIME_LIMIT` | `account_time_limit` | `6m` | Base time limit of one account in a sync, from `1m` to `1h`; IONOS and OVHcloud add 3 seconds per domain (see [Sync](#sync)) |
| `DOMAINHAVEN_RDAP_ENABLED` | `rdap_enabled` | `true` | `true` or `false`; `false` switches RDAP lookups off, for manual domains and for filling registrar gaps |
| `DOMAINHAVEN_PRICE_HISTORY` | `price_history` | `true` | `true` or `false`; `false` records only added and renewed prices (see [Price history](#price-history)) |
| `DOMAINHAVEN_PRICES_WITH_VAT` | `prices_with_vat` | `true` | `true` or `false`; `false` fetches net prices where the registrar API distinguishes (see [Price history](#price-history)) |
| `DOMAINHAVEN_NTFY_TOPIC` | `ntfy_topic` | – | ntfy topic; ntfy is off until it is set, the notices in the UI are always on |
| `DOMAINHAVEN_NTFY_URL` | `ntfy_url` | `https://ntfy.sh` | ntfy server; `http://` only with `DOMAINHAVEN_ENV=dev` |
| `DOMAINHAVEN_NTFY_TOKEN` | – | – | ntfy access token (secret) |
| `DOMAINHAVEN_NTFY_PRIORITY` | `ntfy_priority` | by message | `1` to `5`, or `min`, `low`, `default`, `high`, `max` |
| `DOMAINHAVEN_NTFY_TAGS` | `ntfy_tags` | – | Extra ntfy tags, comma-separated |
| `DOMAINHAVEN_NOTIFY_DAYS` | `notify_days` | `30,14,7,1` | Days before expiry for reminders in ntfy, the notices in the UI and the [calendar feed](#calendar-subscription), or `none` |
| `DOMAINHAVEN_UPDATE_CHECK` | `update_check` | `off` | What a release image asks GitHub once a day: `off` (no connection), `version` (new versions), `security` (security advisories and known vulnerabilities), `all` (both); results go to ntfy and the notices in the UI (see [Version and updates](#version-and-updates)) |
| `DOMAINHAVEN_<ADAPTER>_<NAME>_<SECRET>` | `accounts[].secrets` | – | Credentials of a registrar account (secret; see [Add a registrar account](#add-a-registrar-account)) |
| `DOMAINHAVEN_<ADAPTER>_<NAME>_ENDPOINT` | `accounts[].endpoint` | production | API endpoint of the account |
| `DOMAINHAVEN_<ADAPTER>_<NAME>_LABEL` | `accounts[].label` | – | Label of the account, at most 64 characters; `DOMAINHAVEN_MANUAL_<NAME>_LABEL` adds an account for a registrar without an API |

For accounts, `config.json` comes first: an account in the file with the same
id, or one that names one of the variables, replaces the one built from the
environment.

Every variable that holds a secret also accepts a `_FILE` variant that
names a file to read the value from.

`TZ` sets the time zone of the log time stamps and nothing else; every other
date and time is in UTC (see [Logs](#logs)).

A variable that starts with `DOMAINHAVEN_` and is neither in this table nor
part of the [registrar credentials](#add-a-registrar-account) has no effect. At
start, DomainHaven writes one line per such variable at `WARN`, with the
most similar name it knows and never the value:

```text
level=WARN msg="unknown variable; it has no effect, check the name" variable=DOMAINHAVEN_LISTEN similar=DOMAINHAVEN_LISTEN_ADDR known="see the settings table in README.md"
```

A variable without a value is not reported, and neither are
`DOMAINHAVEN_VERSION` and `DOMAINHAVEN_PORT`, which only `compose.yaml`
reads. A name with the prefix of a registrar, such as
`DOMAINHAVEN_INWX_MAIN_PASSWROD`, gets
`variable not recognised as registrar credentials` with the name that was
probably meant.

### Authentication

By default, the UI and the API require HTTP Basic Auth, and `serve` refuses
to start without `DOMAINHAVEN_AUTH_USER` and `DOMAINHAVEN_AUTH_PASSWORD`.

- **Password.** It needs at least twelve characters; with a shorter one
  `serve` stops with a message that names the variable. Generate it, for
  example with `openssl rand -base64 24`, and keep it in a password manager.
  Only `DOMAINHAVEN_ENV=dev` accepts a shorter password.
- **Sign-in attempts.** DomainHaven checks at most eight sign-ins at the
  same time, counted for the whole instance. A sign-in with the right
  credentials passes at once. One with a wrong user name or password gets
  its `401` after a fixed 300 ms and keeps its place until then, so the
  instance checks at most about 27 sign-ins per second, however many arrive.
  While all eight places are taken, every further request with credentials
  gets `429 Too Many Requests` with `Retry-After: 1` at once, before its
  credentials are checked. During such a flood your own sign-in can get
  `429` too: try again a moment later. Nothing is locked, and the places are
  free again 300 ms after the last attempt. Requests without credentials,
  `/healthz`, the [calendar link](#calendar-subscription) with its key and
  the [dashboard key](#homepage-dashboard) never wait.
- **Log.** The first failed sign-in is logged at once; further ones are
  counted and written as one line per minute (see [Logs](#logs)).

`DOMAINHAVEN_AUTH=none` switches the sign-in off. Use it only

- for local development, with the port bound to `127.0.0.1`, or
- behind a reverse proxy that handles authentication itself and is the only
  way to reach DomainHaven.

With `none`, anyone who can reach the port can read the portfolio, add
domains and change the registrar accounts in `config.json`. `serve` then
logs a warning at every start and the header shows **authentication is
off**. Everything else stays as it is: the security headers and the Content
Security Policy, the check of the [host name](#host-names), the refusal of
`POST` requests from foreign origins, the
JSON-only and size limits on `POST /api/domains*` and `POST /api/accounts*`,
and `/healthz`. The registrar form works the same way without sign-in, and
the [calendar feed](#calendar-subscription) and the
[figures for dashboards](#homepage-dashboard) are open like the UI.

`DOMAINHAVEN_AUTH` is read from the environment only, never from
`config.json`. Any value other than `basic`, `none` or empty is an error, so
a typo does not change the sign-in silently. `serve` also refuses to start
when `DOMAINHAVEN_AUTH=none` is combined with `DOMAINHAVEN_AUTH_USER`,
`DOMAINHAVEN_AUTH_PASSWORD` or their `_FILE` variants, because whoever set
them expects them to apply.

### Host names

DomainHaven answers a request only when its `Host` header names this
instance. It accepts

- an IP address, such as `127.0.0.1:8080` or `[::1]:8080`,
- `localhost`,
- the host of `DOMAINHAVEN_BASE_URL`, and
- every name in `DOMAINHAVEN_ALLOWED_HOSTS`, a comma-separated list of host
  names without scheme, port or path, for example
  `DOMAINHAVEN_ALLOWED_HOSTS=domainhaven,dh.internal`.

The port does not matter, and neither do upper and lower case. A request
under any other name gets `421 Misdirected Request` with a hint that names
the two settings. The check runs before the sign-in and is the same with
`DOMAINHAVEN_AUTH=basic` and `none`; only `/healthz` answers under every
name. The log names each refused host name once, at `WARN`.

Opening <http://localhost:8080> or an IP address needs no setting. Behind a
reverse proxy, what counts is the name the proxy sends in `Host`:

| The proxy sends | Set |
|-----------------|-----|
| the name from the browser (Caddy and Traefik by default, nginx with `proxy_set_header Host $host;`) | `DOMAINHAVEN_BASE_URL=https://domains.portfolio.example` |
| the name of the upstream (nginx by default), for example `domainhaven` with `proxy_pass http://domainhaven:8080;` | `DOMAINHAVEN_ALLOWED_HOSTS=domainhaven`; nothing if the upstream is an IP address or `localhost` |

If the instance is reachable under more than one name, list the others in
`DOMAINHAVEN_ALLOWED_HOSTS`. Calendar apps fetch the
[calendar feed](#calendar-subscription) under the name in the link, and a
dashboard such as [Homepage](#homepage-dashboard) calls `/api/summary`
under the name in its configuration, so these names have to be accepted as
well. `DOMAINHAVEN_ALLOWED_HOSTS` is read from
the environment only, and an entry that is not a host name stops the start
with an error.

### Client address behind a reverse proxy

The log names the address a request came from in `remote` (see
[Logs](#logs)). Behind a reverse proxy, that is the address of the proxy.
To log the address of the client instead, list your proxies in
`DOMAINHAVEN_TRUSTED_PROXIES`: IP addresses and networks in CIDR notation,
comma-separated, for example
`DOMAINHAVEN_TRUSTED_PROXIES=172.18.0.0/16,2001:db8::10`.

For a request from a listed address, DomainHaven reads `X-Forwarded-For`
from right to left, across all such headers, and takes the first address
that is not in the list. Every proxy appends the address it got the request
from, so this is the client as your outermost proxy saw it; whatever stands
further left may come from the client itself and is not used. The log line
then shows the client in `remote` and the proxy in `via`:

```text
level=WARN msg="authentication failed" remote=198.51.100.7 via=172.18.0.2:40112 path=/api/domains
```

For a request from any other address the header is ignored, so a client
cannot choose the address the log shows for it. The log also names the
proxy, as without the setting, when the header is missing, when every
address in it is listed, or when an entry that is not an IP address comes
before the client. Entries may carry a port, IPv6 addresses may stand in
brackets, and an IPv4 address in IPv6 notation (`::ffff:192.0.2.10`) counts
as the IPv4 address, in the list and in the header. Only `X-Forwarded-For`
is read, not `Forwarded`.

To find the address to list, leave the variable empty, set
`DOMAINHAVEN_LOG_LEVEL=info`, open the UI through the proxy and look at
`remote` in the `http request` lines: that is your proxy as DomainHaven
sees it. List that address, or a network that holds only your proxies and
DomainHaven. A container address can change when the container is
recreated, so in Docker give the proxy and DomainHaven a network of their
own and list it; `docker network inspect <network>` shows the subnet.

Every address in the list can choose the client the log shows. That covers
every container in a listed network, not only the proxy. A proxy that
reaches the container through a port published on the host usually appears
with the gateway address of the Docker network; with the gateway in the
list, every program on the host that uses the published port counts as a
proxy as well. So keep other containers out of the listed network, and list
the gateway only when the proxy runs on the host.

With two proxies in a row, for example TLS on the host in front of a proxy
in the Docker network, list both, or a network that holds both. DomainHaven
then gets `X-Forwarded-For: 198.51.100.7, 172.18.0.1` from `172.18.0.2`:
the client, then the host as the gateway of the network. With
`DOMAINHAVEN_TRUSTED_PROXIES=172.18.0.0/16` the log shows
`remote=198.51.100.7 via=172.18.0.2:…`. Each proxy in the chain has to pass
on the header it got from the one in front: Traefik does this for the
addresses in `forwardedHeaders.trustedIPs` of the entry point, Caddy for
those in `trusted_proxies`, and nginx with
`proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`.

List only your own proxies. `0.0.0.0/0` or `::/0` trusts every address, so
any client could choose the address the log shows for it; `serve` warns
about that at every start. It also warns about very large networks, IPv4
wider than `/8` and IPv6 wider than `/32`, which covers a list that holds
every address in parts, such as `0.0.0.0/1,128.0.0.0/1`. The address
appears in the log only: the delay for wrong credentials and the limit of
[concurrent requests](#concurrent-requests) count for the whole instance
either way (see [Authentication](#authentication)).
`DOMAINHAVEN_TRUSTED_PROXIES` is read from the environment only. An entry
that is neither an address nor a network, such as a host name or an address
with a port, stops the start with an error that names it, and so does a
network with bits set after the prefix length, such as `192.0.2.7/24`, so
that a typo does not trust a different network.

### Concurrent requests

DomainHaven handles at most 32 requests at the same time. While that many
are being answered, a further request gets `503 Service Unavailable` with
`Retry-After: 1` at once, and nobody is kept waiting. A request takes
milliseconds and a browser opens at most six connections, so in normal use
the limit is never reached; it keeps the memory and the number of threads
of the container within the limits of [`compose.yaml`](compose.yaml),
whatever arrives. `/healthz` is not counted, so the health check keeps
answering. The limit is fixed and the same with `DOMAINHAVEN_AUTH=basic`
and `none`. A reverse proxy in front can limit connections per client on
top of it.

`compose.yaml` sets `pids_limit: 128`. The value counts threads, not only
processes, and is four times the limit of 32 so that the requests, the
sync and the health check fit below it. If you set a limit with
`docker run --pids-limit` yourself, use 128 as well.

### Look-ups and manual syncs

Looking up a domain and adding one by hand ask RDAP. Together they go
through 20 times in a row; after that, one more every 15 seconds. When the
quota is used up, the answer is `429 Too Many Requests` with `Retry-After`
and the number of seconds to wait. A manual sync with `POST /api/sync`
signs in at every registrar account, so it starts at most once a minute;
earlier requests get `429` with `Retry-After`. The scheduled sync and the
sync after a change to an account are not affected. DomainHaven holds up to
1000 domains added by hand, archived ones included; domains from registrar
accounts do not count towards this. The limits are fixed and count for the
whole instance.

### Environment: prod and dev

`DOMAINHAVEN_ENV` says where an instance runs. `prod`, the default, puts
security first and is right for every instance that others can reach,
including one on your home network. `dev` is for working on DomainHaven on
your own machine and trades some of that hardening for convenience:

| | `prod` (default) | `dev` |
|---|---|---|
| Outbound connections | HTTPS only: ntfy, update check, security advisories, registrars, RDAP | `DOMAINHAVEN_NTFY_URL` may also be `http://`, for example a local ntfy without TLS; everything else stays HTTPS only |
| Sign-in password | At least twelve characters; `serve` does not start with a shorter one | Any password that is not empty |
| Version and commit in the UI | Only with sign-in | Also with `DOMAINHAVEN_AUTH=none` |
| Update and security notices | Through ntfy; in the UI only with sign-in | Through ntfy; in the UI also with `DOMAINHAVEN_AUTH=none` (see [Who sees which notices](docs/notifications.md#who-sees-which-notices)) |
| Default log level (`DOMAINHAVEN_LOG_LEVEL` overrides it) | `warn`: problems and warnings, plus the start line and the audit lines for changes | `debug` |
| Log content | Values from requests neutralised; never secret values, tokens, request bodies or the query string | The same |
| Responses with status 500 | Generic text; the reason is in the log only | The reason follows the generic text, neutralised like in the log |
| Security headers | Content Security Policy and the other headers as described in [docs/architecture.md](docs/architecture.md) | The same |
| Header of the UI | No note | A dashed **DEV – do not run publicly** note |
| Start | The banner and `env=prod` in the start line, at every log level; with `DOMAINHAVEN_AUTH=none` the warning above | The banner, `env=dev` in the start line and the warning `DEV – do not run publicly` |

`DOMAINHAVEN_LOG_LEVEL` (`debug`, `info`, `warn` or `error`) overrides the
default log level in both environments, so a `prod` instance can log at
`info` to follow syncs and requests, or at `debug` while you look for a
fault, and a `dev` instance can be quieter. Secret values and tokens are
never logged, at any level. Like `DOMAINHAVEN_AUTH`,
`DOMAINHAVEN_ENV` is read from the environment only, never from
`config.json`, and any value other than `prod`, `dev` or empty stops the
start with an error, so a typo does not switch an instance to `dev`.
`DOMAINHAVEN_AUTH=none` stays allowed in `prod`, for a reverse proxy that
handles the sign-in; the warning at every start remains.

## Add a registrar account

The quickest way is to set the credential variables of the account. At
start, DomainHaven reads the names of all environment variables, finds the
ones that follow this pattern and builds the accounts from them:

```
DOMAINHAVEN_<ADAPTER>_<NAME>_<SECRET>
DOMAINHAVEN_<ADAPTER>_<NAME>_<SECRET>_FILE
```

| Adapter | Variables (each also with `_FILE`) |
|---------|------------------------------------|
| INWX | `DOMAINHAVEN_INWX_<NAME>_USER`, `_PASSWORD`, optional `_TOTP_SECRET` |
| IONOS | `DOMAINHAVEN_IONOS_<NAME>_API_KEY` |
| OVHcloud | `DOMAINHAVEN_OVHCLOUD_<NAME>_APPLICATION_KEY`, `_APPLICATION_SECRET`, `_CONSUMER_KEY` |

For example, these two variables make the INWX account `inwx-main`:

```sh
docker run ... \
  -e DOMAINHAVEN_INWX_MAIN_USER_FILE=/run/secrets/inwx_user \
  -e DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE=/run/secrets/inwx_password \
  ghcr.io/domainhaven/domainhaven:0.1.0
```

- **Account id:** the adapter, a dash and `<NAME>` in lowercase with dashes
  instead of underscores: `DOMAINHAVEN_IONOS_SHOP_EU_API_KEY` becomes
  `ionos-shop-eu`. `<NAME>` may be left out for a single account per
  registrar: `DOMAINHAVEN_IONOS_API_KEY` becomes `ionos`.
- **Endpoint:** `DOMAINHAVEN_<ADAPTER>_<NAME>_ENDPOINT` chooses it, for example
  `DOMAINHAVEN_INWX_TEST_ENDPOINT=ote` or `DOMAINHAVEN_OVHCLOUD_MAIN_ENDPOINT=ca`.
  It is not a secret and has no `_FILE` variant.
- **Label:** `DOMAINHAVEN_<ADAPTER>_<NAME>_LABEL` names the account on the
  pages, for example `DOMAINHAVEN_INWX_MAIN_LABEL=INWX private`, with at most
  64 printable characters. Like the endpoint, it has no `_FILE` variant.
- **Without an API:** `DOMAINHAVEN_MANUAL_<NAME>_LABEL=Hetzner` adds the
  account `manual-<name>` for a registrar without an API (`DOMAINHAVEN_MANUAL_LABEL`
  adds `manual`), so its domains can be entered by hand under that account.
- **Incomplete sets:** if a required variable is missing, for example a user
  without a password, the account is still listed. The log says at start
  which variable is missing, and every sync of the account fails with the
  variable name, shown on the registrars page.
- **Typos:** a variable that starts like an account
  (`DOMAINHAVEN_INWX_...`) but matches no secret is reported in the log as
  `variable not recognised`.
- **Values:** at start DomainHaven only checks which variables are set; the
  values, and files behind `_FILE`, are read at each sync, so a rotated
  secret file takes effect at the next sync. No value appears in the log.
- **`config.json` comes first:** an account in `config.json` with the same id,
  or one that references one of the detected variables, replaces the
  detected one. Existing setups with `config.json` keep working unchanged.

The registrars page shows in the column *Origin* whether an account comes
from `config.json` or was detected. The adapter is always part of the name,
so DomainHaven never has to guess: it does not try a credential against
several registrars, which would send it to registrars it does not belong to.

Use `config.json` when you want your own variable names or account ids.
Write it on the **Registrars** page (below)
or by hand; the sections after that show both ways for each registrar.

### Manage accounts on the Registrars page

The **Registrars** page writes `config.json` for you, in the section
`// configured accounts`:

1. Set the credentials as environment variables (or their `_FILE` variants)
   when you start DomainHaven.
2. Choose the registrar, enter an account id such as `inwx-main`, a label
   and, where it applies, the endpoint. The form suggests the variable names
   from the account id, following the pattern above; change them if yours
   differ.
3. **Save account.** DomainHaven writes `config.json`, uses the account
   right away without a restart and starts a sync.

The list shows every account, from `config.json` and detected, and for each
referenced variable whether it is **set** or **not set**, never its value. A
variable you set after the start needs a restart, because the environment of
a container is fixed at start. **edit** changes an account (its id stays),
**remove** takes it out of `config.json`; its domains stay, marked *not
configured*, until you archive them (see [Sync](#sync)).
A detected account has **adopt into config.json** instead: it opens
the form with the detected values, and saving writes the account to
`config.json`, where its label can be changed. Nothing is ever changed at the
registrar.

The form accepts only variable names, never passwords or keys: a value
would end up as plain text in the data volume and its backups. Names must
start with `DOMAINHAVEN_` and the registrar of the account, for example
`DOMAINHAVEN_IONOS_` for an IONOS account, so an account only ever gets the
credentials of its own registrar. Names already in `config.json` stay valid
as long as the account keeps its registrar. For registrars without an API, such as
Hetzner, choose **No API (manual)**: the account needs no credentials and is
not synced; use its id or label as the account when you
[add its domains by hand](#add-domains-without-an-api).

## Add an INWX account

Set `DOMAINHAVEN_INWX_MAIN_USER` and `DOMAINHAVEN_INWX_MAIN_PASSWORD` (and
`DOMAINHAVEN_INWX_MAIN_TOTP_SECRET` for two-factor authentication), or their
`_FILE` variants; DomainHaven detects the account `inwx-main` (see
[Add a registrar account](#add-a-registrar-account)).

Alternatively, configure the account in `config.json` in the data directory.
The file holds only the names of the environment variables with the
credentials, never the credentials themselves:

```json
{
  "sync_interval": "6h",
  "accounts": [
    {
      "id": "inwx-main",
      "adapter": "inwx",
      "label": "INWX",
      "secrets": {
        "user": "DOMAINHAVEN_INWX_MAIN_USER",
        "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD",
        "totp_secret": "DOMAINHAVEN_INWX_MAIN_TOTP_SECRET"
      }
    }
  ]
}
```

Then set the variables when you start DomainHaven, for example
`-e DOMAINHAVEN_INWX_MAIN_USER=... -e DOMAINHAVEN_INWX_MAIN_PASSWORD=...`, or
use the `_FILE` variants with container secrets.

| Secret | Required | Purpose |
|--------|----------|---------|
| `user` | yes | INWX user name |
| `password` | yes | INWX password |
| `totp_secret` | no | Base32 seed of the two-factor authentication, only for accounts that use it |

If the account page shows `Error_2faSetupRequired`, INWX wants two-factor
authentication for the user before it answers: set it up at INWX and add its
seed as `totp_secret`. [docs/registrars/inwx.md](docs/registrars/inwx.md#troubleshooting)
explains this and the other INWX errors.

A separate INWX API user for DomainHaven is a good idea. To try it against the INWX test system (OTE) with an OTE account, add
`"endpoint": "ote"` to the account, or set
`DOMAINHAVEN_INWX_<NAME>_ENDPOINT=ote` for a detected one. Accounts from
every INWX website (`inwx.de`, `inwx.com`, `inwx.at`, `inwx.ch`, `inwx.es`)
use the same API, so there is nothing to choose per country (see
[docs/registrars/inwx.md](docs/registrars/inwx.md)).

## Add an IONOS account

Enable API access for your IONOS account and create an API key in the
[IONOS Developer Portal](https://developer.hosting.ionos.com/docs/getstarted)
of the country where your IONOS contract is (for example
`developer.hosting.ionos.de` for Germany or `developer.hosting.ionos.co.uk`
for the UK), because each portal signs in through its own market. All
markets share one API, so the account needs no country setting.
The key has two parts, a public prefix and a secret; DomainHaven needs both
in the form `prefix.secret`. Set `DOMAINHAVEN_IONOS_MAIN_API_KEY` (or its
`_FILE` variant) and DomainHaven detects the account `ionos-main`, or add the
account to `config.json`:

```json
{
  "id": "ionos-main",
  "adapter": "ionos",
  "label": "IONOS",
  "secrets": {
    "api_key": "DOMAINHAVEN_IONOS_MAIN_API_KEY"
  }
}
```

Then set `DOMAINHAVEN_IONOS_MAIN_API_KEY` (or
`DOMAINHAVEN_IONOS_MAIN_API_KEY_FILE`) when you start DomainHaven.

| Secret | Required | Purpose |
|--------|----------|---------|
| `api_key` | yes | IONOS API key as `prefix.secret` |

DomainHaven fetches the domain list and the domain details with the key.
Keep the key secret, like a password. IONOS provides no prices
and no registration date through the API (re-checked on 29 November 2026), so those fields stay empty. See
[docs/registrars/ionos.md](docs/registrars/ionos.md) for the API details and
the points not yet verified against a live account.

## Add an OVHcloud account

DomainHaven signs its requests to the OVHcloud API with an application key,
an application secret and a consumer key. Create all three at once on the
OVHcloud key creation page, <https://api.eu.ovhcloud.com/createToken/> (for
Canada, `api.ca.ovhcloud.com`). Give the consumer key these four access
rules for the domains and DNS zones, entered by hand, because the page
pre-fills `GET /*`:

| Method | Path |
|--------|------|
| `GET` | `/domain` |
| `GET` | `/domain/*` |
| `GET` | `/domain/zone` |
| `GET` | `/domain/zone/*` |

Replace `/` or `/*` with these four rules, so the key covers the domains and
DNS zones. The zone rules are reserved for a DNS view, so a new key is not
needed later. Set `DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_KEY`,
`DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_SECRET` and
`DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY` (or their `_FILE` variants) and
DomainHaven detects the account `ovhcloud-main`; for Canada also set
`DOMAINHAVEN_OVHCLOUD_MAIN_ENDPOINT=ca`. Or add the account to `config.json`:

```json
{
  "id": "ovhcloud-main",
  "adapter": "ovhcloud",
  "label": "OVHcloud",
  "endpoint": "eu",
  "secrets": {
    "application_key": "DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_KEY",
    "application_secret": "DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_SECRET",
    "consumer_key": "DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY"
  }
}
```

Then set the three variables (or their `_FILE` variants) when you start
DomainHaven.

| Setting | Required | Purpose |
|---------|----------|---------|
| `endpoint` | no | `eu` (default) or `ca`, the region of your OVHcloud account |
| `application_key` | yes | Application key |
| `application_secret` | yes | Application secret |
| `consumer_key` | yes | Consumer key with the four access rules above |

Keep the keys secret, like a password. OVHcloud has no
test system, and the API provides no prices or registration date, so those
fields stay empty. See [docs/registrars/ovhcloud.md](docs/registrars/ovhcloud.md)
for the API details and the points not yet verified against a live account.

## Supported registrars

| Registrar | Adapter | Reads |
|-----------|---------|-------|
| INWX | `inwx` | expiry, creation date, transfer lock, auto-renew, status, prices (renewal, registration, transfer) |
| IONOS | `ionos` | expiry, transfer lock, auto-renew, status |
| OVHcloud | `ovhcloud` | expiry, transfer lock, auto-renew, status |
| Any other | manual entry | what you enter, completed from RDAP |

Where a registrar returns no registration date, expiry date or status,
DomainHaven fills the gap from RDAP (see [Sync](#sync)).

## Sync

`serve` syncs all accounts when it starts and then every
`DOMAINHAVEN_SYNC_INTERVAL` (`sync_interval` in `config.json`)
(default `6h`, at least `1m`). Each account has a time limit:
`DOMAINHAVEN_ACCOUNT_TIME_LIMIT` (`account_time_limit`, default `6m`), plus
3 seconds for every domain at IONOS and OVHcloud (see
[Time limits](docs/architecture.md#time-limits)). To sync now, send an authenticated
`POST /api/sync` with the body `{}` and `Content-Type: application/json`,
like every `POST` of the API; it answers `202` when the sync starts, `409`
while one is running and `429` with `Retry-After` within a minute of the
last manual sync (see [Look-ups and manual syncs](#look-ups-and-manual-syncs)):

```sh
curl -u admin -X POST -H 'Content-Type: application/json' -d '{}' \
  https://domains.portfolio.example/api/sync
```

To sync once without the web server:

```sh
docker run --rm -v "$PWD:/src" -w /src -v domainhaven-data:/data \
  -e DOMAINHAVEN_INWX_MAIN_USER=... -e DOMAINHAVEN_INWX_MAIN_PASSWORD=... \
  golang:1.27 go run ./cmd/domainhaven sync
```

If an account fails, for example because of a wrong password, its error is
shown on the overview, the registrars page and the account page, and its
domains from the last successful sync are kept. The other accounts are synced
as usual. A sync never empties your list because of one account:

- **The account fails:** its domains stay as they were at the last
  successful sync, marked *sync failed*.
- **The account lists no domains at all**, although it had some: DomainHaven
  treats this like a failure and keeps the domains, because an empty answer
  is more likely a hiccup at the registrar. If the domains really left the
  account, archive them on their pages.
- **The account is no longer configured**, for example because a variable
  was renamed or an account was removed on the Registrars page: its domains
  stay, and the overview lists the account under `// needs a look` as
  *not configured*. Set it up again under the same id and the next sync
  brings its domains back to normal, without duplicates. Or remove them all at
  once: **Archive N domains** on the account's row in the overview or on the
  Registrars page archives every domain of this account after a confirmation,
  and the change history records it. They count as archived by you: they stay
  archived even if you set the account up again, and you can restore each one
  on its page. The same through the API, only for an account that is no longer
  configured: `POST /api/accounts/{id}/archive` with `{}` as the body.
- **The account no longer lists a domain:** the domain moves to the archive
  (see [Archive domains](#archive-domains)), with the date in its history,
  and its detail page says the sync archived it. If the registrar lists it
  again, the next sync restores it; a domain you archived yourself stays
  archived. If another of your accounts lists it in the same sync, it has
  moved, and only the new record stays. This also covers a renamed account:
  once the new account lists the domains, the records under the old id go.

If a registrar leaves the registration date, the expiry date or the status
empty (IONOS, for example, returns no registration date), DomainHaven asks
RDAP for that domain and fills only the empty fields. What the registrar
returns always wins. The pages mark a filled value with a small `rdap`
label, and `domains.json` names it under `filled_from`, for example
`"filled_from": {"created": "rdap"}`. A registration date is asked for once
and then kept; a filled expiry date or status is refreshed once a day.
Top-level domains without RDAP, such as `.de` and `.eu`, are skipped
quietly: their registries offer no RDAP, and DENIC publishes no
registration date, so such a gap stays empty. `DOMAINHAVEN_RDAP_ENABLED=false`
(`"rdap_enabled": false` in
`config.json`) switches this off together with the other RDAP lookups.

After each sync, DomainHaven writes `domains.json` and these pages:

- **Overview** (home page): one sentence such as "3 domains need a look."
  ("All domains are fine." only while nothing is listed below it),
  then `// needs a look`: one row for every failed registrar sync and every
  domain that is expired, due within 30 days, being transferred, unlocked
  or has no known expiry date, each with a hint what to do at the registrar, and the
  [notices](#notifications) with a **Dismiss** button. Each domain appears
  once. Below it, the domains without a finding or reminder as one collapsed line, the
  sync state as one line with a link to the registrars, and the dashboard:
  `// expiry` is one bar with the domains grouped by expiry (expired, within
  30 days, in 31–90 days, after 90 days) and the count of each group as
  text; expired and within 30 days link to the filtered **by expiry** list,
  and domains without a known expiry date are counted in a quiet note
  below. `// next 12 months` is a timeline with a mark for each expiry, a
  line for today and the number of expiries per month. Archived domains are
  left out. Last, `// recent changes` lists what changed in the last 30
  days (see [Change history](#change-history)).
- **Domains** (`?page=domains`): all domains with registrar, expiry date,
  days left, renewal cost and an **Attention** column that shows only what
  needs a look: transfer lock off, auto-renew off, unusual status codes.
  Lock, auto-renew and status are on each domain's page. Its tabs lead to
  **by expiry** (`?page=deadlines`) and **entered by hand**
  (`?page=manual`, with the RDAP data). On **all** and **by expiry** you can
  search, filter and sort the table; see
  [Search, filter and sort the domains](#search-filter-and-sort-the-domains).
- **Stats** (`?page=stats`): one sentence with the number of domains and
  how many expire in the next 12 months, then expiries per month for the
  next 12 months (expired and due-soon months marked), domains per registrar
  and per top-level domain, known renewal cost per year, the share of
  domains with transfer lock and auto-renew, registration dates by decade,
  renewals recorded per year (see [Price history](#price-history)), and a
  table per domain with registration date, age, expiry and the renewal price
  now, when the domain was added and at its last renewal. Prices come from
  the INWX API and from domains entered by hand; IONOS and OVHcloud return
  none. The page says how many are known. A link leads to the
  key for dashboards on the Registrars page.
- **Registrars** (`?page=registrars`): the accounts, their origin
  (`config.json` or detected) and their sync state, one page per account
  (`?page=account-<id>`), the key for dashboards under
  `// dashboard widget` (see [Homepage dashboard](#homepage-dashboard)), and
  the configured accounts with the form to add,
  change, remove and adopt them (see
  [Manage accounts on the Registrars page](#manage-accounts-on-the-registrars-page)).
- **Domain details** (`?page=domain-<name>`, for example
  `?page=domain-xn--mnchen-3ya.example`): one page per domain, reached by
  clicking a domain name anywhere; see [Domain details](#domain-details).
  The summary is always visible; the sections below are folded, each with a
  line on what it holds. Status codes open by themselves during a transfer.
  Its `// archive` section hides a domain you have let go; see
  [Archive domains](#archive-domains).

The interface follows the system's light or dark mode. Its design is
described in [docs/ui-design.md](docs/ui-design.md).

### Search, filter and sort the domains

Above the tables on **Domains** and **by expiry**:

- **Search** finds domains by name (also in Unicode, such as `bücher`),
  account and the notes of domains entered by hand. Several words must all
  match. Press `/` anywhere on the page to jump to the search field. With
  more than 200 domains the list updates when you pause typing.
- **Filters** opens a panel below the search field; it reads *Filters (2)*
  while two filters are set. The filters narrow the table to one account,
  one top-level domain, one source (`API`, `manual` or `manual, RDAP`) and
  domains with or without a known renewal price. Under *Show only* you can
  tick *due soon* (within 30 days), *expired*, *unlocked* and *auto-renew
  off*; with several ticked, a domain appears if it has at least one of them.
- **Sort** by clicking a column heading: domain, account, expiry, days left
  and renewal price. A second click reverses the order. Domains without a
  value come last either way; prices in different currencies are grouped by
  currency.

**View** switches between a table and a compact list. Your choice is kept
in the browser; without one, phone screens get the compact list.

A line next to the search field says how many domains are shown, such as
"4 of 11 domains", and screen readers announce it. The search, filters and
sort order are kept in the address, so you can bookmark or share a view:

```text
?page=domains&q=shop&tld=de&status=soon,expired&sort=days&order=desc
```

| Parameter | Values |
| --- | --- |
| `q` | search text |
| `account` | an account id, for example `inwx-main` |
| `tld` | a top-level domain without the dot, for example `de` |
| `source` | `api`, `manual` or `manual-rdap` |
| `price` | `yes` (known) or `no` (not known) |
| `show` | `archived` for the archived domains (see [Archive domains](#archive-domains)) |
| `status` | comma-separated: `soon`, `expired`, `unlocked`, `renew-off` |
| `sort` | `name`, `account`, `expiry`, `days` or `price` |
| `order` | `desc` for the reverse order; ascending is the default |
| `view` | `compact`; the table is the default |

Values that do not occur in the table are ignored. Everything runs in the
browser; without JavaScript the pages show the full table.

### Domain details

Every domain name in the overview, the domain tables, the stats and the
account pages links to the domain's own page. Under the name, a summary shows
the expiry date with days left, the transfer lock, auto-renew, the account
and, when the domain needs a look, the next step. Below it, each section names
its source once; a value from another source is marked *rdap* or *by hand*.
What is not known is listed in one quiet line instead of as empty rows.

- **Registration:** registration date, last change and, for domains entered by
  hand, when they were entered. When the registrar data was last fetched is on
  the overview and the registrars page.
- **Status codes**, each with a short explanation, for example
  `clientTransferProhibited`: "The registrar blocks transfers to another
  registrar (transfer lock)."
- **Name servers** from RDAP.
- **Prices:** the current prices and the renewal price when the domain was
  added and at its last renewal.
- **History:** every recorded change, newest first, with the value before
  and after, prices included; see [Change history](#change-history).
- **Notes** of domains entered by hand.
- **Contacts (RDAP):** registrant, admin and tech contact, as far as the
  registry publishes them. Most registries redact personal data; a role is
  shown with its published fields, as *redacted* or as *not published*.
  For `.de` and `.eu`, whose registries publish no contacts and offer no
  RDAP, the page says so. For `.com` and `.net` the registry lists only the
  registrar; the contacts are held by the registrar.
- **Check with external tools:** links to SSL Labs, VirusTotal, Shodan and
  PageSpeed Insights with the domain filled in. Each check starts when you
  open its link.
- **Archive:** hide the domain from lists and reminders, or restore it; see
  [Archive domains](#archive-domains).

The sync fetches contacts and name servers through RDAP once a week per
domain and keeps them in `contacts.json` in the data directory, behind the
same sign-in as the rest of the interface. The file is a cache; deleting it
is safe. A domain added by hand gets its contacts at the next sync.

### Archive domains

Archive a domain you have let go, so that it stops showing up without
losing what DomainHaven knows about it. On the domain's detail page,
`// archive` has the button **Archive domain**: hide this domain from lists
and reminders. You can restore it at any time with **Restore domain** on
the same page. After the page reloads, a line says what happened.

An archived domain:

- is left out of the overview, **by expiry**, **entered by hand**, the
  stats and the account pages, and of any future reminders;
- stays on **Domains**, hidden until you choose *Show: archived*
  above the table (`?page=domains&show=archived`), marked *archived* next to
  its name;
- keeps its data, its change and price history and its detail page; archiving
  and restoring appear in its history;
- is no longer looked up through RDAP: its last RDAP data, contacts and name
  servers stay as they are;
- is archived by the sync when its registrar account no longer lists it
  (see [Sync](#sync));
- stays archived when its registrar still returns it at the next sync. The
  sync keeps its data up to date in the background.

If a domain occurs in more than one account, archiving archives all its
records, and restoring restores them all. DomainHaven stores the archive
as `archived_at` in `domains.json`.

The same works through the API, with an empty JSON object as the body:

```sh
curl -u "admin:$password" -H 'Content-Type: application/json' -d '{}' \
  http://localhost:8080/api/domains/old-shop.example/archive
curl -u "admin:$password" -H 'Content-Type: application/json' -d '{}' \
  http://localhost:8080/api/domains/old-shop.example/restore
```

Use the Punycode form of the name, as in the address of its detail page.

## Notifications

The step-by-step guide is [docs/notifications.md](docs/notifications.md):
setting up ntfy on ntfy.sh or your own server, choosing a topic and a token,
the events, the notices in the UI and who sees them, and troubleshooting.

**In the UI.** The overview lists notices under `// needs a look` when a domain
is about to expire, a registrar sync failed, a new version is out or a
security notice covers the running version, and the header shows how many
there are. **Dismiss** hides a notice until something new happens, for
example the next reminder day; dismissed notices are kept in `notices.json`
in the data directory. The notices need no setup and do not depend on ntfy.
With `DOMAINHAVEN_AUTH=none` in `prod`, the UI shows only the expiry and
sync notices: update and security notices would tell anyone who reaches the
address which version runs and where it is weak (see
[Who sees which notices](docs/notifications.md#who-sees-which-notices)).

**Through ntfy.** DomainHaven can send the same events to an
[ntfy](https://ntfy.sh) topic, so your phone or desktop tells you when a
domain is about to expire or a registrar sync fails. They are off until you
set a topic:

```sh
docker run ... \
  -e DOMAINHAVEN_NTFY_TOPIC=domainhaven-k8x2q7wz \
  -e DOMAINHAVEN_BASE_URL=https://domains.portfolio.example \
  ghcr.io/domainhaven/domainhaven:0.1.0
```

Subscribe to the same topic in the ntfy app or web app. On the public
server `ntfy.sh`, anyone who knows a topic name can read it, so choose a
long, hard-to-guess name, or use a topic with access control and a token.
DomainHaven does not log the topic. If the topic on `ntfy.sh` is shorter
than 16 characters and no token is set, it warns at start with
`the ntfy topic is short for the public server`.

| Variable | `config.json` key | Default | Purpose |
|----------|-------------------|---------|---------|
| `DOMAINHAVEN_NTFY_TOPIC` | `ntfy_topic` | – | Topic to publish to: 1 to 64 letters, digits, `-` or `_`. Without it, notifications are off |
| `DOMAINHAVEN_NTFY_URL` | `ntfy_url` | `https://ntfy.sh` | Your ntfy server, with `https://` (`http://` only with [`DOMAINHAVEN_ENV=dev`](#environment-prod-and-dev)); a path such as `https://portfolio.example/ntfy` works behind a reverse proxy |
| `DOMAINHAVEN_NTFY_TOKEN` | – | – | Access token for a protected topic (`tk_...`), also as `DOMAINHAVEN_NTFY_TOKEN_FILE`. Environment only, never logged |
| `DOMAINHAVEN_NTFY_PRIORITY` | `ntfy_priority` | by message | One priority for every message: `1` to `5`, or `min`, `low`, `default`, `high`, `max` |
| `DOMAINHAVEN_NTFY_TAGS` | `ntfy_tags` | – | Extra tags for every message, comma-separated, for example `domains,homelab` |
| `DOMAINHAVEN_NOTIFY_DAYS` | `notify_days` | `30,14,7,1` | Days before expiry at which a reminder comes, comma-separated; `none` switches expiry reminders off. Also the reminders in the [calendar feed](#calendar-subscription) |
| `DOMAINHAVEN_BASE_URL` | `base_url` | – | Address of the UI as your browser opens it, with `https://` or `http://`. With it, a tap on a notification opens the domain or account page |

The environment overrides `config.json`, as for the other settings. An
invalid value stops `serve` and `sync` at start with the reason.

**What is sent.** After each sync:

- **Expiry reminders** for every domain whose expiry date reaches one of the
  days in `DOMAINHAVEN_NOTIFY_DAYS`, for example "portfolio.example expires in 14
  days", with the expiry date, the registrar account or "Entered by hand",
  and whether auto-renew is on. Each day comes once per domain and expiry
  date. If several are reached at once, for example after the container was
  stopped for a while, only the nearest one comes. One more message says
  when a domain has expired. A renewal changes the expiry date and starts
  the reminders again. Archived domains and domains without a known expiry
  date get none. Reminders within 7 days and after expiry have high
  priority. If more than five are due in one sync, for example the first
  time with a large portfolio, they come as one message with a list.
- **Sync failures:** "Sync failed: INWX" when an account fails, once until
  its sync works again, and then "Sync working again: INWX" at low
  priority. The message names the account, the registrar and the time; the
  error itself is on the account page, so no credential and no registrar
  response leave DomainHaven.
- **New version:** "DomainHaven 0.2.0 is available" at low priority, linked
  to the release notes, once per version, from the daily
  [update check](#version-and-updates) of a release image, with
  `DOMAINHAVEN_UPDATE_CHECK=version` or `all`.
- **Security notice:** "Security notice for DomainHaven 0.1.0" at high
  priority when an advisory or a `HIGH` or `CRITICAL` vulnerability for the
  running version appears, once per advisory or vulnerability, from the same
  daily check, with `DOMAINHAVEN_UPDATE_CHECK=security` or `all`.

The UI shows the same events as notices on the overview, whether or not
ntfy is on; update and security notices only with sign-in, or in `dev`.

What was sent is kept in `notifications.json` in the data directory (update
and security notices in `cache/update-check.json`). A message that could
not be sent is tried again at the next sync or check.

**Check your setup** with a test message:

```sh
docker exec domainhaven domainhaven notify-test       # docker run
docker compose exec domainhaven domainhaven notify-test
```

It prints `test notification sent to https://ntfy.sh` or the reason it
failed, for example a token without access to the topic. This is a command
rather than a button so that it works without the UI and shows errors right
where you run it.

ntfy is reached over HTTPS only, with a timeout, and a failed request is
tried up to three times within a few seconds. For a self-hosted ntfy
server, put it behind TLS, as you would for DomainHaven itself. For a local
ntfy without TLS during development,
[`DOMAINHAVEN_ENV=dev`](#environment-prod-and-dev) also accepts `http://`.

## Calendar subscription

DomainHaven offers the expiry dates as a calendar feed (iCalendar, RFC 5545)
that Apple Calendar, Google Calendar, Outlook, Thunderbird and other
calendar apps can subscribe to. Each active domain with a known expiry date
is one all-day event on that date, for example "portfolio.example expires", with
the registrar account or "Entered by hand", whether auto-renew is on and,
with `DOMAINHAVEN_BASE_URL` set, a link to the domain's page. Archived
domains are left out.

**Subscribe.** Open **Deadlines** (on the domains page, *by expiry*);
**// calendar** sits above the list. The first time, choose *Create link*. *Copy link* copies the subscription link, and
*Open in calendar app* hands it to the calendar app of your system
(`webcal://`). In Google Calendar, add it under *Other calendars → From
URL*. Calendar apps fetch the feed again every few hours; DomainHaven
suggests six.

**Reminders.** Each event has one reminder per day in
`DOMAINHAVEN_NOTIFY_DAYS` (default `30,14,7,1`), at 09:00 in the calendar's
time zone, for example "portfolio.example expires in 14 days". `none` leaves the
events without reminders. The setting applies whether or not ntfy is on.
Some calendar apps, Google Calendar among them, ignore reminders in
subscribed calendars and use their own.

**Access.** Calendar apps handle Basic Auth poorly, so the link carries a
secret key: `https://domains.portfolio.example/calendar.ics?token=…`. The key is
256 bits from the system's random source, created when you choose
*Create link* for the first time and kept in `calendar.json` in the data
directory. It
is compared in constant time and never logged; the access log leaves out
query strings. The link works without signing in, so keep it secret, like
a password: anyone who has it sees your domains and their expiry dates. The
feed contains no version information.

- With Basic Auth (the default), `/calendar.ics` also works without the key
  for a client that signs in with the normal credentials. Wrong credentials
  wait there as everywhere else (see [Authentication](#authentication)).
- With `DOMAINHAVEN_AUTH=none`, the feed is open like the rest of the UI.

**New link.** If the link got out, create a new one with *Create new link*
on the by-expiry page, or from the command line:

```sh
docker exec domainhaven domainhaven calendar-reset       # docker run
docker compose exec domainhaven domainhaven calendar-reset
```

The old link stops working at once, also while DomainHaven runs, and a
calendar app that still uses it gets `403 Forbidden` (with
`DOMAINHAVEN_AUTH=none` the feed stays open to everyone). Subscribe again with
the new link from the by-expiry page; the command does not print it, so the
key does not end up in a terminal log. Each new link is recorded as an
audit line (`calendar.link_renewed`) at every log level, without the key:
a link created on the by-expiry page in the log of the server, a link
created with the command in the output of the command.

## Homepage dashboard

DomainHaven shows its key figures as a widget on a dashboard such as
[Homepage](https://gethomepage.dev): the number of domains, how many expire
within 30 days, how many need a look, and when the last sync ran and
whether it worked. `GET /api/summary` answers with these figures as JSON,
and the Custom API widget of Homepage (`customapi`) displays them. Homepage
fetches them on its own server, not in the browser.

**Access.** There are two ways for the dashboard to sign in:

- **With the dashboard key (recommended).** Open **Registrars** and scroll
  to **// dashboard widget**; the first time, choose *Create key*. *Copy key*
  copies it. The dashboard sends it in the header
  `Authorization: Bearer <key>`. The key is 256 bits from the system's
  random source, created with *Create key* and kept in `summary.json` in the
  data directory. It is compared in constant time and never logged. It opens
  `/api/summary` and nothing else, without signing in: keep it secret, like
  a password.
- **With the normal credentials.** `username` and `password` in Homepage
  send Basic Auth. This works as well, but then the dashboard holds the
  full sign-in of DomainHaven.

With `DOMAINHAVEN_AUTH=none`, `/api/summary` is open like the rest of the UI
and needs neither.

**Configure Homepage.** Put the key into the environment of the Homepage
container, for example `HOMEPAGE_VAR_DOMAINHAVEN_KEY=…`, or into a file that
`HOMEPAGE_FILE_DOMAINHAVEN_KEY` names; Homepage replaces
`{{HOMEPAGE_VAR_DOMAINHAVEN_KEY}}` (or `{{HOMEPAGE_FILE_DOMAINHAVEN_KEY}}`)
in its configuration with it. Then add DomainHaven to `services.yaml`:

```yaml
- Domains:
    - DomainHaven:
        icon: mdi-web
        href: https://domains.portfolio.example
        description: Domain portfolio
        siteMonitor: http://domainhaven:8080/healthz
        widget:
          type: customapi
          url: http://domainhaven:8080/api/summary
          # The figures change with each sync; every five minutes is plenty
          refreshInterval: 300000
          headers:
            Authorization: Bearer {{HOMEPAGE_VAR_DOMAINHAVEN_KEY}}
          mappings:
            - field: domains
              label: Domains
              format: number
            - field: expiring_soon
              label: Within 30 days
              format: number
            - field: sync.failed
              label: Failed syncs
              format: number
            - field: sync.last_attempt
              label: Last sync
              format: relativeDate
```

`href` is the address you open DomainHaven under in the browser. `url` and
`siteMonitor` are the address under which Homepage reaches DomainHaven;
here both run in the same Docker network and DomainHaven's service is called
`domainhaven`. DomainHaven answers only under its own
[host names](#host-names), so add that name to its environment:
`DOMAINHAVEN_ALLOWED_HOSTS=domainhaven`. Without it, the widget shows an
error and DomainHaven's log names the refused host. An IP address, or the
public name behind your reverse proxy, needs no setting.

The block view shows four fields at most. For more, use the list view, for
example with the next domain to expire, the sync result and the renewal
cost:

```yaml
        widget:
          type: customapi
          url: http://domainhaven:8080/api/summary
          refreshInterval: 300000
          headers:
            Authorization: Bearer {{HOMEPAGE_VAR_DOMAINHAVEN_KEY}}
          display: list
          mappings:
            - field: needs_attention
              label: Need a look
              format: number
            - field: next_expiry.domain
              label: Next to expire
              additionalField:
                field: next_expiry.expires
                format: relativeDate
            - field: sync.state
              label: Last sync
              remap:
                - value: ok
                  to: OK
                - value: failed
                  to: Failed
                - value: none
                  to: No registrar account
              additionalField:
                field: sync.last_attempt
                format: relativeDate
            - field: renewal_cost.EUR
              label: Renewal cost per year
              suffix: EUR
```

As long as no renewal price is known in a currency, its row shows
"null EUR". Leave out the last mapping until a price is known, or set the
currency to one your prices are in.

To list the accounts whose last sync failed, use a second widget with
`display: dynamic-list`; it shows "No items found" while every sync works:

```yaml
          display: dynamic-list
          mappings:
            items: sync.failed_accounts
            name: name
            label: id
```

**The figures.** The numbers are the same as on the overview and the stats
page; archived domains are left out.

| Field | Content |
|-------|---------|
| `domains` | Active domains |
| `expiring_soon` | Domains that expire within 30 days, today included |
| `expired` | Domains past their expiry date |
| `no_expiry` | Domains without a known expiry date |
| `unlocked` | Domains with the transfer lock off |
| `needs_attention` | Domains under `// needs a look` on the overview: expired, due within 30 days, being transferred, unlocked or without expiry date |
| `next_expiry` | `domain` (in Unicode), `expires` and `days_left` of the next domain to expire; `null` if there is none |
| `sync.state` | `ok`, `failed` (at least one account failed at its last sync) or `none` (no registrar account, for example only domains entered by hand) |
| `sync.last_attempt` | Time of the last sync; `null` before the first one |
| `sync.accounts`, `sync.failed` | Number of registrar accounts, and how many failed at their last sync |
| `sync.failed_accounts` | `id`, `name` and `last_success` of each failed account; the account page shows the error |
| `renewal_cost` | The known renewal prices per year, summed per currency, for example `{"EUR": "123.40"}` |
| `renewal_cost_known` | Number of domains with a known renewal price |

```json
{
  "domains": 42, "expiring_soon": 3, "expired": 0, "no_expiry": 1,
  "unlocked": 1, "needs_attention": 5,
  "next_expiry": {"domain": "münchen.example", "expires": "2027-01-02T00:00:00Z", "days_left": 18},
  "sync": {"state": "failed", "last_attempt": "2026-12-15T06:00:12Z", "accounts": 3, "failed": 1,
           "failed_accounts": [{"id": "ionos-main", "name": "IONOS", "last_success": "2026-12-14T18:00:09Z"}]},
  "renewal_cost": {"EUR": "123.40", "USD": "12.00"},
  "renewal_cost_known": 12
}
```

**New key.** If the key got out, create a new one with *Create new key* on
the registrars page, or from the command line:

```sh
docker exec domainhaven domainhaven summary-key-reset       # docker run
docker compose exec domainhaven domainhaven summary-key-reset
```

The old key stops working at once, also while DomainHaven runs, and a
dashboard that still sends it gets `401 Unauthorized`. Copy the new key
from the registrars page into the dashboard; the command does not print it.
Each new key is recorded as an audit line (`summary.key_renewed`) at every
log level, without the key.

## Add domains without an API

Some registrars, such as Hetzner, have no API for domains. Add those domains
by hand on the **Add domain** page:

1. **Look up** the name. DomainHaven converts Unicode names to punycode,
   checks that the name is a registrable domain (not `co.uk`, not
   `www.portfolio.example`), checks the domains of each registrar account with an
   API from its last sync to see whether it already manages the domain, and
   asks RDAP what the registry knows. Nothing is saved.
2. **Save** it (the form appears after the look-up and already holds the
   name) with the account (for example `Hetzner`) and, if you like, the
   expiry date, the yearly renewal cost and notes.

At every sync DomainHaven asks RDAP again and shows the registrar, status,
name servers and expiry date from the registry. An expiry date from RDAP
takes precedence over the one you entered. Some registries, for example
those of `.de` and `.eu`, offer no RDAP; for them the date you entered is
used.

The same works through the API, with `Content-Type: application/json`. The name
below is a placeholder: use a domain of your own, because reserved names such
as `.example` are refused:

```sh
curl -u "admin:$password" -H 'Content-Type: application/json' \
  -d '{"domain": "münchen.example"}' http://localhost:8080/api/domains/lookup
curl -u "admin:$password" -H 'Content-Type: application/json' \
  -d '{"domain": "münchen.example", "account": "Hetzner", "expires": "2027-03-01", "renewal": "12.50", "currency": "EUR"}' \
  http://localhost:8080/api/domains
```

Besides ASCII, names may contain Latin letters such as `ä`, `ö`, `ü`, `ß`,
`é` or `ñ`. Other scripts are not supported yet. See
[domain normalisation](docs/architecture.md#domain-normalisation) for the
reasons.

For this, DomainHaven downloads two reference files and keeps them in
`/data/cache/`: the RDAP bootstrap file of the IANA (daily) and the
[public suffix list](https://publicsuffix.org/) (weekly). It contacts RDAP
servers only if they are listed in the IANA file, and pauses a server that
answers `429 Too Many Requests` for as long as its `Retry-After` asks. To
switch RDAP off, for manual domains and for filling registrar gaps, set
`DOMAINHAVEN_RDAP_ENABLED=false` (`"rdap_enabled": false` in
`config.json`).

## Change history

DomainHaven keeps track of what changes on each domain and shows it on the
domain's detail page under `// history`, newest first, with the value before
and after, for example "Expiry date 1 Mar 2027 → 1 Mar 2028". The overview
lists the changes of the last 30 days under `// recent changes` (up to
eight, without prices); the section appears only when something changed.

Every sync, every domain entered by hand and every archive or restore
records:

| Change | When |
|--------|------|
| `added` | A record appears for the first time: a new domain at a registrar or a domain entered by hand |
| `removed` | A registrar no longer lists the domain |
| `changed` | A field has a new value: expiry date, registration date, transfer lock, auto-renew, status, account (a domain that moved from one account to another), notes, name servers, or contacts |
| `archived`, `restored` | You archived or restored the domain |

Prices are part of the same timeline: the entries of the
[price history](#price-history) appear next to the other changes, with the
amount before and after. They are stored once, in the price history.

- **Values:** dates, lock and auto-renew as before and after. Name servers
  and contacts come from the RDAP data refreshed once a week; for contacts,
  the history names the roles that changed (registrant, admin, tech), never
  names, e-mail addresses or other personal data, because `domains.json` is
  served by the API.
- **Start:** after an update, the first sync sets the start of the history
  and records nothing, so an existing portfolio does not show a flood of
  changes. The detail page says since when DomainHaven keeps track.
- **Storage:** in `domains.json` under `changes`, a map from domain name to
  its entries, and `history_since`. Unchanged values write nothing, so the
  history stays small; it is capped at 200 entries per domain, keeping the
  first. It stays in place when a domain disappears from a registrar.

## Price history

DomainHaven keeps a small price history per domain in `domains.json`
(under `prices`). A price comes from the registrar API (INWX) or from the
renewal cost entered by hand. An entry is written only when something
happens:

| Event | When |
|-------|------|
| `added` | The first known price of a kind (renewal, registration, transfer) for a domain, usually when it first appears in DomainHaven |
| `renewed` | The expiry date moved forward by at least a day since the last sync; the entry holds the renewal price that applied before, and the new expiry date |
| `changed` | A price differs from the last entry of the same kind; only with `price_history` on |

Each entry has the time, the event, the kind, the amount as a decimal string
(never a floating-point number), the currency, the source (`registrar`,
`manual` or `unknown`) and the account. Unchanged prices write nothing, so
the history stays small; it is capped at 200 entries per domain, keeping the
first. It stays in place when a domain disappears from a registrar.

`DOMAINHAVEN_PRICE_HISTORY` (`price_history` in `config.json`) is `true` by
default. Set it to
`false` to record only `added` and `renewed`.

`DOMAINHAVEN_PRICES_WITH_VAT` (`prices_with_vat` in `config.json`) is `true`
by default: where a registrar
API can return prices with or without VAT, DomainHaven asks for prices
including VAT. Set it to `false` for net prices; the UI marks
them "excl. VAT". Every price records which one it is (`vat`: `included` or
`excluded`; empty for prices entered by hand). Switching the option changes
the amounts, so with `price_history` on the next sync records a `changed`
entry. Totals on the stats page add up whatever was fetched, so keep the
option the same for all accounts.

INWX prices are read from the account's price list (`domain.getPrices`) in
the same session as the domain list, once per sync, in the account's
currency. INWX returns them unrounded, for example `4.6529` EUR for a `.de`
renewal including 19 % VAT (`3.91` net). If the
price list cannot be read, the sync still succeeds and the prices stay
unknown until the next sync. See [docs/registrars/inwx.md](docs/registrars/inwx.md#prices).

## Version and updates

When sign-in is on, the footer of every page shows the version that runs,
for example `DomainHaven 0.1.0 · 1a2b3c4`. The version links to its release
notes, the short commit to the source code on GitHub. An `edge` image
shows `DomainHaven edge` with its commit, a build from
source `DomainHaven dev`.
`domainhaven version` prints the same on the command line.

With `DOMAINHAVEN_AUTH=none` the UI shows no version and no commit, and no
response gives them away: anyone who reaches the address would otherwise
see which version runs. Only with
[`DOMAINHAVEN_ENV=dev`](#environment-prod-and-dev) does the footer show them
without sign-in. `/healthz` answers `ok` only, in either mode.

A release image can check once a day whether a newer version is out and
whether known security problems affect the version that runs. The check is
off by default, so DomainHaven does not contact GitHub unless you choose
to. Set `DOMAINHAVEN_UPDATE_CHECK` (or `"update_check"` in `config.json`)
to what it should ask for:

| Value | Asks for |
|-------|----------|
| `off` (default) | nothing; no connection to GitHub (the vulnerabilities the image carries still show, see below) |
| `version` | new versions |
| `security` | security advisories and known vulnerabilities of the running version |
| `all` | both |

With `off` you learn about security fixes only by watching the releases
yourself, so we recommend `all`, or at least `security`. Any other value,
`true` and `false` included, stops the start with an error. At start the log
names the mode and every address the check contacts.

The results go to
[ntfy](#notifications) and to the notices on the overview; the notices only
with sign-in, or with [`DOMAINHAVEN_ENV=dev`](#environment-prod-and-dev)
(see [Who sees which notices](docs/notifications.md#who-sees-which-notices)):

- **New version** (`version`, `all`): one message per new version, for
  example "DomainHaven 0.2.0 is available", linked to the release notes.
- **Security advisories** (`security`, `all`) published in the DomainHaven repository that cover
  the running version, with the version that fixes them, or "no fix released
  yet".
- **Known vulnerabilities in the image** of the running version, in every
  mode, `off` included: the image carries its SBOM, the findings of a Trivy
  scan (SARIF) and the maintainers' VEX decisions under `/usr/share/sbom/`,
  so the instance reads them at start without a connection (see
  [Releases](docs/releases.md#known-vulnerabilities-sbom-findings-and-vex)).
  Every `HIGH` or `CRITICAL` vulnerability becomes a notice on the overview.
  With `security` or `all` it names the release that no longer lists it, if
  there is one, and also goes to ntfy; with `off` or `version` it names the
  version of the package that fixes it, because the instance does not ask
  which release has it. Findings rated `MEDIUM` and `LOW` stay in the file.
  The list is the state **when the image was built**, and each notice says
  so: "Known vulnerabilities as of 2 Dec 2026, when this image was built." A
  vulnerability that is published later reaches you through a newer image or
  a published security advisory, so keep the image up to date. The log names
  the build date at start (`known_up_to`).

Advisories and vulnerabilities come in one message, "Security notice for
DomainHaven 0.1.0", at high priority. Each version, advisory and
vulnerability is sent once; what was sent is kept in
`/data/cache/update-check.json`, so a restart sends nothing again and only
something new leads to a new message. A message that could not be sent is
tried again at the next check.

Without ntfy, the log says at `INFO` that an update is available (with its
version) or that security notices exist for the running version (how many
advisories and vulnerabilities, and the version with the fix), without
naming them. The details are in the notices on the overview (with sign-in),
or set `DOMAINHAVEN_NTFY_TOPIC` to get them as messages.

For this, DomainHaven contacts `api.github.com` once a day:

- It sends HTTPS `GET` requests, without sign-in and without cookies, to
  - `https://api.github.com/repos/domainhaven/domainhaven/releases/latest`
    (every mode except `off`; with `security` only to know which release
    fixes a finding, without a notice about the new version),
  - with `security` or `all` also
    `https://api.github.com/repos/domainhaven/domainhaven/security-advisories?state=published&per_page=100`,

  The vulnerabilities of the running version are read from the image, and
  those of a newer release from its release notes in the answer of
  `releases/latest`; neither needs another request. No other host is allowed.

  The headers name the program and its version
  (`User-Agent: domainhaven/0.1.0 (+https://github.com/domainhaven/domainhaven)`)
  and repeat the `ETag` of the last answer, so an unchanged answer costs
  nothing. Nothing about your domains, accounts or settings is sent; GitHub
  sees the IP address the request comes from, as with any connection.
- It keeps the answers in `/data/cache/update-check.json`, so restarts do not
  ask again. After a failure it waits an hour before the next try.
- Edge and source builds do not check: they sit between two releases, so
  neither the latest release nor a release's list of vulnerabilities says
  anything about them, and an edge build is never told that a release is
  "available". The edge image is scanned with Trivy before it is published
  instead (see [Checks](docs/checks.md)).
  What an edge build can tell without the network is its age, counted
  from the date of the commit it was built from:
  once it is more than 30 days old, it writes
  `this build has no version number and is old` at `WARN` with `commit_date`
  and `age_days`, at start or at the moment it gets that old while
  running, and the UI shows a notice with the same message when sign-in
  is on (or with `DOMAINHAVEN_ENV=dev`). A dismissed notice comes back
  after another 30 days. Pull the current image, or switch to a release.
  A build from source does the same if it was built with a date
  (`--build-arg DATE=…`). The hint does not depend on
  `DOMAINHAVEN_UPDATE_CHECK`.
- If GitHub cannot be reached, the log notes it once at `WARN` (later
  failures at `DEBUG`).

To switch the check off again, set `DOMAINHAVEN_UPDATE_CHECK=off` or remove
it. Notices already in the cache file are not shown any more: the UI and ntfy
follow the mode, not the cache.

## Preview with sample data

[`examples/preview/`](examples/preview/) holds a small, fictional data set.
To look at the interface without a registrar account, run from the
repository root:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD:/src" -w /src \
  -v domainhaven-preview:/data \
  -e DOMAINHAVEN_AUTH=none \
  golang:1.27 sh -c 'cp examples/preview/config.json examples/preview/domains.json examples/preview/contacts.json /data/ && go run ./cmd/domainhaven serve -no-sync'
```

`serve -no-sync` renders the pages from `domains.json` once and does not
sync. The same works with the image; the first command copies the sample
data into the volume and hands it to the image's user:

```sh
docker run --rm -v domainhaven-preview:/data -v "$PWD/examples/preview:/seed:ro" \
  docker.io/library/busybox:1.37 \
  sh -c 'cp /seed/config.json /seed/domains.json /seed/contacts.json /data/ && chown -R 65532:65532 /data'
docker run --rm --read-only -p 127.0.0.1:8080:8080 -v domainhaven-preview:/data \
  -e DOMAINHAVEN_AUTH=none \
  domainhaven:local serve -no-sync
```

## Development

Go and Node.js run in their official images; nothing needs to be installed
besides Docker. Run the commands from the repository root.

Run all checks of the Go and JavaScript code the way CI runs them (gofmt,
go vet, golangci-lint with gosec, tests with the race detector, JavaScript
tests, Biome, the type check, govulncheck):

```sh
scripts/check.sh
```

`scripts/check.sh e2e` runs the browser tests of the UI in [`e2e/`](e2e/)
(Playwright in Chromium, Firefox and WebKit), `scripts/check.sh workflows` checks the GitHub Actions workflows (actionlint,
zizmor), `scripts/check.sh image` builds the image and scans it and the
`Dockerfile` with Trivy. What is checked where, and how vulnerabilities are
reported: [Checks](docs/checks.md) and [SECURITY.md](SECURITY.md).

The single steps by hand. Format, vet and test the Go code:

```sh
docker run --rm -v "$PWD:/src" -w /src golang:1.27 \
  sh -c 'test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...'
```

Test the JavaScript of the user interface with the test runner built into
Node.js, which needs no packages (Biome, TypeScript and Playwright from
`package.json` are only for the checks above):

```sh
docker run --rm -v "$PWD:/src" -w /src node:26-alpine \
  node --test --experimental-test-coverage \
  --test-coverage-include='web/assets/js/core*.js' \
  --test-coverage-lines=100 --test-coverage-branches=100 --test-coverage-functions=100 \
  'web/tests/*.test.mjs'
```

The logic of the pages (search, filter, sort and the address of the domain
list, the account form, the domain lookup) lives as plain functions in
`web/assets/js/core*.js` ([`core.js`](web/assets/js/core.js) and its parts); the page scripts only
connect it to the page. The tests in [`web/tests/`](web/tests/) cover every
line and branch of these files, and the run fails below that. They also run
`node --check` on every `.js` file under `web/`. The tests are not part of
the binary. To run one file, put its path in place of the pattern, without
the coverage options. CI runs the same checks.

## Status

Early development. There is no release yet (the first will be `v0.1.0`, see
[Releases](docs/releases.md)), and configuration, data format
and API may change without notice. See the milestones in
[docs/architecture.md](docs/architecture.md#milestones).

## Reference

- Website: <https://domainhaven.dev>
- [Architecture](docs/architecture.md)
- [Notifications](docs/notifications.md)
- [Releases](docs/releases.md)
- [Checks](docs/checks.md)
- [Security policy](SECURITY.md)
- [Licence](LICENSE): MIT
