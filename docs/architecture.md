# Architecture

This document describes how DomainHaven is built and why. It is written for
contributors. Parts of it describe the planned design; the
[milestones](#milestones) show what exists already.

## Goals and non-goals

### Goals

- Bring all domains of one person across several registrars into one
  overview: expiry dates, lock status, auto-renew and costs.
- Self-hosted: one container, one data volume, no external database.
- Fetch domains, lock status, expiry and costs from each registrar and keep
  them current with a scheduled sync.
- Small attack surface: Go standard library only, few dependencies, a
  hardened container.
- Easy to add registrars through a single adapter interface.

### Non-goals

- Several users or user management. DomainHaven serves one user.
- Replacing a registrar's own dashboard for day-to-day DNS work.

## Overview

```
                  +----------------------------------------+
  Browser ------->| domainhaven serve                      |
  (UI, API)       |                                        |
                  |  +----------+        +--------------+  |
                  |  | httpapi  |------->| store (JSON) |  |
                  |  +----------+        +--------------+  |
                  |       |                ^        |      |
                  |       v                |        v      |
                  |  +----------+          |  +----------+ |
                  |  | sync     |----------+  | render   | |
                  |  | schedule |             +----------+ |
                  |  +----------+                  |       |
                  |       |                        v       |
                  |       v                  /data/pages   |
                  |  +----------+  +------+                |
                  |  | registrar|  | rdap |                |
                  |  +----------+  +------+                |
                  +-------|-----------|--------------------+
                          v           v
                  ( Registrar APIs ) ( RDAP servers, IANA bootstrap,
                                       public suffix list )
```

Figure 1: Components inside the single `domainhaven` process. Arrows show
the direction of calls. All outbound traffic goes to registrar APIs, to RDAP
servers listed in the IANA bootstrap file, to the two reference files
(IANA bootstrap and public suffix list), and, with notifications on, to the
configured ntfy server only.

## Components

DomainHaven is one Go binary, `domainhaven`, with seven subcommands:

| Subcommand | Purpose |
|------------|---------|
| `serve` | Runs permanently: HTTP server, UI, API and the sync scheduler. This is the container's default command. `serve -no-sync` starts without the scheduler and renders the pages once from `domains.json`, for example for a preview. |
| `sync` | Runs one sync of all accounts and exits. Useful for testing and for manual runs. |
| `healthcheck` | Calls `/healthz` of the local server and exits with `0` or `1`. The container health check uses it, since the image has no shell or `curl`. |
| `notify-test` | Sends a test message to the configured ntfy topic and exits with `0` or `1` (see [Notifications](#notifications)). |
| `calendar-reset` | Replaces the key of the calendar subscription link; the old link stops working at once (see [Calendar feed](#calendar-feed)). It does not print the new link. |
| `summary-key-reset` | Replaces the key for dashboards; the old key stops working at once (see [Summary for dashboards](#summary-for-dashboards)). It does not print the new key. |
| `version` | Prints version, commit and build date. |

### Exit codes

Every subcommand uses the same codes:

| Code | Meaning |
|------|---------|
| `0` | Success, or help was requested (`-h`, `--help`; the usage goes to stdout). |
| `1` | The command failed: invalid configuration, a registrar account that did not sync, a server that does not answer. The message goes to stderr. |
| `2` | Wrong usage: no command, an unknown command or an unknown or invalid flag. The message and the usage go to stderr. |

`serve` contains:

- **Scheduler.** Starts a sync when `serve` starts, then at a fixed interval
  (default every 6 hours) and on request through `POST /api/sync`. Only one
  sync runs at a time. The interval counts from the end of the last sync, so
  the time of the next one is known when a sync ends and is logged as
  `next_run`.
- **Sync.** Asks every configured registrar account for its domains through
  the `Reader` interface, merges the result with manually added domains and
  writes `domains.json`. A sync is idempotent: running it twice with the same
  registrar data gives the same files, apart from the time stamps.
- **Notifications.** After a sync has written `domains.json`, sends due
  expiry reminders and sync failures to ntfy (see
  [Notifications](#notifications)). `sync` does the same.
- **Renderer.** Turns `domains.json` into Markdown pages after every sync.
- **HTTP server.** Serves the UI, the generated pages and the JSON API.

### Sync

One sync covers the accounts in a fixed order, first those from
`config.json`, then the detected ones (see [Detected accounts](#detected-accounts)):

1. Load the current `domains.json`.
2. Fetch the accounts, up to four at the same time. For each account, create
   its reader through the adapter registry. This resolves the account's
   secrets afresh, so a rotated secret file takes effect at the next sync.
   Request pacing and the time limit stay per account (see
   [Time limits](#time-limits)), so a registrar gets no more requests per
   account than with one account after the other. When all fetches have
   ended, the results are logged and merged in the order of the accounts,
   so neither the audit log nor `domains.json` depends on which account
   finished first. Stopping the sync stops every fetch, and the sync
   returns only after all of them have ended.
3. Replace the account's registrar records with the fresh list. If the
   account fails (missing secret, wrong password, timeout, API error), its
   error is recorded in the account status, and its records from the last
   successful sync stay in place. A failing account never stops the others.
4. Fill the fields a registrar left empty from RDAP (see
   [Filling registrar gaps from RDAP](#filling-registrar-gaps-from-rdap)).
   Only then are the changes per domain logged, so a filled field does not
   count as a change.
5. Look up every manual domain through RDAP, one after the other (see
   [Manual domains and RDAP](#manual-domains-and-rdap)). Then refresh the
   contacts and name servers of every domain whose entry in
   `contacts.json` is missing or older than a week (see
   [Detail pages and contacts](#detail-pages-and-contacts)).
6. Merge (`mergeAccounts` in `sync/merge.go`): keep every record that does
   not come from a registrar adapter, such as manual entries, and attach the
   fresh RDAP data to the manual ones. A fetched account replaces its
   records; a record it no longer lists is archived (`archived_at` and
   `lost_at` are set to the time of the sync; a record the user archived
   keeps its time), unless another account fetched in this sync lists the
   name, which means it moved and the old record is dropped. The stale
   records of a failing account or a manual entry do not count as a move.
   The same applies to records of an account that is no longer configured,
   so a renamed account leaves no duplicates. `carryArchived` copies
   `archived_at` to a fetched record only when the stored one has no
   `lost_at`: a domain the sync archived comes back by itself when the
   registrar lists it again, one the user archived stays archived;
   restoring through `SetArchived` clears `lost_at`. This is intended:
   a registrar answer cut short without an error (fewer domains than
   before) archives the missing ones as lost, and the next complete answer
   restores them; both steps appear in the change history. A failing
   account keeps its records unchanged. So does an account that lists no
   domains at all although it had active ones: the sync records
   `sync.ErrNoDomainsListed` as its error instead of archiving everything.
   Records of an account that is no longer configured stay; while any of
   them is active, the account keeps a status with `not_configured: true`
   and an error text, so the overview lists it under `// needs a look` and
   notifications report it like a failed sync. A configured account without
   an API keeps its registrar records without a status. Archived records
   stay archived (see [Archived domains](#archived-domains)). `ArchiveAccount`
   archives all active records of such an account at once, without `lost_at`
   (so they count as archived by the user), and drops its status; it refuses
   an account that is configured, whether or not a sync has run since.
7. Update the price history and the change history (see
   [Price history](#price-history) and [Change history](#change-history)),
   sort the records by name, write `domains.json` atomically, then render
   the pages and write those whose content changed (see
   [Data files](#data-files)).

Steps 2 to 5 run without a lock. Only the merge, the write and the rendering
run under the lock of `sync.Repo`, against the data as it is at that moment.
A domain added through the API while a sync runs is therefore kept. Every
change to `domains.json` goes through `sync.Repo`.

Every sync and every account result is written to the audit log at `INFO`,
a failed one at `WARN` (see
[Security and hardening](#security-and-hardening)). For the operator, the
scheduler and the sync also log `sync started`, one `account synced` or
`account sync failed` line per account with the duration, and
`sync finished` with the totals and `next_run` (see [Logging](#logging)).
A failed account carries a `hint`: the adapters put registrar-specific hints
into their API errors (for example a rejected TOTP code at INWX), and
`sync.FailureHint` adds the ones every adapter shares (timeout, missing
secret, network). `domainhaven sync` runs
the same sync once, prints one line per account and exits with code 1 if an
account failed.

#### Time limits

Three limits keep one registrar from holding up the others:

| Limit | Value | Ends |
|-------|-------|------|
| One request | 30 seconds | an account whose registrar stops answering: the first unanswered request fails the account |
| One account | the base limit (6 minutes by default), plus 3 seconds for every domain that needs its own request (IONOS and OVHcloud) | an account whose registrar answers, but too slowly or with too many pauses |
| One pause after `429` or `503` | 5 minutes | an account whose registrar asks for a longer `Retry-After` |

Requests of one account are at least 500 ms apart, so 1000 domains at IONOS
or OVHcloud take at least 8 minutes; their limit is 56 minutes. The base of
6 minutes
covers the sign-in, the lists and one pause of the longest allowed length. An
adapter that sends one request per domain announces them with
`registrar.ExpectRequests` as soon as it knows their number.

The base limit is `account_time_limit` (`DOMAINHAVEN_ACCOUNT_TIME_LIMIT`),
from `1m` to `1h`, one value for all accounts. With less than 5 minutes a
long pause no longer fits, and the account fails at once. The request limit,
the longest pause and the 3 seconds per domain are fixed.

Before a pause the client checks that it fits (`registrar.CheckWait`). If it
is longer than 5 minutes, or than the time the account has left, the account
fails at once and the error says so, for example `the next try is due in
1h0m0s, a sync waits at most 5m0s`. The next sync tries again.

### INWX adapter

The INWX adapter talks to the DomRobot JSON-RPC API. Each sync opens its own
session: `account.login`, `account.unlock` with a TOTP code if the account
uses two-factor authentication, `domain.list` page by page,
`domain.getPrices` once for the top-level domains of the account, and
`account.logout`. The client has an allowlist of exactly these methods and
calls nothing else. An answer with the reason `Error_2faSetupRequired` (INWX
wants two-factor authentication that the user has not set up) unwraps to
`inwx.ErrTwoFactorSetupRequired`, and its hint names the `totp_secret`
instead of user and password; a rejected `account.unlock` says that the
seed no longer matches the one registered at INWX.

From `domain.list` it reads the ASCII name (`domain-ace`), `status`,
`exDate`, `crDate`, `transferLock` (lock status) and `renewalMode`
(`AUTORENEW` is auto-renew on, `AUTODELETE` and `AUTOEXPIRE` are off, other
values are left unknown). Entries without a valid ASCII name are skipped.
`domain.getPrices` is called with every suffix of the account's domains
(`co.uk` and `uk` for `example.co.uk`); each domain gets the prices of its
longest matching suffix: `renewalPrice`, `createPrice` (registration) and
`transferPrice`. Amounts are decoded as `json.Number` and kept as decimal
strings; exponents and entries without a three-letter currency are dropped.
If the call fails, the domains are kept without prices and a warning is
logged.

The adapter knows two endpoints: `production` (`api.domrobot.com`, the
default) and `ote` (`api.ote.domrobot.com`, the INWX test system with its own
accounts). It reaches only the host of the chosen endpoint. INWX has no
country-specific hosts: accounts from every INWX website use the same two
endpoints, see [registrars/inwx.md](registrars/inwx.md).

### IONOS adapter

The IONOS adapter (package `registrar/ionos`) talks to the Domains API of the
IONOS Developer Portal at `api.hosting.ionos.com` with an API key in the
`X-API-Key` header. A sync reads `GET /v1/domainitems` page by page
(`offset`, `limit` 100) and then `GET /v1/domainitems/{domainId}` for each
domain, because only the details have `expirationDate`, `transferLock` and
`autoRenew`. The client allows exactly these two `GET` paths and refuses any
other path or method before a request is sent; the domain ID must be a UUID
before it becomes part of a path.

The adapter decodes only the fields it maps; contacts and compliance data
are never kept, stored or logged, and responses are never logged at all.
`cancelOnExpire: true` means auto-renew off; unknown or unreadable values are
left empty. IONOS has no prices and no registration date in the API.

The API allows 1200 requests per hour per key. After `429` or `503` the
client waits for `Retry-After` or backs off 10, 20 and 40 seconds, then gives
up until the next sync; a pause that does not fit fails the account at once
(see [Time limits](#time-limits)). There is only one endpoint,
`production`, for every market: the per-country developer portals differ
only in where the key is created, not in the API host. Field mapping,
sources and open points are in
[registrars/ionos.md](registrars/ionos.md).

### OVHcloud adapter

The OVHcloud adapter (package `registrar/ovhcloud`) talks to the OVHcloud
API (`/1.0`) in the EU (`api.eu.ovhcloud.com`, the default) or Canada
(`api.ca.ovhcloud.com`) region. Every request is signed with the
application key, application secret and consumer key:
`X-Ovh-Signature` is `$1$` plus the SHA-1 hex digest of secret, consumer
key, method, full URL, body and timestamp, joined by `+`, computed with the
standard library. A sync first reads `GET /auth/time` (no authentication)
and signs with the server time, so a wrong container clock does not break
the signature. It then reads `GET /domain` (a plain list of names) and
`GET /domain/{serviceName}` for each domain, which has `expirationDate`,
`transferLockStatus`, `renewalState`, `state` and `suspensionState`.

The client allows exactly these three `GET` paths and refuses any other path
or method before a request is sent; a domain name must be punycode before it
becomes part of a path, so every request stays on these paths. Contacts, `whoisOwner` and name servers are never decoded, stored
or logged. Transitional lock states (`locking`, `unlocking`) and
`renewalState: unpaid` are left unknown. The API has no prices and no
registration date in the domain details.

The documentation names no rate limit; after `429` or `503` the client
backs off like the IONOS client, with a fresh signature per retry. OVHcloud
has no test system. The recommended consumer key is limited to `GET` on
`/domain`, `/domain/*`, `/domain/zone` and `/domain/zone/*`; the zone rights
are reserved for the DNS view idea (see [Ideas](#ideas)). Field
mapping, sources and open points are in
[registrars/ovhcloud.md](registrars/ovhcloud.md).

### Manual domains and RDAP

Domains at registrars without an API, such as Hetzner, are entered by hand
on the *Add domain* page or through `POST /api/domains`. A manual entry has
the domain name, the account (free text, for example `Hetzner`), an optional
expiry date, an optional renewal cost with currency, and notes. It is stored
in `domains.json` with the source `manual` (package `registrar/manual`).

At every sync, and once when a domain is added, DomainHaven asks RDAP about
each manual domain (package `rdap`):

- The RDAP server comes only from the IANA bootstrap file
  `https://data.iana.org/rdap/dns.json`, chosen by the longest matching
  suffix. Only HTTPS servers are used. DomainHaven never calls a URL from
  user input or from an RDAP response, and the client accepts only the host
  of that server, redirects included.
- The bootstrap file is loaded at most once a day and kept in
  `/data/cache/rdap-dns.json`. If IANA is not reachable, the last copy stays
  in use; a failed download is retried after five minutes at the earliest.
- From the answer DomainHaven reads the registrar name, status, name
  servers, and the registration, expiry and last-changed dates. Answers for
  another domain than the one asked for are refused. A result is kept in
  memory for ten minutes, so the look-up and the save on the *Add domain*
  page cause one request.
- If the lookup fails, the data of the last successful one stays in place
  and the reason is shown. Some registries, for example those of `.de` and
  `.eu`, offer no RDAP; for them the expiry date entered by hand applies.
- An expiry date from RDAP takes precedence over one entered by hand. The
  pages say where each date comes from.

`DOMAINHAVEN_RDAP_ENABLED=false` or `rdap_enabled: false` in `config.json`
switches RDAP off.

### Filling registrar gaps from RDAP

Not every registrar API returns every field. IONOS, for example, returns no
registration date. After the registrar accounts, the sync asks RDAP for
registrar domains whose `created`, `expires` or `status` is empty (package
`sync`, `fill.go`), and fills only those fields:

- **Registrar values always win.** A field the registrar returned is never
  overwritten, not even when RDAP says something else. Lock, auto-renew and
  cost are never filled.
- **Provenance per field.** Every filled field is named in the domain's
  `filled_from` map with its source, for example
  `"filled_from": {"created": "rdap"}`. A field without an entry comes from
  the registrar. `rdap_checked_at` is the time of the last lookup for
  filling, also when it found nothing. The pages mark filled values with a
  small `rdap` label; its tooltip explains it.
- **Few lookups.** A registration date never changes: once found, it is
  carried over from `domains.json` at every sync and never asked again. A
  filled expiry date or status is refreshed after 24 hours
  (`sync.DefaultFillTTL`). A field RDAP did not return is asked again after
  24 hours too. A domain with complete registrar data causes no lookup.
- **No lookup without RDAP.** Top-level domains without an RDAP service in
  the IANA bootstrap are skipped without a request, an error or a warning;
  the skip is logged at `DEBUG`. `.de` and `.eu` are such cases: their
  registries offer no RDAP, and DENIC publishes no registration date at
  all, so a missing date of a `.de` domain cannot be filled.
- **Gentle.** At most four lookups run at the same time, each with a time
  limit of 15 seconds. Each RDAP server keeps its own rate limiter (one
  request per 500 ms). If a server answers `429 Too Many Requests`, the
  client sends it nothing until its `Retry-After` has passed (one minute if
  missing, one hour at most), and the affected domains are tried again at
  the next sync. Servers come only from the IANA bootstrap, over HTTPS, as
  for manual domains.

`rdap_enabled: false` switches this off together with the RDAP lookups for
manual domains. Values filled earlier are then dropped at the next sync,
so `domains.json` holds only what the registrars return.

### Detail pages and contacts

Every domain has a generated detail page, `pages/domain-<name>.md`, opened
with `?page=domain-<name>`. `<name>` is always the Punycode form, for example
`domain-xn--mnchen-3ya.example`; the page shows the Unicode name. A name becomes a
file name only if it matches `^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.…)+$` and is at
most 180 characters long (`render.DomainPage`), the same rule as the path
check in `httpapi` and `markdown-pages.js`: no slash, no leading dot, no `..`.
A record whose name fails the check gets no page and no link. Every domain
name in the overview, the domain tables, the account pages, the stats and on
the manual page links to its detail page. If a name occurs in more than one
record (for example in two accounts), its page shows each record.

The page starts with a summary per record: expiry with days left, lock,
auto-renew and account, plus, for a domain that needs a look, the next step
(the same classification and hint as on the overview, `classify` and
`attention` in `render/overview.go`). The days left and the next step depend
on the date, so the page does not fix them: it carries the expiry time
(`data-dh-until`) and the next step for each of the three cases, expired,
due soon and neither (`data-dh-when`), and `days.js` shows what holds today
(see [Days left](#days-left)). Below follow registration,
last change and, for manual domains, when they were entered, the status codes with a
short explanation each (RFC 5731 and RFC 8056 names and the registrars' own
states; EPP and RDAP spelling are matched), name servers, the current prices,
the price when the domain was added and at the last renewal, the change
history with the price history in one timeline (newest first, see
[Change history](#change-history)) and, for manual domains, the notes. Each
section names its source once (the record's source and its `filled_from`
map); only values from another source are marked *rdap* or *by hand*. No
fetch or check time is on the page, so a sync rewrites it only when data
changed; when the accounts were last fetched is on the overview and the
registrars page. Empty
rows and sections are left out and listed in one line.

**Contacts and name servers** come from the same RDAP answer that the
fill and the manual lookups use (package `rdap`, `contacts.go`): the
entities with the roles `registrant`, `administrative` and `technical` and
their jCard fields `fn`, `org`, `email`, `tel` and `adr`. A field counts as
redacted if the registry names it in the RFC 9537 `redacted` list (such as
`Registrant Name`) or puts a placeholder such as `REDACTED FOR PRIVACY` in
its place; the placeholder is never stored as a value. The detail page
shows each role as its published fields, as *redacted* or as *not
published*. Registries without RDAP (`.de`, `.eu`) get a sentence that
explains that their registry publishes no contact data. Thin registries
such as `.com` and `.net` list only the registrar; their contacts sit with
the registrar's RDAP service, which DomainHaven does not follow, because
URLs from an RDAP answer are never requested.

The sync keeps contacts and name servers in `/data/contacts.json`, separate
from `domains.json` so that they are not part of `GET /api/domains`:

```json
{
  "schema_version": 1,
  "domains": {
    "portfolio.example": {
      "checked_at": "2026-12-03T08:00:00Z",
      "last_success": "2026-12-03T08:00:00Z",
      "server": "rdap.registry.example",
      "nameservers": ["ns1.hosting.example"],
      "contacts": [{"role": "registrant", "country": "GB", "redacted": ["name", "email"]}]
    }
  }
}
```

- **TTL.** An entry is refreshed after a week (`sync.DefaultContactsTTL`).
  A domain that the fill or the manual lookup just asked comes from the
  RDAP client's ten-minute memory, without a second request.
- **Errors.** A registry without RDAP is stored as `no_service`, an unknown
  domain as `not_found`. A failed lookup keeps the last data and records the
  error; a `429` keeps the entry unchanged until the next sync.
- **Cleanup.** Entries of domains that left the portfolio are dropped at the
  next sync. The file is a cache: deleting it is safe, the next sync fills it
  again. An unreadable file is replaced and logged as a warning.
- **Privacy.** The file is written with mode `0600` like `domains.json`;
  contact values are never logged, only their number at `DEBUG`. The pages
  are behind the same authentication as the rest of the UI.
- **Without RDAP** (`rdap_enabled: false`) the cache is not refreshed.
  Entries from earlier syncs stay on the pages until the file is deleted;
  domains without an entry say *not checked yet*.

The detail page also links to four external check tools: SSL Labs,
VirusTotal, Shodan and PageSpeed Insights. They are plain links with
`rel="noopener noreferrer"`, built from the checked Punycode name; nothing is
fetched from them.

### Archived domains

The user can archive a domain they have let go, and the sync archives a
record its fetched account no longer lists (see [Sync](#sync), step 6)
(package `sync`, `archive.go`). `sync.Archiver.SetArchived` sets `archived_at` on every
record of the name, or clears it to restore, under the lock of `sync.Repo`,
and the pages are rendered again. A record that is already archived keeps
its first time. The detail page carries an empty element with
`data-dh-archive` (name, state and button texts as JSON, escaped like
external data); `web/assets/js/archive.js` turns it into the button, sends
`POST /api/domains/{name}/archive` or `/restore` with `{}` as the body and
reloads the page. The message of the result crosses the reload in
`sessionStorage` (see [Accessibility](ui-design.md#accessibility)). The path is built and the answer read by functions in
`core-widgets.js`.

An archived record stays in `domains.json` with its data, change history and
price history; archiving and restoring are recorded in the change history
and as audit events (`domain.archive`, `domain.restore`, `account.archive`), written at every
log level.
Effects:

- **Pages.** `render.ActiveDataset` removes archived records, and the price
  and change history of names whose records are all archived, before the overview,
  *by expiry*, *entered by hand*, the stats and the account pages are
  rendered; future reminders use the same view. The *Domains* page keeps all
  rows: archived rows carry `data-dh-archived="yes"`, and `domain-list.js`
  shows them only under *Show: archived* (`show=archived`). The
  count above the table and the count under the filters refer to the
  chosen view. Detail pages exist for archived domains too; a name counts as
  archived when all its records are.
- **Sync.** `carryArchived` copies `archived_at` from the stored records to
  the fetched ones by account and name, once from the data loaded at the
  start (so that RDAP is not asked) and again in the merge from the data at
  that moment (so that an archive or restore made during the sync is kept).
  A registrar that still returns an archived domain therefore updates its
  data silently. The same name in another account is a new record and is
  not archived. A domain a registrar no longer returns is removed by the
  sync as before, its `archived_at` with it; its price and change history stay.
- **RDAP.** Archived records are left out of the gap filling and of the
  manual lookups, and keep their last RDAP data. Their entries in
  `contacts.json` are kept as they are and not refreshed.

### Domain normalisation

Every name typed into the *Add domain* page is normalised before anything
else happens (package `domainname`):

1. Unicode names are converted to punycode (IDNA). The Go standard library
   has no IDNA support and no Unicode normalisation, and DomainHaven uses no
   other modules. DomainHaven therefore implements punycode (RFC 3492)
   itself and accepts, besides ASCII, only Latin letters from Latin-1 and
   Latin Extended-A, such as `ä`, `ö`, `ü`, `ß`, `é`, `ñ`, `ł`. For these,
   lower-casing and NFC give the same result as IDNA2008 and UTS #46
   (non-transitional; `ß` stays `ß`). Everything else (other scripts,
   combining marks, `İ`, `ſ`, emoji) is refused with a hint to enter the
   punycode form; a punycode label is accepted only if its content follows
   the same rule. Names under internationalised top-level domains are
   therefore not supported yet.
2. The name must be exactly one label below a public suffix of the ICANN
   section of the [public suffix list](https://publicsuffix.org/). `co.uk`
   is refused as a public suffix, `www.portfolio.example` as a subdomain (with a
   hint to enter `portfolio.example`), unknown top-level domains as typos.
3. The list is loaded from `https://publicsuffix.org/list/public_suffix_list.dat`
   at most once a week and kept in `/data/cache/public_suffix_list.dat`.
   Until it has been loaded once, the look-up and the save answer `503`.

The UI shows names in Unicode only where they consist of these Latin
letters; other punycode names stay in punycode, so that look-alike letters
from other scripts are not shown.

### Adding a domain

1. **Look up** (`POST /api/domains/lookup`): normalises the name, checks
   for every registrar account with an API whether its domains from the
   last successful sync in `domains.json` contain the name (an account
   without a successful sync has no `synced_at` and gives no answer; `error`
   then holds the error of its last attempt, if there was one), asks RDAP and
   reports whether the domain is already in `domains.json`. Registrars are
   not contacted. Nothing is saved.
2. **Save** (`POST /api/domains`): normalises and validates the input,
   asks RDAP, and adds the domain to `domains.json` under the lock of
   `sync.Repo`. The pages are rendered again at once. A domain that is
   already there, from any source, is refused with `409`. The account must
   not be the id of a registrar account with an API. At most
   `manual.MaxManualDomains` (1000) domains added by hand are kept,
   archived ones included; a further one is refused with `409` before RDAP
   is asked.

### UI

The UI is [markdown-pages.js](https://github.com/schreibtischhelden/markdown-pages.js):
the server delivers Markdown, and the browser renders and sanitises it. The
server does not render HTML itself.

The visual direction, the colours, the emphasis rule and the planned views
are described in [ui-design.md](ui-design.md). The styles are plain CSS in
`web/assets/css/`: `tokens.css` holds the colour roles for light and dark
mode, `app.css` the layout, and `fonts.css` the self-hosted Inter and
JetBrains Mono from `web/assets/fonts/` (SIL Open Font License, see the
README there). The Content Security Policy allows fonts from the own origin
only.

markdown-pages.js wraps every rendered table in `div.mdp-table` with an
inner `div.mdp-table-scroll` that scrolls sideways, and adds a button that
opens the table enlarged in a `dialog.mdp-enlarge-dialog`; large images get
the same button. The dialog shows a copy of the table, without the event
listeners of the original. The domain lists (rows with `data-dh-row`, see
[Domain list](ui-design.md#domain-list)) therefore get no button: `app.css` hides
it with `.mdp-table:has([data-dh-row])`, so search, filters and sorting
stay on the page itself. The styles of the button and the dialog are in
`app.css` with the `--dh-*` tokens; the CSP needs no change, because the
script sets positions through the CSSOM and the dialog uses no inline
styles or scripts.

The *Add domain* page (`render.AddDomainPage`) consists of two `:::form`
blocks of showdown-forms. The field names come from the labels, so the labels
in `render/strings.go` and the names `core-forms.js` reads change together. The
forms have no `action`; the script `web/assets/js/add-domain.js` (a plain
file, no inline script, no build step) listens for their `mdp:form-submit`
event, sends the JSON requests and shows the answer. Its texts, including the
labels and values of the lookup result that `core-forms.js` builds, come as JSON
in the `data-dh-add` attribute of the page. It inserts values only as text
(`textContent`), never as HTML.

The *Registrars* page has a `// configured accounts` section to add, change
and remove registrar accounts. The generated page contains only an empty
element whose `data-dh-accounts` attribute carries the texts of the form as
JSON, escaped like external data so Showdown does not read it as Markdown;
the texts live in `render/strings.go` with the other UI strings. The script
`web/assets/js/registrars.js` fetches `GET /api/accounts` and builds the list
and the form from the adapter descriptions (`registrar.Spec`): registrar,
account id, label, endpoint where an adapter has more than one, and one field
per secret with the suggested variable name, for example
`DOMAINHAVEN_INWX_MAIN_USER` for the account `inwx-main`
(`registrar.DefaultRef`, mirrored in the script). Required secrets are
prefilled; optional ones, such as the INWX TOTP seed, only show the
suggestion, because a referenced variable that is not set makes the sync of
that account fail. The list marks every referenced variable as *set* or
*not set*, the latter in the alarm colour.

The logic of these scripts lives in `web/assets/js/core*.js` as plain
functions, split by purpose:

| File | Contents | Used by |
|------|----------|---------|
| `core.js` | texts and URLs, `request` (JSON request to the API with a time limit), `responseError`, the element helper `el`, the last-resort error message | every page script |
| `core-list.js` | search, filter, sort, view and the address state of the domain list (the chosen view is also kept in `localStorage` under `domainhaven.list.view`, wrapped in `try`, so a browser without storage keeps it for the page only) | `domain-list.js` |
| `core-forms.js` | the rules of the account form and the texts of the lookup | `registrars.js`, `add-domain.js` |
| `core-widgets.js` | notices, the archive button, the checks of the calendar link and the dashboard key, days left and their groups | `notices.js`, `archive.js`, `keys.js`, `days.js` |

The page scripts read and change the page and call these functions. Every
request to the API goes through `core.request`: it sends and expects JSON,
returns `{ ok, status, data }` and gives up after 35 seconds, a little longer
than the `WriteTimeout` of the server, so an answer of the server always
comes first. A request that hangs or finds no server ends with the page's
"unreachable" text and an enabled button. Error texts of a failed answer come
from `core.responseError`: the server's `error`, otherwise the page's
`failed` text with the HTTP status. `core.js` also listens for `error` and
`unhandledrejection` on the window and then shows the plain message that
`index.html` carries hidden (`data-dh-fatal`), so a failure no script catches
does not leave the page silent.

`core.js` is a classic script that sets `window.DomainHavenCore`; the three
parts add their namespaces to it, so `index.html` loads `core.js` first.
Under Node.js each file exports its functions. `index.html` loads every
script with `defer`: they download while the page is parsed and run after it
in the listed order, so none blocks rendering. markdown-pages.js renders only
once the three libraries it loads at start are there; by then `config.js`
has set its options and the page scripts listen for `mdp:rendered`.
Classic scripts rather than ES modules let the same file run in the browser
and under Node.js for the tests, without a build step.

The tests in `web/tests/*.test.mjs` use the test runner and assertions built
into Node.js (`node --test`, `node:assert`) and need no packages; the
`package.json` of the [UI tooling](#ui-tooling) plays no part in them. They cover every line, branch and function of `core*.js`,
including the time limit of `request`; the run fails below 100 %. A further
test runs `node --check` on every `.js` file
under `web/`, the vendored libraries included. `dashboard.test.mjs` checks
that the filter links of the dashboard on the overview
(`?page=deadlines&status=…`, written by `render/dashboard.go`) open the
list with the matching filter. The tests sit outside the
`go:embed` patterns of `web/web.go`, so they are not part of the binary.
How the page scripts use the page is checked by the browser tests in
`e2e/` (see [UI tooling](#ui-tooling)).

### UI tooling

Three development tools check the scripts of the UI (maintainer's decision,
25 December 2026). Their exact versions are in `package.json` and
`package-lock.json`; they run in containers through `scripts/check.sh`, and
nothing of them goes into the binary or the image.

- **Biome** lints and formats `web/assets/js/`, `e2e/`, `scripts/*.mjs` and
  the tool configuration (`biome.jsonc`), and lints `web/tests/`. The scripts
  stay classic scripts without a build step, so the rules that only ask for
  newer syntax are off for them: `useArrowFunction`, `useOptionalChain`,
  `noInnerDeclarations`, `noUnusedVariables` (unused `catch` bindings),
  `useTemplate`, `noGlobalIsFinite`, `noPrototypeBuiltins`,
  `noRedundantUseStrict` and `noShadowRestrictedNames`.
- **`tsc --noEmit`** with `allowJs` and `checkJs` (`tsconfig.json`, not
  `strict`) checks `web/assets/js/`. `web/globals.d.ts` declares what the
  scripts find outside their files: the `core` namespace and the events of
  markdown-pages.js.
- **Playwright** runs the specs in `e2e/`, one per page script, in Chromium,
  Firefox and WebKit against the built program with the data of
  `examples/preview/`, without sign-in, sync or RDAP (`e2e/server.sh`). Each
  browser gets a fresh instance. The specs find elements by role and name,
  and every test fails on an uncaught script error. `expectAccessible` in
  `e2e/test.mjs` runs axe-core (a development dependency only; the page
  never loads it) on the state a test has reached, with the WCAG 2.0–2.2
  A and AA rules.

### Transfer size

`content.serve` in `httpapi/content.go` sends the files of the UI, the
generated pages, the calendar feed and the JSON of `GET /api/domains`,
`/api/accounts`, `/api/notices` and `/api/summary`:

- **`ETag`:** strong, from the SHA-256 of the content. A request whose
  `If-None-Match` names it gets `304` without a body, after the same sign-in
  as the content itself.
- **gzip:** text of 256 bytes or more, when the client accepts it, with
  `Vary: Accept-Encoding` and an `ETag` of its own (`…-gzip`). WOFF2 is
  compressed already and is sent as it is. Hash and gzip version of a UI file
  are made once, at its first request (`uiCache`); generated pages and JSON
  are compressed per request, about 5 ms for 830 KB.
- **`Cache-Control`:** `private, no-cache` for the files of the UI: the
  browser keeps them and asks with the `ETag`, shared caches do not store
  them. Everything from the portfolio stays `no-store` (see
  [Security and hardening](#security-and-hardening)), so the browser loads it
  again on every page view, compressed, instead of getting `304`. This is on
  purpose and differs from the proposal in issue #67 (SEC-10). The `ETag` is
  for clients that keep a copy of their own, such as calendar apps.
- **Secrets:** the calendar link and the dashboard key are sent uncompressed
  and without an `ETag`, so their length tells nothing about their content.

Budget for one page view:

| Part | Budget | On 25 December 2026 |
|------|--------|---------------------|
| HTML, CSS, scripts, header, footer, menu and icon, gzip | 110 KiB; `TestFirstPageViewStaysWithinTheByteBudget` fails above it | 95 KiB |
| Fonts | 640 KiB, four files; no further font file | 619 KiB |
| Page data with 1 000 domains, gzip | 50 KiB | 31 KiB (*Domains* with notices) |
| Repeat visit with 1 000 domains, headers included | 75 KiB | 49 KiB |

Measured with Chrome over HTTP/1.1, headers included, 1 000 domains:

| Page | First visit before | First visit now | Repeat visit before | Repeat visit now |
|------|--------------------|-----------------|---------------------|------------------|
| *Domains* | 1,798 KB | 783 KB | 1,797 KB | 50 KB |
| *Overview* | 1,380 KB | 769 KB | 1,379 KB | 36 KB |

The fonts are the unchanged files of their releases, not subsets. Subsetting
needs a tool that the project does not have (fontTools). A trial brought them
from 633 KB to 220 KB with Latin-1 and the symbols of the UI, and to 380 KB
with extended Latin, Greek and Cyrillic, which internationalised domain
names use. The saving counts for the first visit only.

### Registrar accounts from the UI

`accounts.Service` validates the form on the server, writes `config.json`
through `config.UpdateAccounts` and then replaces the accounts in the shared
`registrar.AccountSet`, after joining them with the detected accounts again
through `Detection.Merge` (see [Detected accounts](#detected-accounts)). The
syncer and the domain look-up read that set at every run, so a change takes
effect without a restart; after saving, the service triggers a sync.

`GET /api/accounts` lists the accounts of that set with their origin. A
detected account cannot be changed or removed, because it is not in
`config.json`; the page offers *adopt into config.json* instead, which opens
the form with its id, adapter, endpoint and variable names and saves it as a
new account. From then on `Merge` drops the detected set, because
`config.json` has an account with the same id. The suggested variable names
(`registrar.DefaultRef`) follow the detection pattern, so an account added on
the page and the account the detection would build from the same variables
have the same id. `config.UpdateAccounts` reads the file, changes only
`accounts`, validates the result and replaces the file atomically (temporary
file, `fsync`, rename). All other settings stay as they are; the file is
written back formatted, so hand-made formatting is not kept. An unreadable
or invalid `config.json` is never overwritten: the form answers with an error
and the reason goes to the log.

The form takes **names of environment variables only, never secret values**.
A value would have to be stored somewhere: in `config.json` it would be plain
text in the data volume and in every backup of it, and encrypting it there
would need a key that again has to come from the environment. The environment
of a running container cannot be changed from inside either, so a value typed
into the form could not take effect the way the other secrets do. The
request body has no field for a value (unknown fields are refused), and a
value typed into a variable field fails the check below. Whether a
referenced variable is set is reported as yes or no only; files behind
`_FILE` are not read for this. Because the environment is read at start, a
variable set later needs a restart, which the page says.

Rules for the form, on top of those for `config.json`:

- The account id cannot be changed, because the domains of an account are
  filed under it; remove the account and add it again instead.
- Variable names must start with `DOMAINHAVEN_` and must not be one of
  DomainHaven's own variables (`DOMAINHAVEN_AUTH_USER`,
  `DOMAINHAVEN_AUTH_PASSWORD`, `DOMAINHAVEN_AUTH`, `DOMAINHAVEN_DATA_DIR`,
  `DOMAINHAVEN_LISTEN_ADDR`, `DOMAINHAVEN_LOG_LEVEL`,
  `DOMAINHAVEN_LOG_FORMAT`, also with `_FILE`). Otherwise whoever can use the
  form could hand, for example, the sign-in password of the UI or another
  variable of the container to a registrar. Names already in `config.json`
  for that account stay allowed when the account is changed.
- An empty required secret gets the suggested name; an empty optional secret
  is left out.
- The default endpoint is stored as an empty value.

Every change writes an audit event (`account.add`, `account.update`,
`account.remove`) with the account id, the adapter and the sync state,
written at every log level (see [Logging](#logging)). The
form writes the local `config.json`.

Accounts with the adapter `manual` stand for registrars without an API, such
as Hetzner. They have no secrets, the sync skips them, and the domain
look-up does not ask them. When a domain is added by hand with such an
account's id or label as the account, it is stored with the account's label,
so the spelling stays the same.

### Notifications

Notifications are off until a topic is set (`DOMAINHAVEN_NTFY_TOPIC` or
`ntfy_topic`; see [Configuration and secrets](#configuration-and-secrets)).
With a topic, `cmd/domainhaven` builds a `notify.Ntfy` and hands a
`notify.Service` to the syncer as its `Observer`. After every sync that has
saved `domains.json`, the syncer passes the new dataset to `Observe`; a
failed save sends nothing. `Observe` never returns an error, so a
notification problem never fails a sync.

```
sync.Syncer --Observe(dataset)--> notify.Service --Notify(message)--> notify.Notifier
                                       |                                (notify.Ntfy -> HTTPS -> ntfy)
                                       v
                             store.NotifyStore (notifications.json)
```

Figure 2: A sync hands the saved dataset to the notification service, which
decides what is due, sends it through the `Notifier` interface and records
what was sent. Further channels are further `Notifier` implementations.

**Expiry reminders.** For each domain name that is not archived and has a
known expiry date (`Domain.ExpiryDate`, so RDAP wins for manual domains),
the earliest expiry among its records counts. Days left are counted as on
the pages: a started day counts as a whole one. The thresholds are
`notify_days` (default 30, 14, 7, 1; 30 is the same limit as "due soon" on
the pages); after expiry one more threshold, "expired", is reached. A
reminder is due when the smallest reached threshold has not been sent for
this expiry date. Sending it marks every reached threshold as sent, so after
a pause only the nearest one comes. A new expiry date, for example after a
renewal, starts again. Names that are gone or archived are dropped from
the state. More than five due reminders in one run become one message with
a list of up to 20 domains, so a first run with a large portfolio does not
flood the topic.

**Sync failures.** For each account in the dataset's account status: an
error with no recorded alert sends "Sync failed" and records the alert; no
error with a recorded alert sends "Sync working again" and removes it. So
each failure streak gives two messages at most. The message names the
account, its adapter and the time of the attempt, never the error text, so
neither credentials nor registrar responses reach ntfy. An account that is
no longer configured but still has active domains counts as failed. Alerts of removed
accounts are dropped silently.

**State.** `notifications.json` (schema version 1) lives next to
`domains.json`, written atomically by `store.NotifyJSON`. Only what was sent
successfully is recorded; anything else is tried again at the next sync.
The state is kept apart from `domains.json` so that it is not part of the
dataset or the API.

**ntfy.** `notify.Ntfy` publishes JSON (`topic`, `title`, `message`,
`priority`, `tags`, `click`) with `POST` to the server's base URL, keeping a
path behind a reverse proxy. The client is the shared registrar HTTP client
restricted to the ntfy host and HTTPS, with its timeouts and TLS 1.2 or
newer. Network errors, `429` and `5xx` are tried three times in all, with a
pause of 1 s and then 2 s; other statuses are not retried. Errors name the
status only, with a hint for `401`, `403` and `404`; the response body is
read and discarded. An optional token is sent as `Authorization: Bearer` and
comes from `DOMAINHAVEN_NTFY_TOKEN` or its `_FILE` variant like any secret.
At start, `serve` writes `notifications on` with the server, the reminder
days and whether a token and links are set, at every log level, so the log
always says where the messages go; the topic is never logged.

**Open topics.** `serve` calls `notify.Ntfy.Access` once, in a goroutine
beside the start: `GET /<topic>/auth` without the token, with a limit of
10 s, no retry and no redirects. `200` with `{"success":true}` means the
topic can be read without signing in, `401` and `403` mean it cannot, and
anything else (network error, other status, another body) means unknown.
The request is part of the ntfy server but not of its documentation; its
answers were checked against ntfy 2.39.0 with and without access control.
An open topic warns (`config.Notify.OpenTopicWarns`: always on another
server, on the default server only below `config.MinPublicTopicLength`, 16
characters) and becomes the notice `ntfy:open`. When the answer is unknown,
`config.Notify.ShortPublicTopic` decides, for the log only. Errors are
stripped of the URL, which contains the topic.

The texts are plain British English in `render/strings.go`
(`render.NotifyText`), next to the texts of the pages, so a translation
covers both. With `base_url`, `click` opens the detail page of the domain,
the account page or the by-expiry list.

**Test message.** `domainhaven notify-test` sends one message with the
current configuration and prints the result. A subcommand instead of a
button in the UI: it runs in the container with `docker exec`, shows the
error where it was started and needs no new API endpoint.

### Notices in the UI

The UI shows the same events as ntfy, whether or not ntfy is on. The
package `notice` works them out on every `GET /api/notices` from the stored
dataset and, for release builds, the `update.Checker`; for builds without a
version number it adds their age. Nothing about them is
stored except which notices were dismissed.

```
GET /api/notices --> httpapi --List--> notice.Service --Load--> store.JSONFile (domains.json)
                                             |  \--Available, SecurityNotices--> update.Checker
                                             v
                                  store.NoticesJSON (notices.json: dismissed ids)
```

Figure 3: The notice service builds the notices for each request and drops
the dismissed ones.

**Kinds and ids.** Each notice has a kind, a level (`alarm`, `soon`,
`info`), a plain-text title and body built with the same texts as ntfy
(`render.NotifyText`, `notify.ExpiryBody`, `notify.SyncFailed`,
`notify.Update`, `notify.SecurityLine`), an optional link (`?page=…` or an
`https://` address) and an id that says when the notice is new again:

| Kind | Id | Level |
| --- | --- | --- |
| `expiry` | `expiry:<name>:<expiry date>:<smallest reached threshold or expired>` | `soon`, `alarm` after expiry |
| `sync` | `sync:<account>:<last success or never>` | `alarm` |
| `update` | `update:<version>` | `info` |
| `security` | `security:<advisory or vulnerability id>` | `alarm` |
| `build` | `build:<commit date>:<age in whole periods of 30 days>` | `soon` |
| `ntfy` | `ntfy:open` | `soon` |

Expiry notices use the thresholds of `notify_days` and the same rules as
the ntfy reminders (earliest record per name, archived names left out,
started days count as whole ones). Security notices are every advisory and
every `HIGH` or `CRITICAL` vulnerability of the running version
(`Checker.SecurityNotices`), including those already sent to ntfy.

The `build` notice is for builds without a version number (`edge`, `dev`),
which have no checker: `update.Build.Stale` compares the commit date in the
binary with the clock and reports the build once it is older than
`update.StaleAfter` (30 days). A build without a date and a release build
are never reported. The notice needs no network and has no ntfy message;
its texts are `render.Notifications().OldBuildTitle` and `OldBuildBody`,
its link the releases of the project. The id counts the age in periods of
30 days, so a dismissed notice is new again after the next period.

The `ntfy` notice appears once the access check of the start has found an
open topic (see **Open topics** above); its texts are `OpenTopicTitle` and
`OpenTopicBody`. Its id names neither server nor topic, so a dismissed
notice stays dismissed; the log repeats the warning at every start.

**Visibility.** `notice.VisibilityFor(cfg)` asks
`config.Config.ShowsInstanceDetails`, the same method that decides about the
version in the footer: with sign-in, or in `dev`, every kind is allowed;
without sign-in in `prod` only `expiry` and `sync` (`Kind.Neutral`). Kinds
that are not allowed are never built, so they cannot reach a response, and
`Dismiss` refuses their ids like unknown ones. Since sign-in is either on
for every request or off for the instance, the visibility is fixed at
start.

**Dismiss.** `POST /api/notices/dismiss` with `{"ids": [...]}` (at most 200)
records each id that belongs to a notice currently shown, with the time, in
`notices.json` (schema version 1, written atomically). Ids that belong to no
shown notice are ignored; if none belongs to one, the answer is `404`.
Recorded ids that no longer occur are forgotten after 400 days; every id
but `ntfy:open` carries a date or a version, so they do not come back. The answer is the
remaining list, in the same form as `GET /api/notices`.

**UI.** The list `// needs a look` on the generated overview is a
`<section data-dh-notices>`, hidden when it has no rows; each row of a
failed sync or a domain carries the start of its notice id
(`data-dh-notice="sync:<account>:"`, `"expiry:<domain>:"`). `header.md` has
an empty, hidden counter. `notices.js` loads `/api/notices` once per page,
adds *Dismiss* to the row of each notice (`core.notices.placeNotices`), adds
rows for the other notices, fills everything with `textContent` only and
checks links with `core.notices.noticeLink`. The answer carries the UI texts
(`render.NoticesText`), because the counter is on every page.

### Calendar feed

`GET /calendar.ics` serves the expiry dates as an iCalendar feed (RFC 5545,
`text/calendar; charset=utf-8`, `Cache-Control: no-store`), written by hand
with the standard library in `calendar/`:

- **Calendar:** `VERSION:2.0`, `PRODID:-//DomainHaven//Expiry dates//EN`
  (no version number), `CALSCALE:GREGORIAN`, `METHOD:PUBLISH`, a name and
  description (`NAME`, `X-WR-CALNAME`, `X-WR-CALDESC`), and a refresh
  suggestion of six hours (`REFRESH-INTERVAL` from RFC 7986 and
  `X-PUBLISHED-TTL`).
- **Events:** one `VEVENT` per domain name with a known expiry date that is
  not archived; with several records of one name, the earliest expiry
  counts, as for the ntfy reminders. All-day: `DTSTART;VALUE=DATE` is the
  expiry date in UTC, `DTEND` the day after. `UID` is
  `expiry-<punycode name>@domainhaven` and stays the same when the date
  changes, so calendar apps move the event instead of adding a second one.
  `DTSTAMP` is the time this instance first sent the feed with its current
  content, not the time of the request, so an unchanged portfolio gives the
  same bytes and a calendar app that sends the `ETag` gets `304`.
  `SUMMARY` shows the name in Unicode;
  `DESCRIPTION` is the text of the ntfy reminder (`render.NotifyText`);
  `URL` links the detail page when `base_url` is set; `TRANSP:TRANSPARENT`
  keeps the day free. Events are sorted by date and name, so the feed is the
  same for the same portfolio. Without any event, the calendar holds a UTC
  `VTIMEZONE`, because RFC 5545 asks for at least one component.
- **Reminders:** one `VALARM` (`ACTION:DISPLAY`) per day of `notify_days`
  (`notify.DefaultDays` without the setting, none with `none`). The trigger
  is relative to the start of the event at midnight and lands at 09:00 the
  given number of days before: 30 days is `-P29DT15H`, 0 days `PT9H`.
- **Format:** lines end in CRLF and are folded after 75 octets without
  splitting a UTF-8 character; `TEXT` values escape `\`, `;`, `,` and line
  breaks and drop other control characters.

```
calendar app --GET /calendar.ics?token=…--> httpapi.calendarFeed --CheckToken--> calendar.Tokens (calendar.json)
                                                  |
                                                  +--Feed--> calendar.Service --Load--> store.Store (domains.json)
```

Figure 4: The feed checks the key from the link, or falls back to the
sign-in of the UI, and builds the calendar from `domains.json` at every
request.

**Access.** Calendar apps handle Basic Auth poorly, so the subscription link
carries a key in the query string: 32 bytes from `crypto/rand`, base64url
encoded, stored in `calendar.json` (mode `0600`, atomic write). The key sits
in the query and not in the path because the access log writes the path but
never the query. `calendar.Tokens` (an `accesskey.File`, shared with the
[dashboard key](#summary-for-dashboards)) compares SHA-256 values of the stored and
the given key with `subtle.ConstantTimeCompare`, so neither the content nor
the length leaks through timing. The file is read at every check, so a new
key from `domainhaven calendar-reset` applies at once in a running server.

| Request | `basic` | `none` |
|---------|---------|--------|
| valid key | feed | feed |
| no key | Basic Auth as for the UI (`401` with challenge) | feed |
| wrong key | feed with valid Basic Auth credentials, otherwise `403` without challenge and `calendar token rejected` at `WARN`; credentials take a place and wrong ones wait as on every route, and any credentials get `429` while all places are taken (see [HTTP API](#http-api)) | feed |

A wrong key gets `403` without `WWW-Authenticate`, so the calendar app does
not ask for a password where the link itself is outdated.

**The link in the UI.** The key never goes into the generated pages in
`/data/pages`. `deadlines.md` has an empty `data-dh-calendar` element with
the texts from `render/strings.go`; `keys.js` fetches
`GET /api/calendar` (behind the sign-in), checks the answer with
`core.calendar.calendarUrl` (only `calendar.ics?token=` and base64url
characters), resolves it against the address of the page, so it also works
under a path behind a reverse proxy, and shows it in a text field with
*Copy link*, *Open in calendar app* (`webcal://`) and *Create new link*
(`POST /api/calendar/reset` with the body `{}` after a confirmation; refused
from foreign origins like every `POST`). A `GET` creates nothing: before the
first link exists it answers `{}` (`core.calendar.noKeyYet`), and the field
shows only *Create link*, which creates the key without a confirmation.

**New key.** `POST /api/calendar/reset` and `domainhaven calendar-reset`
both call `calendar.Service.ResetToken`, which writes a new key and emits
the audit event `calendar.link_renewed` without it, written at every log
level: by the server into its log, by the subcommand into its own output.
The subcommand prints
no link, because its output can end up in a log.

### Summary for dashboards

`GET /api/summary` answers with the key figures of the portfolio as JSON,
for dashboards such as [Homepage](https://gethomepage.dev) and its generic
Custom API widget (`customapi`); the README has a ready configuration under
[Homepage dashboard](../README.md#homepage-dashboard). `render.Summarize`
computes the figures from `domains.json` at every request, with the same
rules as the overview and the stats page (`classify`, `SoonDays`,
`renewalMoney`) and without archived domains (`ActiveDataset`), so the
numbers match the UI:

| Field | Source |
|-------|--------|
| `domains`, `expiring_soon`, `expired`, `no_expiry`, `unlocked` | Active domains; `expiring_soon` is `0 ≤ days_left ≤ SoonDays` (30) |
| `needs_attention` | Domains with a finding under `// needs a look` (expired, due soon, transfer in progress, unlocked, unknown expiry); failed accounts are counted under `sync` |
| `next_expiry` | The domain that expires next and is not expired, earliest first, then by name; `domain` in Unicode, `expires`, `days_left`; `null` if there is none |
| `sync` | From `accounts` in `domains.json`: `state` (`ok`, `failed`, `none` without accounts), `last_attempt` (the latest attempt of any account, `null` without accounts), `accounts`, `failed`, and `failed_accounts` with `id`, `name` and `last_success`, sorted by name. The error text stays on the account page: a dashboard may be seen by more people than the UI |
| `renewal_cost`, `renewal_cost_known` | Current renewal prices summed per currency in 1/10,000 like the stats page, written as decimal strings without rounding (`"123.40"`), and the number of domains with a price |

Every field is always present: objects and lists are empty rather than
missing, and values without data are `null`, so a dashboard that maps a
path such as `sync.failed` never meets a missing key. The answer carries
`Cache-Control: no-store` and an `ETag`.

```
dashboard --GET /api/summary, Authorization: Bearer …--> httpapi.summaryHandler --CheckKey--> accesskey.File (summary.json)
                                                              |
                                                              +--Summary--> summary.Service --Load--> store.Store (domains.json)
                                                                                    +--> render.Summarize
```

Figure 5: The summary checks the key from the header, or falls back to the
sign-in of the UI, and computes the figures from `domains.json` at every
request.

**Access.** Homepage fetches the figures on its own server and can send any
header, so the key travels as a bearer token (RFC 6750) and not in the
query: it then appears in no log of a proxy and in no error message of the
dashboard that shows the address. The key is made and kept like the
calendar key: 32 bytes from `crypto/rand`, base64url, `summary.json` (mode
`0600`, atomic write), compared as SHA-256 values in constant time, the
file read at every check. `accesskey.File` holds this logic for both keys;
each has its own file, so a calendar link that got out does not open the
summary, and the other way round. The key opens `GET /api/summary` only;
the other routes do not look at bearer tokens.

| Request | `basic` | `none` |
|---------|---------|--------|
| `Authorization: Bearer` with the valid key | summary | summary |
| no bearer token | Basic Auth as for the UI (`401` with Basic challenge) | summary |
| `Authorization: Bearer` with a wrong key | `401` with `WWW-Authenticate: Bearer realm="DomainHaven", error="invalid_token"` and `summary key rejected` at `WARN`, summarised per minute | summary |

A request has one `Authorization` header, so a wrong bearer token cannot
fall back to Basic Auth, and it never waits in the sign-in guard: the key
has 256 bits, guessing it is hopeless. The route passes the limit of
concurrent requests and the check of the `Host` header like every route
except `/healthz`.

**The key in the UI.** The key never goes into the generated pages.
`stats.md` ends with `// dashboard widget`: a lead text and an empty
`data-dh-summary-key` element with the texts from `render/strings.go`.
`keys.js`, which also fills the calendar link, fetches
`GET /api/summary/key` (behind the sign-in), checks the answer with
`core.summary.summaryKey` (base64url characters only) and shows it in a
text field with *Copy key* and *Create new key*
(`POST /api/summary/key/reset` with the body `{}` after a confirmation;
refused from foreign origins like every `POST`). As with the calendar
link, a `GET` creates nothing: before the first key exists it answers `{}`,
and the field shows only *Create key*.

**New key.** `POST /api/summary/key/reset` and
`domainhaven summary-key-reset` both call `summary.Service.ResetKey`, which
writes a new key and emits the audit event `summary.key_renewed` without
it, at every log level. The subcommand prints no key.

### Version and update check

The build information (`-X main.version`, `main.commit`, `main.date`) is read
only in `main()` and passed on as an `update.Build` in `env`; no other package
has global build state. `version` is `X.Y.Z` for a release (from the tag,
without `v`), `edge` for the `edge` image and `dev` for a build from
source (see [Releases](releases.md#image-tags)).

**Footer.** With sign-in on (`DOMAINHAVEN_AUTH=basic`), or in the
development environment (`DOMAINHAVEN_ENV=dev`, see
[Environment](#environment-prod-and-dev)), `serve` wraps the
embedded UI with `web.WithFooter`, which appends a line to `footer.md`;
markdown-pages.js loads `footer.md` once per page, behind the sign-in like
every route except `/healthz`. `render.Footer` writes the line from a
`render.FooterInfo`: `DomainHaven <version>` linked to the release notes (a
release) and the short commit linked to the commit on GitHub (when known).
All values are escaped. With `DOMAINHAVEN_AUTH=none` in `prod` the footer gets no
version line, so no response without sign-in names the version or commit;
`/healthz` answers `ok` only and no header carries the version. The
decision is `config.Config.ShowsInstanceDetails` (sign-in on, or
`DOMAINHAVEN_ENV=dev`); the update and security notices in the UI follow
the same method (see [Notices in the UI](#notices-in-the-ui)), so without
sign-in in `prod` the UI never tells a visitor which version runs or that
it has known weaknesses.

**Check.** `update.Checker` exists only for release builds with
`DOMAINHAVEN_UPDATE_CHECK` set to `version`, `security` or `all`; the
default `off` builds no checker and opens no connection. The mode is a
`config.UpdateCheckMode`; its methods `Version` and `Security` set the
checker fields `VersionCheck` and `SecurityCheck`, so a further source
is one more method, not a new comparison everywhere. At start `serve`
logs `update check on` with `mode`, `version` and `urls`
(`Checker.URLs`, every address the check contacts), or `update check off`.
The UI and ntfy follow the fields, not the cache file: `Available` is
empty without `VersionCheck`, `Security` and `SecurityNotices` are empty
without `SecurityCheck`, even when an earlier mode left results in
`update-check.json`. The checker runs next to the scheduler:

- one unauthenticated `GET` to
  `https://api.github.com/repos/domainhaven/domainhaven/releases/latest`
  through the shared HTTP client, which allows only `api.github.com` over
  HTTPS and has a timeout. Headers: `Accept: application/vnd.github+json`,
  `X-GitHub-Api-Version`, a `User-Agent` with program name and version only,
  and `If-None-Match` with the last `ETag`;
- at most once per 24 hours; after a failure not before an hour has passed.
  `CheckedAt`, `TriedAt`, `ETag`, the latest version and the last notified
  version are kept in `/data/cache/update-check.json`, so restarts do not
  ask again;
- `404` (no release yet) means no hint and no warning. Drafts, pre-releases
  and tags that are not SemVer are ignored. The version shown comes from the
  checked tag, and the link is built from it, never taken from the answer;
- errors are logged at `WARN` for the first failure in a row and at `DEBUG`
  after that, without the text of the answer. Rendering never waits for
  the check.

**Comparison.** `update.ParseVersion` and `Version.Compare` implement SemVer
2.0.0 precedence with the standard library (pre-releases before the
release, build metadata ignored). A pre-release build such as `0.2.0-rc.1`
is offered `0.2.0`. Edge and dev builds do not check: they sit between
two releases, and comparing them with the latest release would say nothing
useful; their footer (with sign-in) shows the label and commit only.

**Notification.** With `VersionCheck` and ntfy on, `OnNew` sends "DomainHaven X.Y.Z is
available" at low priority, linked to the release notes, once per version.
A failed send is tried again at the next check. Without ntfy, `OnNew` is
nil and the check logs `update available` at `INFO` with the new version and
its release notes, nothing else.

**Security notices.** With `SecurityCheck` on (`DOMAINHAVEN_UPDATE_CHECK`
`security` or `all`), each check also runs `checkSecurity` after
`releases/latest`. With `security` alone `releases/latest` is still asked,
because it tells which release fixes a finding; it just leads to no update
notice and no update message.

- `GET /repos/domainhaven/domainhaven/security-advisories?state=published&per_page=100`
  with its own `ETag`. This is the repository's public advisory list and
  works without a token; code-scanning results are not public and are not
  used. Withdrawn advisories and IDs that are not `GHSA-xxxx-xxxx-xxxx` are
  skipped. An advisory counts when the running version matches one of its
  `vulnerable_version_range` values (comma-separated `>=`, `>`, `<=`, `<`,
  `=` conditions, parsed with `update.InRange`); a range the parser does not
  understand is logged and skipped. Its fix is the lowest
  `patched_versions` entry above the running version, shown as *fixed in*
  only once that version is the latest release or older. The link is built
  from the ID, never taken from the answer.
- the findings of the running version, read from the image without a
  connection: `update.ReadImageScan` parses `/usr/share/sbom/scan.sarif`
  (SARIF from Trivy, `encoding/json`, no module) and takes the build date
  from `creationInfo.created` of the SBOM next to it (see
  [Releases](releases.md#known-vulnerabilities-sbom-findings-and-vex)). The
  files exist only in release and edge images; a local build has none and
  shows nothing. The list is the state of the build: later vulnerabilities
  reach an instance through a newer image or an advisory, and the log line
  names the build date (`known_up_to`). Findings in notices carry that date
  (`Notice.KnownUpTo`).
- the same files are read once at start without any update check
  (`readImageScan` in `cmd/domainhaven`, `notice.Service.Image`): in modes
  `off` and `version`, and in edge images, which have no checker, the
  overview still shows each `HIGH` or `CRITICAL` finding, with the fixed
  version of the package instead of a release, and "Known vulnerabilities as
  of …". When the checker reports the same ID, its notice wins. These notices
  do not go to ntfy; only the checker sends.
- the findings of the newest release, when it is newer, from the block
  `<!-- domainhaven-findings … -->` in its release notes, which come in the
  answer of `releases/latest` anyway (`update.ParseFindingsBlock`): a finding
  of the running version that is missing there counts as fixed in that
  release. Notes without the block fix nothing. So `api.github.com` stays the
  only host the HTTP client of the check allows; release assets, which
  redirect to another host, are not read (the asset `scan.sarif` is for
  people).
- the state lives in the `security` object of `update-check.json`, tagged
  with the version it belongs to. After an upgrade it starts afresh. The
  `ETag` of the newest release's file is used only for the version it
  belongs to.
- `Checker.Security()` returns the advisories and a summary (count, critical,
  high, fixed in); `LOW` findings are not counted. The UI does not use it.
- a failed request keeps the last known state and is logged at `WARN`; the
  next try is at the next daily check.
- `OnSecurity` sends one ntfy message at high priority with every new
  advisory and every new `HIGH` or `CRITICAL` finding, once per ID (kept in
  the cache file); a failed send is tried again at the next check. A
  restart sends nothing again; only a new ID leads to a new message.
- without ntfy, `OnSecurity` is nil and each check logs one line at `INFO`,
  `security notices for this version`, with the number of advisories and
  vulnerabilities and the highest *fixed in*, never IDs, packages or
  summaries. At start, `serve` logs once where update and security notices
  appear (the overview, see [Notices in the UI](#notices-in-the-ui)) and
  which variable sends them to ntfy as well.

Edge and dev builds have no checker and therefore no security notice:
`edge` has no release and no attestation (it carries the SBOM and findings, but nobody reads them), and its Trivy gate
runs before every push. What they can tell without the network is their
age: `update.Build.StaleIn` returns how long it is until the commit date in
the binary is `update.StaleAfter` (30 days) old. `serve` calls
`warnOldBuild` after the start lines: it writes one line at `WARN`
(`version`, `commit_date`, `age_days`, `fix`) at once, or from a timer at
the moment a running instance gets that old; the timer ends with the
server. The UI shows the same as a notice of the kind `build` (see
[Notices in the UI](#notices-in-the-ui)). The hint does not depend on
`DOMAINHAVEN_UPDATE_CHECK`; a build without a date (`DATE=unknown`, a
plain `docker build`) has nothing to count from and is never reported.

### Registrar access

The registrar adapter interface is a `Reader`. It has methods to list
domains and fetch their details. Each adapter asks for the narrowest API
credentials its registrar offers that cover these calls.

### Interfaces instead of global state

The code avoids global state. Storage, secrets, authentication, audit and
sync jobs sit behind small interfaces, for testability and hardening. Each
component receives its dependencies when it is constructed in
`cmd/domainhaven/`.

## Package layout

All packages are public (no `internal/`) so they can be used and tested on
their own.

| Package | Responsibility |
|---------|----------------|
| `cmd/domainhaven/` | Entry point, subcommands, wiring of all components |
| `model/` | Data types: `Domain`, `RegistrarAccount`, `Cost`, `Deadline` |
| `registrar/` | `Reader` interface, the adapter registry, adapter descriptions (`Spec`) for the account form, `AccountSet`, the account list that can be replaced at runtime, and the HTTP helpers the API adapters share (request guard, retry after `429`/`503`, cleaning of answer text, punycode name check) |
| `registrar/inwx/` | INWX adapter (DomRobot API, optional TOTP) |
| `registrar/ionos/` | IONOS adapter (Domains API, API key) |
| `registrar/ovhcloud/` | OVHcloud adapter (OVHcloud API, signed requests) |
| `registrar/manual/` | Domains entered by hand: validation, RDAP enrichment, look-up and save |
| `rdap/` | RDAP client; servers come from the IANA bootstrap only |
| `domainname/` | Punycode, normalisation and the public suffix check |
| `refdata/` | Reference files with a fixed URL, refreshed rarely and cached in `/data/cache/` |
| `secret/` | Secret interface and the environment variable backend |
| `store/` | Storage interfaces and JSON file implementations with atomic writes (`domains.json`, `contacts.json`, `notifications.json`, `notices.json`) |
| `notify/` | `Notifier` interface, the ntfy implementation and the `Service` that turns a synced dataset into expiry reminders and sync failure messages |
| `notice/` | Notices of the UI: the same events as ntfy and the age of a build without a version number, worked out per request, filtered by `Visibility`, and the dismissed ids |
| `calendar/` | Calendar feed (RFC 5545 writer with line folding and escaping), the key of the subscription link in `calendar.json`, and the `Service` behind the HTTP routes |
| `summary/` | Key figures for dashboards (`GET /api/summary`, computed by `render.Summarize`), the dashboard key in `summary.json`, and the `Service` behind the HTTP routes |
| `accesskey/` | A key in its own file in the data directory that opens one route without the sign-in (`calendar.json`, `summary.json`): created with the first *Create* in the UI or the reset command, compared in constant time, renewed with an audit event |
| `render/` | JSON to Markdown, with escaping of all external data |
| `accounts/` | Registrar accounts from the UI: validation, writing `config.json` atomically, reloading the accounts without a restart |
| `sync/` | Job interface, scheduler, idempotent sync, `Repo` for every change to `domains.json` |
| `httpapi/` | Routes, Basic Auth middleware, the host check, the limit of concurrent requests, the client address for the log, security headers, `ETag` and gzip |
| `audit/` | Audit emitter interface; default implementation uses `slog` |
| `logsafe/` | Neutralises line breaks and control characters in external values before they are logged |
| `update/` | Build information of the binary (version, commit, date), the age of a build without a version number, a SemVer comparator and the daily check for a newer release on GitHub |
| `web/` | UI assets, embedded into the binary with `go:embed` |

### Vendored UI

markdown-pages.js is vendored into `web/` as a plain copy, together with its
MIT licence and its own vendored libraries (showdown, DOMPurify,
showdown-forms). It is not a git submodule.

The reason is `go:embed`: it can only embed files that are part of the
module (see [package embed](https://pkg.go.dev/embed)). The Go module
reference documents how module zip files are built from the repository but
does not mention git submodules, and the Go team declined to support them
([golang/go#24094](https://github.com/golang/go/issues/24094)). We therefore
expect that submodule contents are missing when someone fetches the module,
which would break the embedded UI. This is an inference from those sources,
not a documented guarantee.

To update the UI, replace the copy in `web/` and record the upstream version
in the commit message.

The version and SHA-256 checksum of every vendored file are recorded in one
place, `web/vendored.txt` (not embedded). CI fails when a file under
`web/lib/` differs from that record or is missing from it, and a weekly job
looks up published advisories for the recorded versions. `.gitattributes`
marks `web/lib/` as `-text`, so the files stay byte-identical to the upstream
release on every operating system. Details:
[Checks](checks.md#embedded-libraries).

## Data model

| Type | Fields |
|------|--------|
| `Domain` | name (punycode), account, status, lock, expires, created, auto-renew, cost, prices, source, fetched-at, notes, RDAP data, filled-from (field → source), RDAP checked at, archived at, lost at (archived by the sync) |
| `RDAPInfo` | registrar, status, name servers, registered, expires, last changed, server, checked at, last success, error |
| `RegistrarAccount` | id, adapter, label, endpoint, secret references, origin (`config` or `detected`; not stored) |
| `AccountStatus` | id, adapter, label, origin, last attempt, last success, error, number of domains |
| `Cost` | renewal price, currency |
| `Price` | kind (`renewal`, `registration`, `transfer`), amount (decimal string), currency, VAT (`included`, `excluded` or unknown) |
| `PriceSnapshot` | time, event (`added`, `changed`, `renewed`), kind, amount, currency, source (`registrar`, `manual`, `unknown`), account, VAT, new expiry (for `renewed`) |
| `Change` | time, event (`added`, `removed`, `changed`, `archived`, `restored`), field, old value, new value (text), account, source |
| `HistoryEntry` | a `Change` or a `PriceSnapshot` (with the previous snapshot of the same kind) of one domain name, for the timeline; not stored |
| `Deadline` | derived from `Domain.expires`; not stored |

- **Domain names** are stored in punycode (ASCII). The UI may show the
  Unicode form.
- **Source** says where a record comes from: a registrar adapter
  (`registrar`) or manual entry (`manual`). RDAP data of a manual domain is
  kept apart under `rdap`, so a lookup never overwrites what was entered by
  hand. The effective expiry date is the one from RDAP if there is one,
  otherwise the stored one.
- For a registrar domain, `created` is the registration date, `expires` the
  expiry date and `status` the status as one string. Values the registrar
  left empty may be filled from RDAP; `filled_from` names them (see
  [Filling registrar gaps from RDAP](#filling-registrar-gaps-from-rdap)).
  Both fields are optional and were added without a new `schema_version`:
  older files read as "everything from the registrar".
- For a manual domain, `fetched_at` is the time it was added.
- `archived_at` is the time the user archived the record (see
  [Archived domains](#archived-domains)). It is optional and was added
  without a new `schema_version`; a record without it is not archived.
- **Secret references** name a secret (for example an environment variable).
  A `RegistrarAccount` never holds secret values.
- **Prices**: `cost` is the renewal cost entered by hand; `prices` are the
  current prices an adapter read from the registrar (INWX). The current
  renewal price is the one entered by hand if there is one, otherwise the
  registrar's. Amounts are decimal strings with up to four decimals and are
  summed as integers in 1/10,000, never as floating-point numbers.
- **Price history** is stored in `domains.json` under `prices`, a map from
  domain name to its snapshots (see [Price history](#price-history)).
- **Change history** is stored in `domains.json` under `changes`, a map from
  domain name to its entries, with its start in `history_since` (see
  [Change history](#change-history)). Both are optional and were added
  without a new `schema_version`.
- **Account status** is stored in `domains.json` under `accounts`, one entry
  per configured account, after every sync. It is how a failing account shows
  up in the API and on the pages.

### Price history

`sync.TrackPrices` runs inside every `sync.Repo.Update`, after the change
and before the write, and compares the new records with those before the
change (matched by name, account and source):

- `added`: no snapshot of this kind exists yet for the domain name.
- `renewed`: the effective expiry date moved forward by at least 24 hours,
  with the same source (an RDAP date replacing a hand-entered one does not
  count). The snapshot holds the renewal price of the record before the
  change, or the current one if that was unknown, and the new expiry date.
  Without a known renewal price nothing is written.
- `changed`: a price differs from the newest snapshot of the same kind
  (any event). Only with `price_history` (default `true`).

Only events write snapshots, so a portfolio whose prices do not change adds
nothing at a sync. The history is keyed by domain name, so it survives a
transfer between accounts and the removal of a domain. It is capped at 200
snapshots per domain; the oldest after the first are dropped.

The history lives in `domains.json` rather than a separate `prices.json`:
it is small, and one file keeps the write atomic under the one lock of
`sync.Repo`. The shape changed, so `schema_version` is 2. `store` reads
version 1 and migrates it: the renewal cost of each manual domain becomes
its `added` snapshot, dated when the domain was entered. Older versions of
DomainHaven refuse version 2 instead of silently dropping the history.

The registrar interface is unchanged: adapters fill `Domain.prices` in
`ListDomains`, so a wrapper around a reader needs no new method.

### Change history

`sync.TrackChanges` runs inside every `sync.Repo.Update`, right after
`sync.TrackPrices`, with the same records before and after the change, so
syncs, domains added by hand and archiving all go through it. It appends
`model.Change` entries to `Dataset.changes`, keyed by domain name:

- `added` / `removed`: a record (name, account, source) is new or gone.
  When a name disappears from exactly one record and appears in exactly one
  other in the same update, that is one `changed` entry for the field
  `account` (old and new account ID) instead of a removal and an addition;
  the other fields of the two records are compared as well.
- `changed`: a field of a matched record differs. Compared are the
  effective expiry date (`Domain.ExpiryDate`, as the pages show it),
  `created`, `locked`, `auto_renew`, `status` and `notes` (whitespace
  collapsed, cut at 200 characters). Prices are left out: they are the
  price history.
- `archived` / `restored`: `archived_at` was set or cleared; one entry per
  name, however many records it has.
- Name servers and contacts live in `contacts.json`, not in `domains.json`.
  `refreshContacts` compares each refreshed entry with the cached one, only
  when both lookups succeeded, and hands the differences to the merge:
  `nameservers` with the old and new list, `contacts` with the roles whose
  data changed, never the data itself, because `domains.json` is served by
  `GET /api/domains`. The differences are only passed on when the cache was
  saved; otherwise the next sync would report them again.

Old and new values are text in a fixed form: times as RFC 3339 in UTC,
booleans as `true` or `false`, lists lowercased, sorted and joined with
`, `; empty means unknown. `render` turns them back into dates and words.

**Baseline.** `Dataset.history_since` is the start of the history. When it
is missing, as after an update from a version without the history, the
next `Repo.Update` sets it and records nothing; `Dataset.AppendChanges`
ignores entries until then. The first sync after the update is therefore
the baseline and does not report every field it now compares as changed.
Both fields are optional, so `schema_version` stays 2; older versions read
the file and ignore them.

**One timeline.** `model.Dataset.DomainHistory` merges the changes and the
price history of a name into `HistoryEntry` values, newest first; a price
entry carries the previous entry of the same kind, so a `changed` price
shows its old and new amount. Prices are stored once, in `prices`.
`Dataset.RecentChanges` lists the changes of all names since a time, without
prices (the first sync records a price for every domain). The detail page
shows the timeline under `// history`; the overview shows up to eight
changes of the last 30 days under `// recent changes` (`render/history.go`,
`recentDays`, `recentMax`) and leaves the section out when there are none.
`render.ActiveDataset` drops the changes of archived names like their
prices.

The history is capped at 200 entries per name (`model.MaxChangesPerDomain`),
keeping the first, like the price history. It is kept when a domain leaves
the portfolio.

## Data files

Everything lives in the `/data` volume:

| Path | Content |
|------|---------|
| `/data/config.json` | Registrar accounts, sync interval and other settings; no secrets |
| `/data/domains.json` | Source of truth for all domains, with a `schema_version` field |
| `/data/contacts.json` | Cache of contacts and name servers from RDAP per domain, refreshed weekly; can be deleted at any time (see [Detail pages and contacts](#detail-pages-and-contacts)) |
| `/data/notifications.json` | Which notifications were sent: reminder days per domain and expiry date, accounts whose sync failure was reported; written only with notifications on, can be deleted (reminders that are due then come once more) |
| `/data/notices.json` | Which notices of the UI were dismissed: id and time (`schema_version`, `dismissed`); can be deleted, then every current notice shows again (see [Notices in the UI](#notices-in-the-ui)) |
| `/data/calendar.json` | Key of the calendar subscription link (`schema_version`, `token`, `created_at`), created by *Create link* or `domainhaven calendar-reset` with mode `0600`; deleting it makes the old link stop working until a new one is created (see [Calendar feed](#calendar-feed)) |
| `/data/summary.json` | Key for dashboards (`schema_version`, `token`, `created_at`), created by *Create key* or `domainhaven summary-key-reset` with mode `0600`; deleting it makes the old key stop working until a new one is created (see [Summary for dashboards](#summary-for-dashboards)) |
| `/data/pages/*.md` | Generated views: overview, domains, deadlines, manual domains, stats, registrars, one page per registrar account, one detail page per domain |
| `/data/pages/updated.md` | The text `updated <time>` that every page shows on its command line; written only when a page changed or was removed |
| `/data/cache/` | Reference files: `rdap-dns.json` (IANA bootstrap), `public_suffix_list.dat`; `update-check.json`, the result of the last update and security check (release images only); can be deleted at any time |

Configuration is JSON so that DomainHaven can read it with the standard
library alone. `domains.json` carries a `schema_version` so that later
versions can migrate older files. Files in `pages/` are generated and are
overwritten; do not edit them.

After every sync and every change the renderer builds all pages in memory and
compares each with its file. It writes only pages whose content differs, so a
change to one domain writes the lists, the overview, the stats, its account
page and its detail page, not the pages of the other domains. The time of
the last update is not part of the pages, otherwise all of
them would change every time: it is in `updated.md`, and
`web/assets/js/updated.js` puts it on the command line of the page. When
nothing changed, for example after a restart on the same day, no file is written and the time
stays. `go test -run '^$' -bench . -benchmem ./render` measures this for 100 and
1 000 domains.

The pages:

| Page | URL in the UI | Content |
|------|---------------|---------|
| `overview.md` | home page (`.`) | One-sentence summary, `// needs a look` (failed syncs, then expired, due soon, transfer in progress, unlocked, no expiry date, each with a hint what to do; `notices.js` adds the notices, see [Notices in the UI](#notices-in-the-ui)), the domains without a finding as one collapsed line (`notices.js` leaves out those with a reminder row), the sync state as one line, the dashboard (`// expiry` bar with the groups expired, ≤ 30, 31–90 and > 90 days, `// next 12 months` timeline; thresholds `render.ImminentDays` and `render.ComingDays`, see `render/dashboard.go`), `// recent changes` (up to eight changes of the last 30 days, left out when there are none) |
| `domains.md` | `?page=domains` | Table of all domains |
| `deadlines.md` | `?page=deadlines` | All domains by expiry date, the earliest first; unknown dates last. Below the list, `// calendar` with the subscription link (filled in by `keys.js`) |
| `manual.md` | `?page=manual` | Every manual domain with its input, its RDAP data and the source of its expiry date |
| `stats.md` | `?page=stats` | Summary, expiries per month, domains per registrar and top-level domain, renewal cost, lock and auto-renew, registration dates, per-domain table; see [Statistics](#statistics). At the end, `// dashboard widget` with the key for dashboards (filled in by `keys.js`, see [Summary for dashboards](#summary-for-dashboards)) |
| `registrars.md` | `?page=registrars` | Registrar accounts and their sync state |
| `account-<id>.md` | `?page=account-<id>` | Status, last error and domains of one account |
| `domain-<name>.md` | `?page=domain-<name>` | Detail page of one domain (Punycode name); see [Detail pages and contacts](#detail-pages-and-contacts) |

The by-expiry table has a *Source* column: `API` (registrar API), `manual`
(entered by hand) or `manual, RDAP` (entered by hand and completed from
RDAP). The Domains table offers the source as a filter; it and the account
pages mark an expiry date from RDAP with `rdap`. Domain names are shown in
Unicode where
[normalisation](#domain-normalisation) allows it.

The pages are Markdown with embedded HTML for sections, rows and status
marks, because Showdown has no Markdown syntax for elements with classes.
Every value from outside passes through `render.Text`, which turns all ASCII
punctuation into numeric entities, so data can never form a tag, an
attribute or Markdown syntax. All UI strings of the generated pages, the
date format and the plural rules live in `render/strings.go` (British
English); a translation is a second value of the same type.

Pages of accounts that are no longer configured and of domains that left
the portfolio are removed. Until the first
sync, embedded placeholders are shown. The header, its menu, the footer and the *Add
domain* page do not depend on the data: `web.FS` puts them in from
`render` (`static.go`), so their texts live in `render/strings.go` as well.
An unknown address shows the embedded `404.md`, with links to the overview
and the domain list. The menu in the header (`menu.json`, from
`render.MenuPage`) links to the
overview, the domains, the stats and the registrars; *add domain* sits on the
right of the header, and the domains page links to the deadlines and the
manual domains.

All writes are atomic: the store writes to a temporary file in the same
directory and renames it over the target.

### Days left

Values that change with the date alone would make a sync rewrite a page
every day although no data changed. Domain pages and the lists (*Domains*,
*By expiry*, *Entered by hand*, the account pages, the per-domain table of
the stats) therefore name only the expiry time, in `data-dh-until` as an
RFC 3339 time in UTC, with the expiry date as the text in its place.
`web/assets/js/days.js` works out the rest when the page is shown, with the
browser's clock and the rule of `model.DeadlineFor` (a started day counts
as a whole one):

- the days-left badge with its group, glyph and colour, and on a domain
  page the days behind the expiry date (`data-dh-left`); `data-dh-plain`
  marks an archived domain, which gets plain text;
- `data-dh-days` and the states `expired` and `soon` in `data-dh-status` of
  a row's `data-dh-row` element, which the list sorts and filters by, so
  `index.html` loads `days.js` before `domain-list.js`;
- the coloured edge of a row (`data-dh-days-row`) and, on a domain page, the
  next step that holds today (`data-dh-state`, `data-dh-when`,
  `data-dh-role`); the other prepared steps stay `hidden`.

The texts and the limits of the groups (`ImminentDays`, `ComingDays`) come
from `render/strings.go` as JSON in `data-dh-days-ui` on the command line
of every page; the arithmetic is in `core-widgets.js`. If the script does not
run, the expiry date stays where the days would be, and a domain page shows
the next step that does not depend on the date.

Two pages still count days on the server, because they group and sort by
urgency: the overview (summary sentence, `// needs a look`, *all good*,
expiry bar, timeline, recent changes) and the stats (months, due-soon
count, age). Each is one file, so a day costs at most these two writes
and `updated.md`, whatever the number of domains. Reminders, the
calendar feed, the summary API and ntfy do not read the pages and keep
their own dates.

### Statistics

The stats page (`render/stats.go` for the figures, `render/statspage.go` for
the page) is computed from `domains.json` at every render, without archived
domains (see [Archived domains](#archived-domains)). It counts only
what is known and states how many values are missing; nothing is estimated.

| Section | Source | Notes |
|---------|--------|-------|
| Summary | all domains | Number of domains and accounts, expiries in the next 12 months; due-soon (30 days) and expired counts in the alarm colour |
| Expiries, next 12 months | expiry date (registrar API, RDAP or by hand, as on the other pages) | One column per calendar month from the current month; an extra *expired* column; later and unknown dates are counted below the chart |
| Domains per registrar | `account` | Accounts of manual domains (for example `Hetzner`) count as registrars |
| Domains per top-level domain | domain name | The last label, shown in Unicode |
| Renewal cost per year | `cost`, `prices` | Current renewal price, summed per account and currency in 1/10,000 without floating point; bars compare amounts of the same currency only. INWX and manual domains have prices |
| Renewals recorded, per year | `prices` history | `renewed` snapshots summed per calendar year and currency; shown only when there is at least one |
| Lock and auto-renew | `locked`, `auto_renew` | Locked, unlocked (alarm colour) and unknown; auto-renew off is not a finding on its own |
| Registered, by decade | `created` from the registrar (INWX), filled from RDAP where the registrar has none, or `registered` from RDAP for manual domains | IONOS and OVHcloud return no registration date; `.de` and `.eu` have no RDAP |
| Per domain | all of the above | Registration date, age in full years, expiry, days left, renewal price now, when added and at the last renewal, oldest first, collapsed |
| Dashboard widget | `summary.json` | The key for `GET /api/summary`, filled in by `keys.js`; also on a page without domains (see [Summary for dashboards](#summary-for-dashboards)) |

The charts are HTML lists with inline SVG bars. Sizes are SVG attributes
inside a `viewBox`; colours come from classes in `app.css`, so no chart
needs a `style` attribute or a script, and dark mode and phone width follow
the stylesheet. Every figure is also shown as text next to its bar; the
month chart is hidden from screen readers and has a table with the same
numbers under *Show as table*.

## HTTP API

| Method and path | Purpose |
|-----------------|---------|
| `GET /api/domains` | List all domains as JSON |
| `POST /api/domains/lookup` | Look up one domain: registrar accounts from the last sync, RDAP live; the result is not saved |
| `POST /api/domains` | Add a manual domain |
| `POST /api/domains/{name}/archive` | Archive a domain (Punycode name) in DomainHaven; see [Archived domains](#archived-domains) |
| `POST /api/domains/{name}/restore` | Restore an archived domain |
| `POST /api/accounts/{id}/archive` | Archive all domains of an account that is no longer configured; `409` for a configured one, `404` if no such account keeps domains |
| `POST /api/sync` | Start a sync now; body `{}` with `Content-Type: application/json` |
| `GET /api/accounts` | Registrar accounts from `config.json` with the names of their variables and whether each is set, plus the adapters of the form |
| `POST /api/accounts` | Add a registrar account to `config.json` |
| `POST /api/accounts/{id}` | Change a registrar account in `config.json` |
| `POST /api/accounts/{id}/delete` | Remove a registrar account from `config.json` |
| `GET /api/calendar` | The calendar subscription link relative to the UI, `{"path": "calendar.ics?token=…"}`; `{}` while there is no link yet (a `GET` creates nothing) |
| `POST /api/calendar/reset` | Replace the key of the calendar link; answers with the new link |
| `GET /api/notices` | The notices this instance shows, not dismissed, with the UI texts: `{"notices": [...], "texts": {...}}`; see [Notices in the UI](#notices-in-the-ui) |
| `POST /api/notices/dismiss` | Dismiss notices, `{"ids": [...]}`; answers with the remaining list |
| `GET /calendar.ics` | Calendar feed (`text/calendar`); the key in `?token=` or the normal sign-in; see [Calendar feed](#calendar-feed) |
| `GET /api/summary` | Key figures for dashboards as JSON; the dashboard key as `Authorization: Bearer` or the normal sign-in; see [Summary for dashboards](#summary-for-dashboards) |
| `GET /api/summary/key` | The dashboard key, `{"key": "…"}`; `{}` while there is no key yet (a `GET` creates nothing) |
| `POST /api/summary/key/reset` | Replace the dashboard key; answers with the new one |
| `GET /healthz` | Health check for the container runtime |

Every route except `GET /healthz`, `GET /calendar.ics` and `GET /api/summary` (key or sign-in) requires authentication (HTTP Basic Auth
over TLS terminated in front of the container). User name and password are
compared in constant time as HMAC-SHA-256 values under a key that each
process draws at start with `crypto/rand`; the values stay in memory and are
never stored.

Sign-in attempts are limited by `httpapi.signInGuard`
(`httpapi/throttle.go`), one for all routes of a handler. Every request that
sends Basic Auth credentials first takes one of `MaxWaitingSignIns` (8)
places, and only then are its credentials checked. The right ones give the
place back right after the check and pass without waiting. Wrong ones keep
it for `SignInDelay` (300 ms) and only then get their `401`; the place stays
taken for the whole delay even if the client closes the connection, so
leaving early neither frees it nor gives an earlier answer. The instance
therefore checks at most 8 / 0.3 s, about 27 credentials per second, however
many requests arrive at once. While all places are taken, a further request
with credentials gets `429 Too Many Requests` with `Retry-After: 1` at once
and its credentials are not checked, so `429` says nothing about them. The
trade-off is deliberate: during a flood the right credentials can get `429`
too and the owner tries again. The places
are counted for the whole instance and not per client address, also when
`DOMAINHAVEN_TRUSTED_PROXIES` names the client behind a reverse proxy: so
the guard bounds the attempts in total however many addresses they come
from, needs no state per address and does not depend on the list of
proxies being right. Nothing is locked and
there is no state beyond the waiting requests: 300 ms after the last attempt
every place is free again. Requests without credentials get their `401` at
once and take no place; with `DOMAINHAVEN_AUTH=none` requests with
credentials pass too and give their place back at once; `/healthz`, the calendar feed with a valid key and
`/api/summary` with a bearer token do not pass the guard at all. `serve` refuses a sign-in password shorter than
`config.Mode.MinPasswordLength` characters at start: twelve in `prod`, one
in `dev`.

Before the sign-in, every route except `GET /healthz` checks the `Host`
header (`httpapi/hosts.go`). A request is served when its host, compared
without the port and without regard to case, is an IP address (IPv4, or
IPv6 in brackets), `localhost` or one of `httpapi.Options.AllowedHosts`.
`serve` fills that list from `config.Config.HostNames`: the host of
`DOMAINHAVEN_BASE_URL` and the names in `DOMAINHAVEN_ALLOWED_HOSTS`. Any
other host, an empty one included, gets `421 Misdirected Request` with a
plain-text hint that names both settings and does not repeat the host. The
check is the same with `DOMAINHAVEN_AUTH=basic` and `none`, so there is one
behaviour to reason about, and an instance behind a reverse proxy sets one
of the two variables to the name the proxy sends. The first request under
each refused name writes one `WARN` line with the name; after 16 different
names the check stays silent, so foreign requests cannot fill the log.
`/healthz` is exempt because the container runtime and monitoring call it
under whatever name they use.

The server handles at most `httpapi.MaxConcurrentRequests` (32) requests
at the same time. `requestLimit` in `httpapi/server.go` counts them with a
buffered channel in front of the `Host` check and the sign-in, on every
route except `GET /healthz`. Nobody waits for a place: while all are
taken, a further request gets `503 Service Unavailable` with
`Retry-After: 1` and `Cache-Control: no-store` at once, whatever it asks
for and whether or not it carries credentials. A place is free again as
soon as its request is answered, also when the handler panics. The limit
bounds how many requests read files at the same moment, and with that the
number of operating system threads the Go runtime starts for them; the
process limit of the [Compose example](#compose-example) is sized to it. A
browser opens at most six connections per host, so an instance for a
household or a team stays far below 32. A failed sign-in keeps its place
while it waits, which is why at most eight of them wait. `/healthz` is not
counted, so the health check of the container answers under load. The
first refused request writes one `WARN` line, further ones are counted and
written as one line per minute, like failed sign-ins.

Look-ups and new manual domains ask RDAP, and a manual sync signs in at
every registrar account. `costGuards` in `httpapi/quota.go` bounds both for
the whole instance, like the sign-in brake. `POST /api/domains/lookup` and
`POST /api/domains` share a token bucket: `httpapi.LookupBurst` (20) in a
row, then one every `httpapi.LookupRefill` (15 s). `POST /api/sync` starts at
most once per `httpapi.MinSyncInterval` (one minute), counted from the last
accepted manual sync. Both answer `429 Too Many Requests` with `Retry-After`
in whole seconds; only requests that passed the sign-in and the origin check
are counted. Refusals are logged per minute like the other limits.

The address a log line names for a request is worked out once, by
`httpapi.clientAddress` (`httpapi/clientaddr.go`), the outermost handler,
and kept in the request context; the access log and the warnings of the
limit, the sign-in guard and the calendar feed read it from there.
`r.RemoteAddr` and the headers stay as they are. Without
`DOMAINHAVEN_TRUSTED_PROXIES` (`httpapi.Options.TrustedProxies`) the
handler is left out and every line names `r.RemoteAddr`, the TCP peer with
its port. With the list, `resolveClient` decides:

- If the peer is not in the list, `X-Forwarded-For` is ignored, since any
  client can send it.
- Otherwise it reads the entries of all `X-Forwarded-For` headers from
  right to left, header after header, because each proxy appends the
  address it got the request from. The first entry that is not in the list
  is the client: `remote` is that address without port and `via` is
  `r.RemoteAddr`. Entries further left may come from the client and are
  never looked at.
- Empty entries are skipped, as for any header list (RFC 9110).
- An entry that is not an IP address stops the search before the client is
  found: left of it, the client could have chosen the address. The line
  then names the peer, the same as when the header is missing or every
  entry is in the list.
- An entry may carry a port (`192.0.2.10:51234`, `[2001:db8::7]:443`), an
  IPv6 address may stand in brackets, a zone is dropped, and an IPv4
  address in IPv6 notation is compared and logged as the IPv4 address
  (`netip.Addr.Unmap`), the peer included. `config.ParseTrustedProxies`
  treats the list the same way.
- `Forwarded` (RFC 7239) is not read.

Only parsed addresses (`netip.Addr.String`) reach the log, never the raw
header; `via` and the peer without a list pass through `logsafe.String` as
before. The address is used for the log only; the sign-in guard and the
limit of concurrent requests count for the whole instance.

`config.ParseTrustedProxies` reads the list from the environment only, so
whoever can write to the data volume cannot make the server trust another
address through `config.json`. Entries are IP addresses (a single address
counts as `/32` or `/128`) and networks in CIDR notation. A host name, a
port, brackets, a zone or a network with bits set after the prefix length
(`192.0.2.7/24`, where `192.0.2.0/24` or `192.0.2.7` was meant) is an
error at start that names the entry; all invalid entries are reported
together. An entry that covers every address of a family (`0.0.0.0/0`,
`::/0`, also `::ffff:0:0/96`) lets any client choose its address in the
log; `serve` accepts it and logs a warning at every start
(`config.Config.TrustedProxiesForEveryAddress`). A second warning names
very large networks, IPv4 shorter than `/8` and IPv6 shorter than `/32`
(`config.Config.TrustedProxiesTooWide`): every device in them can choose
its address in the log, and a list that covers every address in parts
(`0.0.0.0/1,128.0.0.0/1`) shows up there. Every listed address counts as a
proxy, including other containers in a listed Docker network and, through
the gateway, programs on the host that use a published port; the README
therefore recommends the proxy's address or a network of its own for the
proxy and DomainHaven.

`DOMAINHAVEN_AUTH=none` replaces Basic Auth with `httpapi.NoAuth`, which lets
every request through. It is meant for local development with the port on
`127.0.0.1`, or for a reverse proxy in front that authenticates and is the
only way in. Only the authentication step changes: the check of the `Host`
header, the security headers and
CSP, `http.CrossOriginProtection`, the JSON and size checks of the `POST`
routes and `/healthz` behave the same. `serve` logs a warning at every start,
and the embedded `header.md` gets a note (`render.AuthOffNote`, inserted by
`web.WithHeaderNote`) so the state is visible on every page. The mode is read
from the environment only, so whoever can write to the data volume cannot
switch the sign-in off through `config.json`; unknown values are an error,
and `none` together with `DOMAINHAVEN_AUTH_USER` or `DOMAINHAVEN_AUTH_PASSWORD`
(or their `_FILE` variants) refuses to start, because the intent is unclear.

`POST /api/sync` does not wait for the sync. It answers `202` with
`{"status":"started"}`, or `409` with `{"status":"running"}` while a sync is
running or already requested. Within `httpapi.MinSyncInterval` (one minute)
of the last accepted manual sync it answers `429` with `Retry-After` and
`{"status":"too_soon","retry_after":<seconds>}`; requests that found a sync
running do not count. The scheduled sync and the sync after a change to an
account are not affected. The result appears in `GET /api/domains` under
`accounts`. Because browsers send Basic Auth credentials with requests from
other sites too, `POST` requests from a foreign origin are refused with `403`
(`http.CrossOriginProtection`).

Every `POST` takes a JSON body with `Content-Type: application/json`; anything
else is refused with `415`. Routes without input, such as `POST /api/sync`,
`POST /api/calendar/reset`, `POST /api/summary/key/reset` and the archive
and delete routes, take the empty object `{}`. An
HTML form of another site cannot send this type, and a script of another site
would need a CORS preflight, which DomainHaven never allows. The body may be
at most 8 KiB (`413`), unknown fields and trailing data are refused (`400`).

```json
POST /api/domains/lookup
{"domain": "münchen.example"}

POST /api/domains
{"domain": "münchen.example", "account": "Hetzner", "expires": "2027-03-01",
 "renewal": "12.50", "currency": "EUR", "notes": "Invoice number in the customer area"}
```

Only `domain` and `account` are required. The look-up answers `200` with the
normalised name (`domain`, `unicode`), existing records (`existing`), one
entry per registrar account (`accounts`: `id`, `label`, `adapter`,
`managed`, `synced_at`, `error`) and the RDAP data (`rdap`). The save answers `201` with
the stored record. Errors are JSON `{"error": "...", "field": "..."}`: `400`
for invalid input, `409` if the domain is already there, `409` when 1000
manual domains are there already, `429` with `Retry-After` when the quota
below is used up, `503` while the public suffix list is not available. Other errors answer `500` without
details; the details go to the log. Both routes write an audit event:
`domain.lookup` at `INFO`, because it changes nothing, and `domain.add` at
every log level.

The account routes follow the same rules: JSON body, at most 8 KiB, unknown
fields refused, foreign origins refused. `POST /api/accounts/{id}/delete`
takes an empty JSON object `{}` for that reason.

```json
POST /api/accounts
{"id": "inwx-main", "adapter": "inwx", "label": "INWX", "endpoint": "ote",
 "secrets": {"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"}}
```

`GET /api/accounts` answers with `accounts` (each with `id`, `adapter`,
`label`, `endpoint`, `api` and `secrets`: `name`, `ref`, `required`, `set`),
`adapters` (the descriptions the form is built from) and `sync` (whether a
save starts a sync). A save answers `201` (add) or `200` (change, remove)
with the stored `account` and `sync`: `started`, `running` (the change
applies from the next sync), `off` (`serve -no-sync`) or `failed`. Errors
are JSON `{"error": "...", "field": "...", "fields": [{"field": "...",
"error": "..."}]}`: `400` for invalid input with every invalid field (`id`,
`adapter`, `label`, `endpoint`, `secrets.<name>`), `404` for an unknown
account, `409` for an id that is already taken or a `config.json` that
cannot be read.

## Configuration and secrets

Secrets come from environment variables, never from `config.json` or the
repository. Each secret also has a `_FILE` variant that names a file to read
the value from, for container secrets:

```
DOMAINHAVEN_INWX_MAIN_PASSWORD=...
DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE=/run/secrets/inwx_main_password
```

All variables start with `DOMAINHAVEN_`. A secret reference in
`config.json` is the name of the variable, for example
`"password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"`.

`config.json` is optional; without it the defaults apply. Unknown keys are an
error, so typos do not go unnoticed. Environment variables override the file:
(booleans accept `true` or `false` only; any other value is an error at start)

| Key | Variable | Default |
|-----|----------|---------|
| `listen_addr` | `DOMAINHAVEN_LISTEN_ADDR` | `:8080` |
| `log_level` | `DOMAINHAVEN_LOG_LEVEL` | `warn`; `debug` with `DOMAINHAVEN_ENV=dev` |
| `log_format` | `DOMAINHAVEN_LOG_FORMAT` | `text`; `json` writes one JSON object per line |
| `sync_interval` | `DOMAINHAVEN_SYNC_INTERVAL` | `6h` (at least `1m`); a Go duration |
| `account_time_limit` | `DOMAINHAVEN_ACCOUNT_TIME_LIMIT` | `6m` (`1m` to `1h`); a Go duration, see [Time limits](#time-limits) |
| `rdap_enabled` | `DOMAINHAVEN_RDAP_ENABLED` | `true`; `false` switches RDAP lookups off, for manual domains and for filling registrar gaps |
| `price_history` | `DOMAINHAVEN_PRICE_HISTORY` | `true`; `false` records only `added` and `renewed` prices, see [Price history](#price-history) |
| `prices_with_vat` | `DOMAINHAVEN_PRICES_WITH_VAT` | `true`; `false` asks registrar APIs for net prices where they distinguish (INWX: `vat` parameter of `domain.getPrices`) |
| `base_url` | `DOMAINHAVEN_BASE_URL` | none; address of the UI for links in notifications. Its host is one of the names the server answers under (see [HTTP API](#http-api)) |
| – | `DOMAINHAVEN_ALLOWED_HOSTS` | none; more host names the server answers under, comma-separated, without scheme, port or path. Environment only; an invalid entry is an error at start |
| – | `DOMAINHAVEN_TRUSTED_PROXIES` | none; IP addresses and CIDR networks of the reverse proxies whose `X-Forwarded-For` names the client in the log, comma-separated (see [HTTP API](#http-api)). Environment only; an invalid entry is an error at start, an entry for every address or a very large network a warning |
| `ntfy_topic` | `DOMAINHAVEN_NTFY_TOPIC` | none; notifications are off without it |
| `ntfy_url` | `DOMAINHAVEN_NTFY_URL` | `https://ntfy.sh`; HTTPS only, `http://` also with `DOMAINHAVEN_ENV=dev` |
| `ntfy_priority` | `DOMAINHAVEN_NTFY_PRIORITY` | by message; `1` to `5` or `min`, `low`, `default`, `high`, `max` |
| `ntfy_tags` | `DOMAINHAVEN_NTFY_TAGS` | none; comma-separated |
| `notify_days` | `DOMAINHAVEN_NOTIFY_DAYS` | `30,14,7,1`; `none` switches expiry reminders off; also the reminders in the [calendar feed](#calendar-feed) |
| `update_check` | `DOMAINHAVEN_UPDATE_CHECK` | `off`; `version`, `security` or `all` (`config.UpdateCheckMode`): what the daily check asks GitHub for (release images only, see [Version and update check](#version-and-update-check)); any other value, `true` and `false` included, is an error at start |
| `accounts` | `DOMAINHAVEN_<ADAPTER>_[<NAME>_]<SECRET>`, `_ENDPOINT`, `_LABEL` | none; see [Detected accounts](#detected-accounts) |

The data directory is set with `serve -data-dir`, `DOMAINHAVEN_DATA_DIR` or
defaults to `/data`. The sign-in for the UI and the API comes from
`DOMAINHAVEN_AUTH_USER` and `DOMAINHAVEN_AUTH_PASSWORD` (or their `_FILE`
variants); `serve` refuses to start without them unless `DOMAINHAVEN_AUTH`
is `none` (see [HTTP API](#http-api); the default is `basic`).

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
    },
    {
      "id": "ionos-main",
      "adapter": "ionos",
      "label": "IONOS",
      "secrets": {
        "api_key": "DOMAINHAVEN_IONOS_MAIN_API_KEY"
      }
    },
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
  ]
}
```

Keys of an account:

| Key | Meaning |
|-----|---------|
| `id` | Lowercase letters, digits and dashes; used in file names and links |
| `adapter` | Registrar adapter: `inwx`, `ionos`, `ovhcloud`, or `manual` for a registrar without an API. An unknown adapter stops `serve` and `sync` at start |
| `label` | Name shown in the UI; defaults to the id |
| `endpoint` | Adapter endpoint; for `inwx` either `production` (default) or `ote`; for `ionos` only `production` (default); for `ovhcloud` either `eu` (default) or `ca` |
| `secrets` | Secret references; for `inwx`: `user` and `password` (required), `totp_secret` (optional, Base32 seed for accounts with two-factor authentication); for `ionos`: `api_key` (required, `prefix.secret`); for `ovhcloud`: `application_key`, `application_secret` and `consumer_key` (all required) |

Unknown secret names are an error. A secret that is referenced but not set
makes that account fail at sync time, with the variable name in the error.

Accounts can be written by hand or from the *Registrars* page (see
[Registrar accounts from the UI](#registrar-accounts-from-the-ui)); both end
up in the same `accounts` list and are the same thing.

### Environment: prod and dev

`DOMAINHAVEN_ENV` selects the environment, `config.Mode`: `prod` (default)
or `dev`. `config.Load` reads it from the environment only, like
`DOMAINHAVEN_AUTH`, so whoever can write to the data volume cannot switch an
instance to `dev`; any other value is an error and `serve` does not start.
The mode is parsed first because it sets the default log level and decides
which ntfy URLs are valid.

There is no global switch. `config.Config.Mode` is passed down, and every
place that behaves differently asks one of its methods instead of comparing
the value, so `config/mode.go` lists everything `dev` allows:

| Method | `prod` | `dev` | Used by |
|--------|--------|-------|---------|
| `AllowsPlainHTTP` | false | true | `config.ParseNtfyURL` accepts `http://`; `newNotifier` uses `registrar.HTTP.ClientAllowingHTTP`, which keeps the host allowlist and the redirect limit |
| `ShowsVersionWithoutSignIn` | false | true | `serve` adds the footer with version and commit also with `DOMAINHAVEN_AUTH=none` |
| `DetailedErrors` | false | true | `httpapi.Options.DetailedErrors`: a response with status 500 appends the reason, passed through `logsafe.Err` |
| `DefaultLogLevel` | `warn` | `debug` | `config.Load` when `DOMAINHAVEN_LOG_LEVEL` is not set |
| `MinPasswordLength` | 12 | 1 | `serve` refuses a shorter sign-in password at start (`newAuth`); counted in characters, and the message names the variable, never the password |
| `Dev` | false | true | the `DEV – do not run publicly` note in the header (`render.DevModeNote`) and the `DEV – do not run publicly` warning at start |

What stays the same in both: the security headers and the Content Security
Policy, the check of the `Host` header, the sign-in with its delay for wrong
credentials, cross-origin protection, the redaction and
neutralisation in the log, HTTPS for registrars, RDAP, reference data and
GitHub, and update and security notices through ntfy only. The start line
of `serve` carries `env` and is written at every log level, like the audit
lines for changes (see
[Logging](#logging)).

### Detected accounts

`config.json` is not needed for registrar accounts. At start, `setup` in
`cmd/domainhaven` calls `registrar.Registry.Detect` with `os.Environ()`. It
looks for variables named

```
DOMAINHAVEN_<ADAPTER>_[<NAME>_]<SECRET>[_FILE]
DOMAINHAVEN_<ADAPTER>_[<NAME>_]ENDPOINT
DOMAINHAVEN_<ADAPTER>_[<NAME>_]LABEL
```

and groups them by adapter and name into one account each. Each adapter
registers its secret names with `Registry.SetCredentials`
(`registrar.Credentials`: required and optional); the factory checks an
account against the same lists, so detection and configuration cannot drift
apart. `<SECRET>` is the secret name in upper case; the longest match wins,
so `APPLICATION_SECRET` is never split at a shorter name.

| Rule | Behaviour |
|------|-----------|
| Account id | adapter, then `<NAME>` in lowercase with `_` as `-`; without `<NAME>` just the adapter (`DOMAINHAVEN_IONOS_API_KEY` → `ionos`) |
| Set or not | a variable counts if it is not empty; a `_FILE` variable if it is not blank. Files are not read at start |
| Secrets | every required secret is referenced, also a missing one; optional ones only when set |
| Incomplete set | stays an account. The start log has `incomplete credentials` with the missing names, and every sync fails with `secret not found: set <VAR> or <VAR>_FILE`, shown on the registrars page |
| Endpoint | from `..._ENDPOINT`, checked by the adapter like `endpoint` in `config.json`; `_ENDPOINT_FILE` is not used |
| Label | from `..._LABEL`; whitespace is collapsed, more than 64 characters or an unprintable one stops the start; `_LABEL_FILE` is not used |
| Without an API | `DOMAINHAVEN_MANUAL_[<NAME>_]LABEL` alone makes an account with the adapter `manual` |
| Ignored | a variable under a known adapter prefix that matches no secret, a set of an API adapter with only an endpoint or label, or an id longer than 63 characters. Unless `config.json` references it, it is logged as `variable not recognised` with the most similar name that would have been detected (`Registry.Candidates`) |
| Values | `registrar.Detection` holds names only, never values |

`Detection.Merge(configured)` joins both: first the accounts from
`config.json`, then the detected ones. A detected set is dropped (logged as
`detected credentials ignored; config.json takes precedence`) if an account
in `config.json` has the same id or references one of its variables, because
then they are the same credentials. Existing setups therefore keep their
accounts and ids. Code that changes `config.json` at run time calls `Merge`
again with the new list.

`model.RegistrarAccount.Origin` (`config` or `detected`) is never written to
`config.json` (`json:"-"`), so writing the accounts back can never pin a
detected account there. `config.Load` sets `config` on every account from the
file; `config.Config.Accounts` holds only those. The sync copies the origin
into `model.AccountStatus.origin`, and the registrars page and the account
page show it in the column *Origin*. Data from older versions has no origin
and counts as `config.json`.

Detection runs once at start: the environment of a running process does not
change, and the values, including the files behind `_FILE`, are read afresh
at every sync anyway.

There is no probing. The adapter is part of every variable name, so a
credential set is never ambiguous, and trying a credential against several
registrars would send it to registrars it does not belong to. Generic names
without an adapter, such as `DOMAINHAVEN_API_KEY`, are not detected; they
are reported as unknown variables.

**Unknown variables.** A variable that starts with `DOMAINHAVEN_` and that
nothing reads is nearly always a typing error, and the setting that was
meant then keeps its default. `Detect` therefore also collects every set
variable with the prefix that belongs to no adapter
(`Detection.Unknown`); `Merge` drops the names that `config.json`
references as secrets. `logUnknownVariables` in `cmd/domainhaven` leaves
out the settings of the instance (`config.KnownEnv`: `config.ReservedEnv`
and the `_FILE` variants of the secrets in `config.SecretEnv`) and the two
names that only `compose.yaml` reads (`config.ComposeEnv`:
`DOMAINHAVEN_VERSION`, `DOMAINHAVEN_PORT`), and writes one line at `WARN`
for each remaining name:

```text
level=WARN msg="unknown variable; it has no effect, check the name" variable=DOMAINHAVEN_LISTEN similar=DOMAINHAVEN_LISTEN_ADDR known="see the settings table in README.md"
```

`similar` is the known name with the smallest edit distance (insert,
delete, replace, or swap two neighbours), compared without case on the
part after the prefix and relative to the longer of the two names; the
first name in alphabetical order wins a tie. The line carries names only,
never the value, and the name passes through `logsafe.String`. An empty
variable counts as not set and is not reported. A new setting must be
added to `config.ReservedEnv`, otherwise it is reported here; a test
checks that every `Env…` constant of `config` is known.

The UI is served from the binary. Markdown files in `/data/pages/` override
or extend the embedded pages under `pages/`; only `.md` files directly in that
directory are served from the data volume, never scripts or styles.

Secret values are held in a dedicated type that redacts itself when it is
logged or formatted, so a secret cannot end up in a log line by accident.

An OpenBao secret backend is an idea for a later milestone; the `secret/`
interface keeps the door open for it.

## Security and hardening

- **Outbound HTTP.** One shared transport with dial, TLS handshake and
  response timeouts, TLS 1.2 or newer, at most three redirects and a
  30-second limit per request.
  Each registrar account has its own rate limit (at least 500 ms between two
  requests).
- **Known hosts only.** Each account's client accepts only HTTPS requests to
  the known API hosts of its adapter, redirects included. Other hosts are
  refused before a connection is made.
- **Environment.** `DOMAINHAVEN_ENV=prod` (default) keeps every outbound
  request on HTTPS, the version behind the sign-in and the reason of a
  failed request in the log. `dev` relaxes exactly these points for work on
  a developer machine (see [Environment](#environment-prod-and-dev)).
- **Allowlisted endpoints.** Each client calls only the endpoints it needs.
  The IONOS client sends `GET` requests to the domain list and the domain
  details. The OVHcloud client sends `GET` requests to `/auth/time`,
  `/domain` and `/domain/{serviceName}`. The INWX client calls the DomRobot
  methods on its allowlist (`account.login`, `account.unlock`,
  `account.logout`, `domain.list`, `domain.info`, `domain.getPrices`).
- **Calendar link.** The calendar feed accepts a 256-bit key from the link instead of the sign-in, compared in constant time and never logged; it can be replaced at any time (see [Calendar feed](#calendar-feed)).
- **Dashboard key.** `/api/summary` accepts a separate 256-bit key as a bearer token instead of the sign-in; it opens that route only, is compared in constant time, never logged and can be replaced at any time (see [Summary for dashboards](#summary-for-dashboards)).
- **Sign-in.** At most eight sign-ins are checked at the same time for the
  whole instance; a wrong one keeps its place for a fixed 300 ms before its
  answer, which caps the checks at about 27 per second. Above that every
  request with credentials gets `429` at once, before any check; the right
  credentials pass without waiting whenever a place is free, and nothing is
  locked (see [HTTP API](#http-api)). In `prod`
  the password has at least twelve characters, or `serve` does not start.
  Failed sign-ins and rejected calendar and dashboard keys are logged as
  one line per minute. The app speaks plain HTTP and expects a reverse proxy with TLS in
  front; facing the internet directly is not a supported setup.
- **Concurrent requests.** The server handles at most 32 requests at the
  same time; a further one gets `503` with `Retry-After` at once, and
  `/healthz` is not counted (see [HTTP API](#http-api)). Together with the
  timeouts of the server and the limits of the container this keeps memory,
  threads and open files bounded.
- **Costly actions.** Look-ups and new manual domains share a small quota,
  a manual sync starts at most once a minute, and at most 1000 domains are
  added by hand; the look-up answers the registrar accounts from the last
  sync (see [HTTP API](#http-api)).
- **Host names.** The server answers only under an IP address, `localhost`,
  the host of `DOMAINHAVEN_BASE_URL` and the names in
  `DOMAINHAVEN_ALLOWED_HOSTS`; other `Host` headers get `421` before the
  sign-in, with and without authentication (see [HTTP API](#http-api)).
- **Client address.** `X-Forwarded-For` counts only for a request from an
  address in `DOMAINHAVEN_TRUSTED_PROXIES`, and only up to the first entry
  that is not a listed proxy, so a client cannot choose the address the log
  shows for it. Without the list the log names the TCP peer; the address
  serves the log only (see [HTTP API](#http-api)).
- **Cross-origin requests.** `POST` requests from foreign origins are
  refused, so another site cannot start a sync with the browser's stored
  sign-in.
- **Audit.** Changes, sync runs and per-account results go to an audit
  emitter; the default writes `slog` lines with `audit=true`. A change
  (an account added, changed or removed, a domain added, archived or
  restored, a new calendar link) is written at every log level, so it
  leaves a line also at the `prod` default `warn`; sync runs and look-ups
  follow the level (see [Logging](#logging)).
- **RDAP.** RDAP servers come only from the IANA bootstrap file, over HTTPS.
  DomainHaven never follows a user-supplied RDAP URL or a link in an RDAP
  answer; only names that passed normalisation go into a request URL.
- **Reference files.** The IANA bootstrap and the public suffix list have
  fixed HTTPS URLs, a size limit and a host allowlist of their own.
- **Domain normalisation.** Input is converted from IDN to punycode and
  checked against the public suffix list before any lookup. What cannot be
  converted correctly is refused (see
  [Domain normalisation](#domain-normalisation)).
- **JSON only.** The state-changing domain routes accept only
  `application/json` bodies of at most 8 KiB, in addition to the
  cross-origin check.
- **Escaping.** All data from registrars, RDAP and the configuration is
  escaped before it is written into Markdown: letters, digits and spaces stay,
  every other ASCII character becomes a numeric HTML entity, and control and
  formatting characters (such as bidi overrides) are dropped. A value can
  therefore not create links, images, tables, emphasis or HTML. The browser
  sanitises the rendered HTML a second time with DOMPurify.
- **HTTP headers.** A strict Content Security Policy and the usual security
  headers on every response. With a `DOMAINHAVEN_BASE_URL` that starts with
  `https://`, also `Strict-Transport-Security: max-age=31536000` (without
  subdomains, which the instance cannot speak for); with an `http://` base
  URL whose host is outside the local network, `serve` warns at start
  (`config.Config.PlainHTTPHost`). The API and the pages under `pages/`,
  which hold the portfolio, notes and RDAP contacts, are sent with
  `Cache-Control: no-store`, so the browser keeps no copy on disk; scripts,
  styles and fonts with `private, no-cache` and an `ETag` (see
  [Transfer size](#transfer-size)).
- **Registrar responses.** Every client limits the size of a response;
  INWX also limits all pages of `domain.list` together (8 MiB each), well
  below the memory limit of the container in `compose.yaml`.
- **Logging.** Structured logging with `log/slog`; secrets are redacted,
  and the access log leaves out query strings, headers and bodies (see
  [Logging](#logging)).

## Logging

All components log through one `*slog.Logger` that `cmd/domainhaven`
builds from `log_level` and `log_format` and passes down; there is no global
logger. It writes to stderr only. In the container, Docker collects stdout
and stderr, so `docker logs` shows everything and the read-only image needs
no log file. Errors before the configuration is loaded (an invalid
`config.json`, an unknown log format) are printed as a plain line on stderr,
since there is no logger yet.

`text` (default) is `slog.TextHandler` with `key=value` pairs; `json` is
`slog.JSONHandler` with one object per line and the keys `time`, `level`
and `msg`, for log collectors.

At start, `serve` writes the line `starting` at every log level:
`logAlways` hands the record straight to the handler, past the level check
of the logger, so `env` and `version` are in the log even at the `prod`
default `warn`. In `text` format a plain ASCII banner (`startBanner`: the
mark and the name as in the header of the UI, between separator lines, at
most 72 columns, no colour codes) goes to stderr right before it; in `json`
format the banner is left out, so every line stays one JSON object. `sync`,
`notify-test`, `healthcheck` and `version` print no banner.

`notifications on` is written the same way, so the log names the ntfy
server at every level. The warnings of the start (an unknown variable, an
open or short ntfy topic, an old build, sign-in off, trusted
proxies for every address or very large networks) are `WARN`
and therefore in the log at the `prod` default too.

| Event | Level | Message and fields |
|-------|-------|--------------------|
| Start | `INFO` | `starting` (always written, see above): `env`, `version`, `commit`, `addr`, `data_dir`, `auth`, `accounts`, `sync`, `sync_interval`, `account_time_limit`, `rdap`, `log_level`, `log_format`; then `account configured` per account with `account`, `adapter`, `endpoint`, `origin` |
| Detected accounts | `INFO`, `WARN` | `account detected from environment` (`account`, `adapter`, `variables`: names only); `incomplete credentials` (`missing`) and `variable not recognised` (`variable`, `similar`: the nearest name that would have been detected) at `WARN`; `detected credentials ignored; config.json takes precedence` (`config_account`, `reason`). Logged by `serve` and `sync` |
| Unknown variables | `WARN` | `unknown variable; it has no effect, check the name`: `variable`, `similar` (the nearest known setting), `known`; one line per set variable with the prefix `DOMAINHAVEN_` that nothing reads, names only, never the value (see [Detected accounts](#detected-accounts)) |
| Sign-in off | `WARN` | `AUTHENTICATION IS OFF ...` at every start with `DOMAINHAVEN_AUTH=none` |
| Trusted proxies | `WARN` | `trusted proxies include every address: any client can choose the address the log shows for it with X-Forwarded-For`: `entries`, `env`, `fix`; at every start while `DOMAINHAVEN_TRUSTED_PROXIES` holds `0.0.0.0/0` or `::/0` |
| Trusted proxies | `WARN` | `trusted proxies include very large networks: every device in them can choose the address the log shows for it with X-Forwarded-For`: `entries`, `env`, `fix`; at every start while `DOMAINHAVEN_TRUSTED_PROXIES` holds an IPv4 network wider than `/8` or an IPv6 network wider than `/32` (other than `/0`) |
| Update check | `INFO` | `update check on; asks api.github.com once a day`: `mode`, `version`, `urls` (every address the check contacts), `env`; or `update check off; no connection to api.github.com` (default), or `update check skipped` for edge and dev builds; once at start (see [Version and update check](#version-and-update-check)) |
| Old build | `WARN` | `this build has no version number and is old; it does not check for updates or security notices`: `version`, `commit_date`, `age_days`, `fix`; once, at start or when a running `edge` or `dev` build gets older than 30 days (see [Version and update check](#version-and-update-check)) |
| Sync | `INFO` | `sync started` (`reason`), `account synced` (`account`, `adapter`, `domains`, `duration_ms`), `sync finished` (`accounts`, `failed`, `domains`, `duration_ms`, `next_run`; `WARN` if an account failed) |
| Sync errors | `WARN`, `ERROR` | `account sync failed` (`err`, `hint`), `sync failed` when `domains.json` or the pages could not be written, `sync stopped` at shutdown |
| Notifications | `INFO`, `WARN`, `ERROR` | At start `notifications on` (`channel`, `server`, `days`, `token` and `links` as booleans; never the topic), always written like `starting`, or `notifications off`. `the ntfy topic is short for the public server ...` at `WARN` (`server`, `min_length`, `fix`) for a topic of fewer than 16 characters on the default server without a token. After a sync `expiry reminder sent` (`domain`, `days_left`), `expiry reminders sent` (`domains`, `summary`), `sync failure notification sent`, `sync recovery notification sent` (`account`); the same with `not sent` at `WARN` with `err`; `notifications skipped` and `notification state not saved` at `ERROR` |
| HTTP | `INFO` | `http request`: `method`, `path`, `status`, `bytes`, `duration_ms`, `remote`, and `via` when `remote` comes from `X-Forwarded-For` (see below); `/healthz` only at `DEBUG` |
| Host check | `WARN` | `request refused: host name not allowed`: `host`, `status`, `fix`; once per refused name and for at most 16 names (see [HTTP API](#http-api)) |
| Busy | `WARN` | `request refused: too many requests at the same time`: `remote`, `limit`, `status`, `hint`; for a request above the limit of 32 at the same time, summarised per minute like failed sign-ins (see [HTTP API](#http-api)) |
| Limits | `WARN` | `request refused: look-up quota used up` (`remote`, `path`, `status`, `retry_after_s`, `hint`) and `request refused: manual sync too soon` (`remote`, `status`, `retry_after_s`, `hint`) for a `429` from the quota of look-ups and new manual domains or the interval between manual syncs, summarised per minute like failed sign-ins (see [HTTP API](#http-api)) |
| Failed sign-in | `WARN` | `authentication failed`: `remote`, `path`, never the user name; `sign-in refused` (`remote`, `hint`) for a sign-in that got `429` because all places were taken. The first line of a kind is written at once, further ones are counted and written as one line per minute with `count`, `window` and `note` (`httpapi.eventLog`); what is still only counted at shutdown is written then |
| Calendar link | `WARN`, `ERROR` | `calendar token rejected` (`remote`, `hint`) for a wrong key, never the key, summarised per minute like failed sign-ins; `check calendar token`, `calendar link`, `renew calendar link` and `build calendar` at `ERROR` with `err`. A new link is an audit line `calendar.link_renewed` |
| Dashboard key | `WARN`, `ERROR` | `summary key rejected` (`remote`, `hint`) for a wrong bearer token on `/api/summary`, never the key, summarised per minute like failed sign-ins; `check summary key`, `summary key`, `renew summary key` and `build summary` at `ERROR` with `err`. A new key is an audit line `summary.key_renewed` |
| Shutdown | `INFO` | `shutting down` (`reason`, `timeout`) when the context ends, for example on `SIGTERM`; `stopped` at the end |
| Audit, changes | `INFO`, `WARN`, always written | `audit` with `audit=true`, `action`, `outcome`, `at`, `account` and the details: `account.add`, `account.update`, `account.remove`, `domain.add`, `domain.archive`, `domain.restore`, `calendar.link_renewed`, `summary.key_renewed`. Success as `INFO`, failure as `WARN`, both past the level check like `starting` |
| Audit, operation | `INFO`, `WARN` | The same line for `sync.run`, `sync.account`, `sync.manual` and `domain.lookup` (`audit.Event.Routine`); it follows the log level |
| Registrar requests | `DEBUG` | Method or path, status and duration; INWX request parameters with secrets replaced |
| Effective configuration | `DEBUG` | `effective config` and `effective account config` per account; each secret only as `set via <VAR>`, `set via <VAR>_FILE` or `not set (...)` (same order as `secret.Env`, the file is not read) |
| Sync per domain | `DEBUG` | `domain synced`: `account`, `domain`, `change` (`added`, `removed`, `changed` with `fields` from `sync.ChangedFields`, `unchanged`) |
| RDAP | `DEBUG` | `rdap request` (`domain`, `server`, `status`, `duration_ms`), `rdap request failed`, `rdap cache hit`, `rdap no server in bootstrap`; `rdap fill` (`domain`, `account`, `server`, filled `fields`), `rdap fill skipped`, `rdap fill postponed`, `rdap fill found nothing`; `rdap fill failed` and `rdap server rate limit, pausing requests to it` at `WARN`; `reference data from cache` / `reference data downloaded` for the bootstrap file and the public suffix list |
| Pages | `DEBUG` | `pages rendered`: `pages`, `count`, `domains`, `duration_ms` |
| HTTP details | `DEBUG` | Extra fields on `http request`: `proto`, `request_bytes`, `user_agent`, `header_names` (names only), `query` (whether a query string was present) |

Values that come from a request or a remote server (paths, the user agent,
domain names, RDAP server names, error texts and audit details) pass through
`logsafe.String` first. It turns `\r` and `\n` into the visible escapes
`\r` and `\n` and other control, line separator and bidi characters into
`\uXXXX`, so a value can never start a new log line or disguise one, whatever
the log format.

`DEBUG` never adds values of secrets, headers, cookies or query strings, and
no registrar or RDAP response bodies. Tests check this for the access log,
the effective configuration and the sync lines.

The access log is the outermost handler (`httpapi.accessLog`), so it also
records requests refused by the limit of concurrent requests (`503`), the
host check (`421`), the sign-in (`401`) or
the cross-origin check (`403`). It logs `r.URL.Path` only: no query string, no headers (so no
`Authorization`) and no body. `/healthz` is logged at `DEBUG`, because the
container health check calls it every 30 seconds. `remote` is the TCP peer
with its port. For a request from an address in
`DOMAINHAVEN_TRUSTED_PROXIES` whose `X-Forwarded-For` names a client,
`remote` is that client without port and `via` the TCP peer; this holds for
every line with `remote` (busy, failed sign-in, `sign-in refused`, calendar
key). The header itself is never logged (see [HTTP API](#http-api)).

`audit.Slog` decides by `audit.Event.Routine` how a line is written. Sync
runs and look-ups set it and go through the logger, so they follow the
level. Every other event is a change and is handed straight to the
handler, as `logAlways` does for `starting`; an action that sets nothing
is therefore always written. `Routine` is set in `sync.Syncer.emit` and at
the look-up in `registrar/manual`.

The audit lines and the operator lines overlap on purpose: the audit
emitter is an interface that can be replaced, while the operator lines
always go to the log.

Rotation is the job of the container runtime. The compose example sets the
`json-file` driver with `max-size: 10m` and `max-file: 3`.

## Build and container

### Image

The [`Dockerfile`](../Dockerfile) has two stages:

- **Build.** The official Go image (`golang:1.27`, pinned by digest) builds
  a static binary with `CGO_ENABLED=0`, `-trimpath` and `-ldflags "-s -w"`.
  Version, commit and build date are set through `-ldflags -X` from the build
  arguments `VERSION`, `COMMIT` and `DATE` and shown by `domainhaven version`.
  The build runs on the build platform and cross-compiles for the target
  platform, so multi-arch images need no emulated compiler.
- **Run.** `gcr.io/distroless/static-debian13:nonroot`, pinned by digest:
  no shell, no package manager, only CA certificates and time zone data. The
  binary is `/usr/local/bin/domainhaven`; the entrypoint is the binary and
  the default command is `serve`.

Hardening of the running container:

- Runs as UID/GID 65532 (`nonroot`), never as root.
- Works with a read-only root file system. The only writes go to `/data`
  (`domains.json`, generated pages, `cache/`), including the temporary files
  for atomic replacement, so no `tmpfs` is needed.
- `/data` is a volume. The image creates it owned by 65532 with mode `0750`;
  an empty named volume takes over that owner on first use.
- Needs no Linux capabilities: it listens on port 8080 and opens outbound
  HTTPS connections only. `cap_drop: [ALL]` and `no-new-privileges` are set
  in the compose example.
- `HEALTHCHECK` runs `domainhaven healthcheck`. The subcommand reads the same
  configuration as `serve`, calls `http://127.0.0.1:<port>/healthz` (the
  loopback address when the server listens on all addresses) without a proxy
  and with a 3-second timeout, and exits with `0` or `1`.

[`.dockerignore`](../.dockerignore) keeps the build context to the source:
no `.git`, no `.env` or `secrets/`, no data directory, no examples and no
documentation apart from the embedded UI pages.

### Compose example

[`compose.yaml`](../compose.yaml) shows one service with the hardening above
(`read_only`, `cap_drop`, `no-new-privileges`, limits for memory, CPU and
processes, log rotation), a named volume for `/data`, a dedicated network
and the port bound to `127.0.0.1`. The sign-in comes from Docker secrets
(`./secrets/auth_user`, `./secrets/auth_password`) through
`DOMAINHAVEN_AUTH_USER_FILE` and `DOMAINHAVEN_AUTH_PASSWORD_FILE`; the
image tag comes from `.env` (see [`.env.example`](../.env.example), which
holds placeholders only). Neither file contains a secret.
It sets `DOMAINHAVEN_ENV: prod` explicitly, the default, so a copied
`compose.yaml` documents the environment it runs in. The settings for a
reverse proxy (`DOMAINHAVEN_BASE_URL`, `DOMAINHAVEN_ALLOWED_HOSTS`,
`DOMAINHAVEN_TRUSTED_PROXIES`) come from `.env` and are empty by default.

`pids_limit` is 128. It counts threads, not only processes: the server
handles at most 32 requests at the same time, and the Go runtime needs a
thread for each one that is reading a file, besides its own threads, those
of the sync and the health check, which runs as a second process in the
container. Four times the limit of the server leaves room for all of them.

### Continuous integration

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on every pull
request and on pushes to `main`; it can also be started by hand
(`workflow_dispatch`):

| Job | Steps |
|-----|-------|
| Detect code changes | [`.github/scripts/code-changed.sh`](../.github/scripts/code-changed.sh) compares the pull request with its base, or a push with the previous state of `main`, and reports whether code or the image changed (Go files, `go.mod`/`go.sum`, `web/`, `Dockerfile`, `.dockerignore`, `examples/preview/`, `.github/workflows/`, `.github/scripts/`, `scripts/`, `.golangci.yml`, `e2e/`, `package.json`, `package-lock.json`, `biome.jsonc`, `tsconfig.json`). Without a usable base, everything counts as changed |
| Format, vet, test | `gofmt -l`, `go vet ./...`, `go test -race ./...` |
| golangci-lint | `scripts/check.sh lint`: golangci-lint with `gosec` and the linters in [`.golangci.yml`](../.golangci.yml) |
| Workflows (actionlint, zizmor) | `scripts/check.sh workflows`: actionlint and zizmor on `.github/`; on `main` the zizmor findings go to code scanning |
| govulncheck | `govulncheck ./...` (pinned version) |
| JavaScript tests | Node.js 26 (LTS) from `actions/setup-node`, then `node --test` on `web/tests/*.test.mjs` with full coverage of `web/assets/js/core*.js` and `node --check` on every `.js` file under `web/` (see [UI](#ui)) |
| Biome and type check | `scripts/check.sh biome types` (see [UI tooling](#ui-tooling)) |
| Browser tests (Playwright) | `scripts/check.sh e2e` in Chromium, Firefox and WebKit (see [UI tooling](#ui-tooling)) |
| Container image | `docker build` with the build cache of GitHub Actions, then a smoke test ([`.github/scripts/smoke-test.sh`](../.github/scripts/smoke-test.sh)): start the image with `--read-only`, `--cap-drop ALL` and the sample data from `examples/preview/` (`serve -no-sync`), check `/healthz`, `domainhaven healthcheck`, that the UI refuses requests without sign-in and serves pages with it. Then Trivy on the image and the `Dockerfile` (`scripts/check.sh image`): fixable `CRITICAL`/`HIGH` vulnerabilities or serious misconfigurations fail the job |

When only documentation changed, *Format, vet, test*, *golangci-lint*,
*Workflows*, *JavaScript tests*, *Biome and type check*, *Browser tests* and *Container image* are skipped (shown as skipped, not failed);
`govulncheck` always runs, since new advisories appear without code
changes. Started by hand, every job runs.

The same checks run locally through [`scripts/check.sh`](../scripts/check.sh).
CodeQL, the weekly security scans and OpenSSF Scorecard run in their own
workflows; what runs where is listed in [Checks](checks.md).

CI publishes no image: the container image job only builds and tests it.
Merges are collected on `main` until a version is tagged (see
[Releases](releases.md)). Runs on `main` are not cancelled by a newer push,
so every commit on `main` gets a result; in pull requests only the newest
push counts.

### Release

[`.github/workflows/release.yml`](../.github/workflows/release.yml) runs only
when a version tag `v*` is pushed. Setting such a tag is the decision to
publish a version; no workflow creates tags. How versions, milestones and
labels work is described in [Releases](releases.md). The workflow:

1. stops when the image tag of the version already exists in the registry
   ([`.github/scripts/image-tag-exists.sh`](../.github/scripts/image-tag-exists.sh)):
   a version is published once. Runs for the same tag never overlap
   (`concurrency`); a second run waits and then stops at this check;
2. runs the same checks as CI, golangci-lint, `govulncheck`, the JavaScript tests, Biome, the type check
   and the browser tests included;
3. builds the image for the runner's platform and scans it and the
   `Dockerfile` with Trivy, in a job of its own that can only read and signs
   in nowhere; a fixable `CRITICAL` or `HIGH` finding stops the release
   before anything is pushed;
4. builds the image for `linux/amd64` and `linux/arm64` with Buildx, without
   a build cache, and pushes it to `ghcr.io/domainhaven/domainhaven` with the
   tags `X.Y.Z`, `X.Y` and `latest` (for example `0.1.0`, `0.1` and
   `latest`); a pre-release such as `v0.1.0-rc.1` gets only `0.1.0-rc.1`.
   The job signs in to the registry only right before this push. The binary
   gets the version without the `v`, the commit and the commit date;
5. attaches the OCI labels from `docker/metadata-action` (source, revision,
   created, licence), an SPDX SBOM and build provenance (`mode=max`) as
   BuildKit attestations;
6. signs the image digest with cosign, keyless: the certificate is issued
   for the workflow's GitHub OIDC identity, and the signature is recorded in
   the public Sigstore transparency log. There is no signing key to keep;
7. once the image is published, creates the GitHub release: highlights from
   the annotated tag message, the closed issues and merged pull requests of
   the milestone named like the tag, GitHub's generated notes grouped by the
   labels in [`.github/release.yml`](../.github/release.yml), and the
   collapsed commit list since the previous tag. A job with read access
   writes the notes; a second job takes them as an artifact and creates the
   release as a draft. If the release exists already, that second job does
   nothing;
8. attaches `scan.sarif` to the draft and lists the findings in the notes
   (see [Releases](releases.md#known-vulnerabilities-sbom-findings-and-vex)); the
   SBOM and the findings were made before the push, in the read-only job
   *Trivy gate, SBOM and findings*, and the pushing job attests the SBOM of
   each platform with `cosign attest`;
9. publishes the draft and closes the milestone, except for pre-releases.
   Releases are immutable, so everything that belongs to a release is in
   place before it is published.

A run that fails after the image was pushed is continued with *Re-run
failed jobs*, which does not repeat the check of step 1.

Verify a release image:

```sh
cosign verify ghcr.io/domainhaven/domainhaven:<version> \
  --certificate-identity-regexp '^https://github.com/domainhaven/domainhaven/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Edge

The job *Publish edge image* of [`ci.yml`](../.github/workflows/ci.yml)
runs only for a push to `main` of `domainhaven/domainhaven` whose changes
include code (`code-changed.sh`, the same paths as the other CI jobs), and
only after every other job of the run has passed: tests, golangci-lint,
JavaScript tests, Biome, the type check, the browser tests, govulncheck, actionlint and zizmor, and the image job with
its smoke test and Trivy gate. Pull requests, forks and runs started by hand
never publish. It

1. reads the `revision` label of the current `edge`. If `edge` already holds
   this commit (a re-run) or a newer commit of `main`, it stops and leaves
   `edge` where it is;
2. otherwise signs in to the registry, builds for `linux/amd64` and
   `linux/arm64` without a build cache and pushes the image by digest,
   without a tag, with the OCI labels `revision` (the commit), `version`
   (`edge`) and `created` (the commit date), SBOM and provenance. The binary
   reports the version `edge`, the commit and the commit date;
3. signs the digest keylessly with cosign (identity
   `ci.yml@refs/heads/main`);
4. points `edge` at the signed digest with `docker buildx imagetools create`
   (one source, no annotations: the index is copied unchanged, which the job
   verifies), so `edge` never points at an unsigned image.

Only the publish job gets `packages: write` and `id-token: write`. Reading
the current `edge` in step 1 needs no sign-in, the package is public. Runs of
CI on `main` share one concurrency group without cancelling, so they finish
in push order and an older push cannot move `edge` after a newer one; the
revision check in step 1 covers a re-run of an old run.

There is no tag per commit. When `edge` moves on, the previous image stays
in the registry and can still be pulled by its digest; the job deletes
nothing.
The job creates no Git tag and no release and never moves `latest`. See
[Releases](releases.md#edge-image).

An edge build does not check for updates. From the commit date in the
binary it works out its own age and reports it from 30 days on (see
[Version and update check](#version-and-update-check)).

### Supply chain

- Every third-party action is pinned by its full commit SHA, with the
  version in a comment. The base images in the `Dockerfile` and the tool
  images that `scripts/check.sh` starts
  ([`scripts/tools.Dockerfile`](../scripts/tools.Dockerfile)) are pinned by
  digest; `check.sh` refuses an image without one.
- Each workflow has the `contents: read` permission by default. Only the
  image job of the release workflow and the publish job of CI get
  `packages: write` (push to GHCR) and `id-token: write` (keyless signing).
  Both sign in to the registry only right before the push, start no scanner
  and build without a build cache. Each runs in a GitHub environment of its
  own: `edge` accepts only `main`, `release` only tags matching `v*`. The
  cosign identity stays the workflow file and ref (the certificate's
  subject alternative name); the environment name is only recorded in the
  certificate's *Deployment Environment* extension.
- Only two jobs may change releases or repository contents, and they are
  kept small: the jobs of the release workflow that create the draft and
  publish it (`contents: write`, and `issues: write` to close the
  milestone). They run no checkout and no tool; what they publish
  reaches them as an artifact from a job with read access only. The weekly
  security workflow only reads and uploads SARIF (`security-events: write`).
- The scanners run in jobs with read access. Trivy gets the image as a file
  (`docker save`, then `trivy image --input`) and never the Docker socket.
  `actions/checkout` does not keep the token.
- Values from the GitHub context reach shell steps only through environment
  variables, not by expansion inside the script.
- [Dependabot](../.github/dependabot.yml) proposes weekly updates for the
  actions, the base images, the tool images and Go modules, each at the
  earliest seven days after its release; security updates come at once.
- zizmor and actionlint check the workflows, CodeQL analyses them, and
  OpenSSF Scorecard rates the repository's practices (see [Checks](checks.md)).

## Milestones

1. **Skeleton** (done). Module, config, JSON store, environment secret backend,
   `serve` with the embedded UI, Basic Auth, CSP and `/healthz`.
2. **INWX** (done). INWX reader, sync with scheduler, rendering JSON to
   Markdown.
3. **Domains without API** (done). Manual entries, RDAP through the IANA
   bootstrap, live lookup when adding a domain.
4. **Container and CI** (done). Dockerfile, compose file, `govulncheck`, SBOM,
   cosign.
5. **Second registrar** (done). IONOS reader for the Domains API,
   with paging and rate-limit back-off.
6. **Third registrar** (done). OVHcloud reader for the OVHcloud API, EU and
   Canada, with request signing and rate-limit back-off.
7. **OpenBao (optional).** OpenBao as an alternative secret backend.
8. **Notifications** (done). Expiry reminders and sync failures through
   ntfy, behind a `Notifier` interface for further channels.

## Ideas

Recorded, not planned into a milestone yet (28 November 2026). The views are
sketched in [ui-design.md](ui-design.md#views).

- **More per-domain details.** Domain pages may later show more details of
  each domain. A time-based value added then, such as a fetch or check time,
  must not force a rewrite of the page on every sync or every day; a relative
  value is worked out in the browser like [days left](#days-left). Recorded
  25 December 2026.
- **More statistics.** Breakdowns by SSL issuer and host, the share of
  domains with DNSSEC, certificate lifespans and response times. They need
  the data from the monitoring idea below first.
- **Timeline.** Registration dates of all domains on a time axis, one lane per
  registrar. Needs the registration date from the registrar APIs or RDAP.
- **SSL and DNS monitoring with security hints.** Checks from the
  instance: a TLS handshake on port 443 (certificate expiry, issuer, TLS
  version) and public DNS lookups (nameservers, MX, SPF, DMARC, DNSSEC, CAA,
  dangling CNAMEs). Findings are shown as hints with what to do.
- **WHOIS over port 43.** For registries without RDAP, such as `.eu`,
  contacts could come from their WHOIS service. Not built; the detail page
  uses RDAP only.
- **Registrar RDAP for thin registries.** For `.com` and `.net` the
  contacts sit with the registrar's RDAP service, linked from the registry's
  answer. Following that link needs a separate allowlist of registrar RDAP
  servers, because URLs from an RDAP answer are not requested today.
- **DNS view.** Show the DNS zones of a registrar account, for
  OVHcloud through `GET /domain/zone` and `GET /domain/zone/*`; the
  recommended OVHcloud key already has these rights.
- **Error details from the sync API in dev.** With `DOMAINHAVEN_ENV=dev`
  the other routes put the reason into a 500 response;
  `POST /api/sync` still answers only `{"status":"error"}`. It could add the
  reason as a `detail` field in dev. Such texts can hold domain names,
  account IDs and whatever a registrar API answers, which may count as
  personal data; secret values never appear, only variable names. Before
  building it, go through the error paths of the adapters and decide
  whether domain names stay in. Recorded 20 December 2026.
- **Audit line of `calendar-reset` in the server log.** Run through
  `docker exec`, `domainhaven calendar-reset` is a process of its own, so
  its audit line `calendar.link_renewed` goes to the output of the command
  and not to the log of the running server. The server already notices the
  new key at once; it could write the audit line itself at that moment, so
  every change shows up in one log. Recorded 20 December 2026.
- **Age hint for builds without a date.** A plain `docker build` sets
  `DATE=unknown`, so such a build has nothing to count from and never
  reports its age. When the build sees the git metadata, the binary could
  fall back to the commit time that Go records (`debug.ReadBuildInfo`,
  `vcs.time`). Recorded 20 December 2026.
- **Generated pages in memory.** The pages under `pages/` are read from
  `/data` on every request, although they change only after a sync. The
  server could keep them in memory after each sync and serve them from
  there, so page requests need no file access. To weigh against it: the
  memory limit of the container (128 MiB in `compose.yaml`) and large
  portfolios with many detail pages. Recorded 20 December 2026.
- **A maintained Markdown parser in markdown-pages.js.** The vendored
  markdown-pages.js renders Markdown with Showdown 2.1.0, which has had no
  release since 2022. markdown-pages.js (upstream) could move to a parser
  that is still maintained; DomainHaven would then take over the new
  upstream release and update `web/vendored.txt`. Until then the weekly
  advisory check covers Showdown (see
  [Checks](checks.md#embedded-libraries)). Recorded 20 December 2026.
- **Placeholders only from pages, not from data.** markdown-pages.js
  expands its placeholders, such as the menu and the table of contents,
  anywhere in a page, including in text that comes from data, such as a
  domain note. markdown-pages.js (upstream) could offer a way to keep a
  part of the page out of that; DomainHaven would then use it for data and
  add a case for it to the browser test of the sanitizer chain (see
  [Checks](checks.md#sanitizer-chain)). Recorded 20 December 2026.
- **Clean the domain status when it is fetched.** The IONOS and OVHcloud
  clients replace control and format characters in texts from the API with
  a space. The INWX adapter and the status field of the IONOS adapter keep
  the domain status as the API sends it; `render.Text` cleans it when the
  pages are rendered. Cleaning it on fetch as well would keep such
  characters out of the JSON in `/data` as well. Recorded
  20 December 2026.
