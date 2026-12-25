# INWX

DomainHaven reads INWX domains through the **DomRobot API** (JSON-RPC).
This page records which endpoints the official documentation names and
whether they differ between the INWX websites. The methods and the field
mapping are described in [architecture.md](../architecture.md#inwx-adapter).

Checked on 29 November 2026 against the INWX API documentation:

- <https://account.inwx.de/en/help/apidoc> (`www.inwx.de/en/help/apidoc`
  redirects there), the same document under
  <https://account.inwx.com/en/help/apidoc>
- Chapter 1.1, XML format:
  <https://account.inwx.de/en/help/apidoc/f/ch01.html>
- Chapter 1.2, JSON format:
  <https://account.inwx.de/en/help/apidoc/f/ch01s02.html>

## Endpoints

The documentation names exactly two hosts, each with a JSON-RPC and an
XML-RPC path:

| `endpoint` in `config.json` | System | JSON-RPC (used) | XML-RPC (not used) |
|-----------------------------|--------|-----------------|--------------------|
| `production` (default) | Production | `https://api.domrobot.com/jsonrpc/` | `https://api.domrobot.com/xmlrpc/` |
| `ote` | Test system (OTE) | `https://api.ote.domrobot.com/jsonrpc/` | `https://api.ote.domrobot.com/xmlrpc/` |

OTE accounts are separate from production accounts: a production login does
not work against OTE and the other way round.

## Countries and websites

INWX runs the websites `inwx.de`, `inwx.com`, `inwx.at`, `inwx.ch` and
`inwx.es`. They differ in language and in the currency shown in the shop
(for example euro on `inwx.de`, US dollar on `inwx.com`).

- The API documentation names **no country-, site- or reseller-specific
  hosts**. Every site links to the same document with the same two hosts.
- The documentation lists no per-country differences in methods or fields.

So DomainHaven needs **no country selector** for INWX: every account uses
`production` (or `ote` for tests), whichever website it was opened on.

## Not verified

- The documentation does not say whether the websites share one account
  system. A live test on 28 November 2026 worked against
  `api.domrobot.com`; accounts opened on different INWX websites have not
  been compared.

## Troubleshooting

What the error on the account page and in the log means:

| Error | Meaning | What to do |
|-------|---------|------------|
| `code 2200: Authentication error (Error_2faSetupRequired)` | INWX requires two-factor authentication for this user, and it is not set up yet. User and password are fine; INWX accepts the login but no further request. | Set up two-factor authentication for the user in the INWX account settings, then put its Base32 seed into the account's `totp_secret`, for example `DOMAINHAVEN_INWX_MAIN_TOTP_SECRET`, and restart DomainHaven. Keep the seed secret, like a password. |
| `account.unlock: code 2200` | DomainHaven sends a code from the configured `totp_secret`, and INWX rejects it. | The seed no longer matches the one registered at INWX, for example after two-factor authentication was set up again: put in the current seed. Rarely, the clock of the host is off by more than 30 seconds. |
| `account.login: code 2200` (`Invalid credentials`) | User name or password is wrong, or the account belongs to the other system (production or OTE). | Check `user` and `password` and the account's `endpoint`. |
| `account requires two-factor authentication` | The user has two-factor authentication, and no `totp_secret` is configured. | Add the seed as `totp_secret`, or use a separate API user. |

## Prices

Checked on 29 November 2026 against chapter 2.9 (object `domain`) of the
API documentation: <https://account.inwx.de/en/help/apidoc/f/ch02s09.html>.

`domain.list` and `domain.info` return **no price fields** (their `period`
is the registration period, not a price). These methods return prices:

| Method | Returns | DomainHaven |
|--------|---------|-------------|
| `domain.getPrices` | per TLD: `currency`, `createPrice`, `renewalPrice`, `transferPrice`, `updatePrice`, `tradePrice`, `trusteePrice`, the periods, `vat`, promotions | used |
| `domain.getalldomainprices` | per domain: `currency`, `regPrice`, `renewalPrice`, `transferPrice`, … and the same with `WithVat` | – |
| `domain.getdomainprice` | one price type for one domain | – |
| `domain.getPromos` | promotional prices (`netPrice`) | – |
| `domain.priceChanges` | past and future price changes per TLD, with `affectsCustomer` | – (could feed future price warnings) |
| `domain.check` | availability with a registration or transfer `price`, without currency | – |

DomainHaven calls `domain.getPrices` once per sync, in the session it opens
for `domain.list`, with the parameter `tld` set to every suffix of the
account's domains and `vat` set from `prices_with_vat` (default `true`,
"Prices with vat"); `vatCC` is left at its default. It maps `renewalPrice` to the
kind `renewal`, `createPrice` to `registration` and `transferPrice` to
`transfer`. Numbers are read as decimal strings, never as floating-point
values.

The method is on the client's allowlist next to the session and list
methods.

### Checked live

On 29 November 2026, with one production account (52 domains):
every domain got a renewal, registration and transfer price in EUR. With
`vat: true` the amounts are gross and unrounded, for example `4.6529` for a
`.de` renewal (`3.91` net plus 19 % VAT) and `18.445` for a `.com`
(`15.50` net).

### Not verified

- Whether `domain.getPrices` returns the account's own prices (for example
  with a reseller discount) or the public list prices; the documentation
  does not say. A live check compares them with the price list in the
  customer area.
- Whether an account with a VAT ID (for example reverse charge within the
  EU) gets net prices even with `vat: true`.
- The unit of `renewalPeriod` (assumed: years); a TLD with a period of more
  than one year would show the price per period, not per year.
- How `tld` is spelled for IDN top-level domains (punycode is sent).
