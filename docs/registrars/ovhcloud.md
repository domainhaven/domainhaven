# OVHcloud

DomainHaven reads OVHcloud domains through the **OVHcloud API** (`/1.0`,
section `/domain`). This page records what the official documentation and
the published API schema say, what was checked against a live account, what
the adapter uses, and what is still open.

Checked on 28 November 2026 against:

- API schema of the `/domain` section, as served by the API itself:
  <https://eu.api.ovh.com/1.0/domain.json> (the same file is served under
  `api.eu.ovhcloud.com` and, for Canada, `api.ca.ovhcloud.com`); the
  `/auth` section: <https://eu.api.ovh.com/1.0/auth.json>. Both can be
  browsed in the API console at <https://eu.api.ovh.com/console/>.
- First steps with the API (keys, signing, access rules):
  <https://docs.ovhcloud.com/en/guides/manage-and-operate/api/first-steps.md>
- Delegating API rights (`POST /auth/credential`, access rules):
  <https://docs.ovhcloud.com/en/guides/manage-and-operate/api/api-right-delegation.md>
- Service accounts with OAuth2:
  <https://docs.ovhcloud.com/en/guides/account-and-service-management/account-information/authenticate-api-with-service-account.md>
- The official Go client, for the endpoint list and the exact string that is
  signed: <https://github.com/ovh/go-ovh> (`ovh/ovh.go`)

## Access

- An OVHcloud account creates an application (application key and
  application secret) and a **consumer key** that carries the account's
  authorisation. The page `https://api.eu.ovhcloud.com/createToken/`
  (Canada: `https://api.ca.ovhcloud.com/createToken/`) creates all three at
  once. The documentation names no fee for API access.
- Every authenticated request carries four headers: `X-Ovh-Application`
  (application key), `X-Ovh-Consumer` (consumer key), `X-Ovh-Timestamp`
  (Unix time of the API server) and `X-Ovh-Signature`.
- The signature is
  `"$1$" + SHA1_HEX(AS + "+" + CK + "+" + METHOD + "+" + URL + "+" + BODY + "+" + TIMESTAMP)`
  with the application secret (AS), the consumer key (CK), the full URL
  including the query string, and an empty body for `GET`. The documentation
  gives the formula but no worked example; DomainHaven's tests check the
  implementation against values computed independently with `sha1sum`.
- `GET /auth/time` returns the server time without authentication.
  DomainHaven calls it at the start of every sync and signs with the server
  time, so a container clock that is off does not break the signature.
- A consumer key is bound to **access rules**: pairs of an HTTP method and a
  path, where `*` is a wildcard. The rules a key was created with decide
  which paths it covers. The user chooses the validity period when creating the key; an unlimited
  key is possible. A key can be revoked at any time.
- An OAuth2 alternative exists (service accounts with `client_credentials`
  and IAM policies). DomainHaven does not use it: it needs a `POST` to a
  token endpoint, and the documentation and the Go client name different
  token hosts.

### Access rules: `/domain` and DNS zones

DomainHaven fetches the domains and, later, the DNS zones. Create the
consumer key with exactly these four rules:

| Method | Path | Used for |
|--------|------|----------|
| `GET` | `/domain` | List of domains |
| `GET` | `/domain/*` | Domain details |
| `GET` | `/domain/zone` | DNS zones (reserved for a DNS view) |
| `GET` | `/domain/zone/*` | DNS zone details (reserved for a DNS view) |

The adapter uses the first two today. The zone rules are included so that
a later DNS view does not need a new key; the rules of an existing consumer
key are fixed when it is created.

**Enter the rules by hand.** In the live test the creation page did not take
the rules from the link and offered `GET /*` instead. Replace that line with
`GET /domain`, then add the other three with **+**, so the key covers
exactly the domains and DNS zones.

Keep the keys secret, like a password.

To check the rules of a key, call `GET /auth/currentCredential` with it; the
answer lists `rules`, `status` and `expiration`. To delete a key, use the API
console (<https://eu.api.ovh.com/console/>): `GET /me/api/credential` lists
the consumer keys, `DELETE /me/api/credential/{credentialId}` removes one.

## Endpoints

### Regions

| `endpoint` in `config.json` | Base URL | Domains |
|-----------------------------|----------|---------|
| `eu` (default) | `https://api.eu.ovhcloud.com/1.0` | yes |
| `ca` | `https://api.ca.ovhcloud.com/1.0` | yes |
| – | `https://api.us.ovhcloud.com/1.0` | no: its `/domain` section has DNS zones only |

`eu.api.ovh.com` and `ca.api.ovh.com` serve the same schemas; DomainHaven
uses the hosts of the official Go client.

Re-checked on 29 November 2026: the official Go client
(<https://github.com/ovh/go-ovh>, `ovh/ovh.go`) knows `ovh-eu`, `ovh-ca` and
`ovh-us`, plus `kimsufi-eu`, `kimsufi-ca`, `soyoustart-eu` and
`soyoustart-ca`. The schema at
<https://api.us.ovhcloud.com/1.0/domain.json> still has only `/domain/zone`
paths, so a US account has no domain names to read. Kimsufi and So you Start
are server brands; their APIs serve no `/domain` schema (HTTP 404 for
`/1.0/domain.json`). The two regions `eu` and `ca` therefore cover every
OVHcloud API with domain names.
There is **no sandbox or test system** for the OVHcloud API; none is
mentioned in the documentation or the official clients.

### Paths

The `/domain` section has many paths. DomainHaven calls the three marked
*used*, with `GET`; they are the client's allowlist.

| Method | Path | Content | DomainHaven |
|--------|------|--------|-------------|
| GET | `/auth/time` | Server time, no authentication | used |
| GET | `/domain` | List of domain names | used |
| GET | `/domain/{serviceName}` | Domain details | used |
| GET | `/domain/{serviceName}/serviceInfos` | Subscription: creation, expiration, renew settings | – |
| GET | `/domain/contact`, `/domain/{serviceName}/nameServer`, `/task`, `/option`, `/glueRecord`, `/dsRecord`, `/domain/zone/...` | Related data | – |

### List: `GET /domain`

Returns a plain JSON array of domain names, without paging. Optional
filters: `whoisOwner` (contact ID) and IAM tags.

### Details: `GET /domain/{serviceName}`

Type `domain.DomainService` (`domain.DomainServiceWithIAM`), with among
others:

- `expirationDate` (date-time): "Date when the domain name will expire, if
  not renewed".
- `renewalState`: `automatic_renew`, `manual_renew`,
  `cancellation_requested`, `cancellation_complete` or `unpaid`, and
  `renewalDate`.
- `state`: `ok`, `expired`, `outgoing_transfer`,
  `pending_incoming_transfer`, `pending_create`, `pending_delete`,
  `autorenew_in_progress`, `registry_suspended`, `restorable`, `dispute`
  and others; `suspensionState`: `not_suspended` or `suspended`.
- `transferLockStatus`: `locked`, `locking`, `unlocked`, `unlocking` or
  `unavailable`.
- `contactOwner`, `contactAdmin`, `contactTech`, `contactBilling` and
  `whoisOwner`: contact IDs, described as personal data.
- `nameServers`, `dnssecState`, `offer`, `serviceId`, `lastUpdate`.

### Not used

- `GET /domain/{serviceName}/serviceInfos` (`services.Service`) has
  `creation`, `expiration` and `renew.automatic` / `deleteAtExpiration`.
  `renewalState` in the details already answers the auto-renew question,
  so one request per domain is saved. `creation` is the start of the
  service at OVHcloud, which for a transferred domain is the transfer date,
  not the registration date, so it is not used as `created`.
- **Prices and costs**: the domain details and the subscription have no
  price field. See [Prices](#prices).

## Rate limits and errors

- The documentation names **no rate limit** for the `/1.0` API (limits are
  documented only for Public Cloud services). DomainHaven still treats
  `429` and `503` as "wait and retry".
- No rate-limit headers were seen in live answers.
- Errors are JSON objects with `class` and `message`. Every live answer,
  successful or not, carried an `X-Ovh-QueryId` header that OVHcloud
  support asks for; DomainHaven puts it into the error message. Seen live:

  | Situation | Status | Answer |
  |-----------|--------|--------|
  | Wrong application secret (bad signature) | `400` | `Client::BadRequest`, "Invalid signature" |
  | Timestamp an hour off | `400` | `Client::BadRequest`, "Query out of time" |
  | Unknown application key | `403` | `Client::Forbidden`, "This application key is invalid" |
  | Unknown consumer key | `403` | `Client::Forbidden`, "This credential does not exist" |
  | Consumer key without a rule for the path | `403` | `Client::Forbidden`, "This call has not been granted" |
  | No authentication headers | `401` | `Client::Unauthorized`, "You must login first" |
  | Domain not in the account | `404` | `Client::NotFound`, "This service does not exist" |

## How DomainHaven uses it

One sync makes one time request, one list request and one detail request
per domain. A portfolio of 50 domains needs 52 requests; the shared client
keeps at least 500 ms between two requests of an account, so 1000 domains
take at least 8 minutes. The time limit of the account grows with the number
of domains (see [Time limits](../architecture.md#time-limits)).

| DomainHaven field | OVHcloud field |
|-------------------|----------------|
| `name` | entry of `GET /domain` (lowercase, punycode) |
| `expires` | `expirationDate` |
| `locked` | `transferLockStatus`: `locked` is `true`, `unlocked` is `false`, `locking`, `unlocking` and `unavailable` stay empty |
| `auto_renew` | `renewalState`: `automatic_renew` is `true`; `manual_renew`, `cancellation_requested` and `cancellation_complete` are `false`; `unpaid` stays empty |
| `status` | `state`, plus `suspended` if `suspensionState` is `suspended`, for example `expired, suspended` |
| `created`, `cost` | not read, left empty |

- Fields that are missing, have an unexpected type or cannot be read stay
  empty; nothing is guessed.
- Contacts, `whoisOwner` and name servers are never decoded, stored or
  logged. Responses are never written to the log, not even at log level
  `debug`; the debug log shows only the endpoint (without the domain name),
  status and duration.
- A domain name must be punycode (letters, digits, dashes and dots) before
  it becomes part of a path, so every request stays on the allowlisted
  paths. Entries that are not valid names are skipped with a
  warning.
- A domain whose details answer `404` is kept with its name only and a
  warning in the log. Any other error fails the account's sync, and its
  domains from the last successful sync are kept.
- After `429` or `503` the client waits for `Retry-After` if the server
  sends it, otherwise 10, 20 and 40 seconds, and gives up after three
  retries. A pause of more than 5 minutes, or longer than the time the
  account has left, fails the account at once, and the error names the
  pause (see [Time limits](../architecture.md#time-limits)).
  Every retry is signed with a fresh timestamp.
- The application key, application secret and consumer key must consist of
  letters, digits, `-` and `_`; anything else is refused at start, without
  showing the value.

## Live test

There is no sandbox, so a live test needs a real OVHcloud account and the
key from above:

1. Open `https://api.eu.ovhcloud.com/createToken/`, sign in, give the
   application a name, choose a validity, enter the four rules by hand (see
   [Access rules](#access-rules-domain-and-dns-zones)), and create
   the keys.
2. Set the three values as environment variables (or `_FILE` variants):
   `DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_KEY`,
   `DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_SECRET`,
   `DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY`.
3. Add the account to `config.json`:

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

4. Run `domainhaven sync` with `DOMAINHAVEN_LOG_LEVEL=debug` and compare the
   result with the OVHcloud Control Panel.

## Checked live

On 28 November 2026, against the EU API with an account without domains:

- `GET /auth/time` works without authentication, and the signature as
  described above is accepted.
- `GET /domain` answers `200` with `[]` for an account without domains;
  `GET /domain/zone` likewise.
- The error answers in the table under
  [Rate limits and errors](#rate-limits-and-errors).
- The creation page does not take rules from the link (see above).

## Not verified yet

These points are still open; the first two need an account with at least
one domain at OVHcloud:

- The detail answer of a real domain and the format of `expirationDate`
  (the schema says date-time; a plain date is accepted too).
- Whether `GET /domain` returns IDNs as punycode (assumed) or in Unicode.
  Unicode names are converted to punycode for the details request; whether
  the API accepts that form there is not known.
- Whether `/domain/*` in an access rule matches only one path segment or
  also deeper paths. DomainHaven needs only one segment.
- Whether the API sends `Retry-After` with `429`, and whether it rate-limits
  at all.
- The Canadian API (`api.ca.ovhcloud.com`); only the EU API was tried.

## Prices

Checked on 29 November 2026 against the schemas served by the API:
<https://eu.api.ovh.com/1.0/services.json>,
<https://eu.api.ovh.com/1.0/domain.json> and
<https://eu.api.ovh.com/1.0/order.json>. Parts of these large files were
checked only in summary; the points marked below are not verified.

The OVHcloud API has **no customer renewal price** for a domain. These
`GET` paths come closest:

| Method | Path | Price? |
|--------|------|--------|
| GET | `/domain/{serviceName}`, `/domain/{serviceName}/serviceInfos` | no price field |
| GET | `/services`, `/services/{serviceId}` | no renewal price found (fields of `services.expanded.Service` not verified) |
| GET | `/services/{serviceId}/renewPeriodCapacities` | allowed renewal periods only |
| GET | `/services/{serviceId}/billing/engagement/available` | prices of commitment offers, not of the renewal |
| GET | `/order/catalog/formatted/domain?ovhSubsidiary=…&priceType=renewal` | **public list price per TLD**, no authentication, not customer-specific |

The public catalogue could be added later as a list price (source
`unknown`, not the customer's price). It would need the OVHcloud subsidiary
(for example `DE` or `FR`) as a new account setting, and it is a third host
for the client. Not verified: the field names of
`order.catalog.formatted.domain.ExtensionList`, whether catalogue prices
include VAT, and the valid `ovhSubsidiary` values.
