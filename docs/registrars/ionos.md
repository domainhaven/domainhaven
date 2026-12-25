# IONOS

DomainHaven reads IONOS domains through the **Domains API** of the IONOS
Developer Portal. This page records what the official documentation says,
what the adapter uses, and what has not been verified against a live
account yet.

Checked on 28 November 2026 against:

- Domains API reference, OpenAPI 3.0.2, version 1.0.0:
  <https://developer.hosting.ionos.com/docs/domains> (specification file
  `assets/kms-swagger-specs/domains.yaml` on the same host)
- Getting started (sign-up, API keys, rate limits):
  <https://developer.hosting.ionos.com/docs/getstarted>

## Access

- API access has to be enabled once for the IONOS account (sign-up link on
  the getting-started page; IONOS terms apply). The page names no fee.
- An API key is created in the API Keys portal. It consists of a public
  prefix and a secret, shown only once.
- Every request carries the header `X-API-Key: <prefix>.<secret>`.
- The documentation describes no scopes. Keep the key secret, like a
  password.
- Base URL: `https://api.hosting.ionos.com/domains`. There is no test
  system.

## Countries and markets

IONOS runs a developer portal per market. Checked on 29 November 2026 for
`developer.hosting.ionos.com`, `.de`, `.co.uk`, `.fr`, `.es`, `.it`, `.mx`
and `.ca`:

- Every portal serves the same Domains and DNS specifications with the same
  single server: `https://api.hosting.ionos.com/domains` (and
  `https://api.hosting.ionos.com/dns`). There is no market-specific API host
  such as `api.hosting.ionos.de`.
- The **API Keys portal** (`/keys`) differs: each portal signs in through the
  login of its own market (`login.ionos.de`, `login.ionos.co.uk`, ...), and
  the sign-up link and terms point to that market's shop
  (`mein.ionos.de/shop/product/ionos-api` for Germany,
  `my.ionos.com/shop/product/ionos-api` for `ionos.com`). The OAuth URL of
  the sign-in carries a `market` parameter that is not documented.
- The specification names no market or country parameter for requests.

So DomainHaven needs **no market selector** for IONOS: every key is used
against `api.hosting.ionos.com`. Create the key in the developer portal of
the country where the IONOS contract is, so that the sign-in accepts the
account.

Not verified: whether keys from every market work against the same host. A
live test on 28 November 2026 with one account worked; keys from
other markets have not been tried.

## Endpoints

The Domains API has these paths. DomainHaven calls the two marked *used*;
they are the client's allowlist.

| Method | Path | Content | DomainHaven |
|--------|------|--------|-------------|
| GET | `/v1/domainitems` | List domains | used |
| GET | `/v1/domainitems/{domainId}` | Domain details | used |
| GET | `/v1/domainitems/domains` | Slim list | – |
| GET | `/v1/domainitems/{domainId}/contacts`, `/registrycontacts`, `/nameservers`, `/statuses`, `/dnssec`, `/ownership` | Read related data | – |
| GET | `/v1/domainitems/tlds`, `/v1/tlds/{tld}`, `/v1/domainitems/transfers`, `/v1/requests/{requestId}` | Read | – |

### List: `GET /v1/domainitems`

- Pagination with `offset` (default 0) and `limit` (default 100). The
  documentation gives no maximum for `limit`; DomainHaven uses 100.
- The answer is `{"count": <total>, "domains": [...]}`. Each entry has
  `id`, `name`, `tld`, `pendingProvisioning` and, for IDNs, `encodedName`
  (punycode).
- Optional filters (`tld`, `label`, `name`, ...), `sortBy`
  (`DOMAIN_NAME`, `PROVISIONING_START_DATE`), `direction`, and
  `includeDomainStatus`.

### Details: `GET /v1/domainitems/{domainId}`

The large representation has `expirationDate` (date-time), `autoRenew`,
`transferLock`, `domainLock`, `privacyEnabled`, `dnsSecEnabled`,
`cancelOnExpire`, `cancellationDate`, `domainType` and, with
`includeDomainStatus=true`, a `status` object:

- `provisioningStatus.type`: `REGISTRATION_IN_PROGRESS`, `ACTIVE` or
  `EXPIRING`, with `setToExpireOn` and `setToRenewOn` for `ACTIVE`.
- `processStatus.type`: `UPDATE_IN_PROGRESS`, `TRANSFER_OUT_IN_PROGRESS`,
  `TRANSFER_IN_IN_PROGRESS`, `DELETE_IN_PROGRESS` or `UPDATE_FAILED`.
- `complianceStatus`: e-mail verification and Nominet processes; contains
  the registrant's e-mail address.

### Not available

- **Prices and costs**: the specification has no price, cost or currency
  field anywhere. Re-checked on 29 November 2026: the words `price`, `cost`,
  `currency`, `amount` and `fee` do not occur in `domains.yaml`; `billing`
  occurs once, in the description of `cancellationDate`. The developer
  portal lists no billing or contract API that DomainHaven could read
  prices from (not verified completely: the portal pages are rendered in the
  browser). IONOS domains therefore have no price in DomainHaven.
- **Registration date**: no creation or registration date in any
  representation. DomainHaven fills it from RDAP where the registry offers
  RDAP (not for `.de` and `.eu`); see
  [Filling registrar gaps from RDAP](../architecture.md#filling-registrar-gaps-from-rdap).

## Rate limits and errors

- 1200 requests per hour per API key, reset every hour. Every request with
  `X-API-Key` counts. Over the limit the API answers `429 Too Many Requests`
  with `{"message":"API rate limit exceeded"}`.
- A `Retry-After` header is not documented.
- Other errors are a JSON array of `{code, message, fields, parameters}`,
  for example `[{"code": "UNAUTHORIZED", "message": "..."}]` with `401`,
  `NOT_FOUND` with `404`, `INTERNAL_SERVER_ERROR` with `500`.

## How DomainHaven uses it

One sync makes one list request per 100 domains plus one detail request per
domain, because only the details have the expiry date, transfer lock and
auto-renew. A portfolio of 50 domains needs 51 requests, well below the
hourly limit; with the default `sync_interval` of `6h` the limit only matters
for portfolios of more than about 1000 domains. Requests are at least 500 ms
apart, so 1000 domains take at least 8 minutes; the time limit of the account
grows with the number of domains (see
[Time limits](../architecture.md#time-limits)).

| DomainHaven field | IONOS field |
|-------------------|-------------|
| `name` | `encodedName`, otherwise `name` (lowercase, punycode) |
| `expires` | `expirationDate`; if missing, `status.provisioningStatus.setToExpireOn` |
| `locked` | `transferLock` |
| `auto_renew` | `autoRenew`; `false` if `cancelOnExpire` is `true` |
| `status` | `provisioningStatus.type`, plus `processStatus.type` if set, for example `ACTIVE, TRANSFER_OUT_IN_PROGRESS` |
| `created`, `cost` | not available, left empty |

- Fields that are missing or cannot be read stay empty; nothing is guessed.
  Booleans are accepted as `true`/`false` or as the strings `"true"`/`"false"`
  (the specification's own examples use both).
- Contacts and compliance data are never decoded, stored or
  logged. Responses are never written to the log, not even at log level
  `debug`; the debug log shows only the endpoint, status and duration.
- A domain whose details answer `404` (deleted or still being registered)
  is kept with its name only and a warning in the log. Any other error
  fails the account's sync, and its domains from the last successful sync
  are kept.
- After `429` or `503` the client waits for `Retry-After` if the server
  sends it, otherwise 10, 20 and 40 seconds, and gives up after three
  retries. A pause of more than 5 minutes, or longer than the time the
  account has left, fails the account at once, and the error names the
  pause (see [Time limits](../architecture.md#time-limits)).
  The sync is tried again at the next interval.
- The domain ID must be a UUID before it becomes part of a path, so an ID
  can never reach another endpoint.

## Not verified yet

Everything above comes from the documentation. Without a live IONOS
account, these points are open:

- The description says every endpoint "uses the `X-Tenant-Id` header", but
  the specification defines no such parameter and does not say what its
  value is. DomainHaven does not send it, and the live test on 28 November
  2026 worked without it. If requests for another market fail with `400`
  or `401`, this is the first thing to check.
- Whether domain IDs are always UUIDs (all examples are). Entries with
  another ID format are kept with their name only and logged.
- Whether the API sends `Retry-After` with `429`.
- Whether `expirationDate` is the registry expiry date or the contract
  date; `setToRenewOn` and `cancellationDate` are not used yet.
- The real field types; the specification's examples are not always
  consistent (for example a `.de` domain with `"tld": "com"`).
