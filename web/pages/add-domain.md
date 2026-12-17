<h1 class="dh-visually-hidden">Add domain</h1>

<p class="dh-command"><span class="dh-prompt" aria-hidden="true">$</span> <span class="dh-command-text">domainhaven add</span></p>

Add a domain from a registrar without an API, for example Hetzner. DomainHaven stores it in `domains.json` and checks it through RDAP at every sync. Domains of your registrar accounts with an API are added by the sync; you do not need to add them here.

<h2 class="dh-label">// 1. look up</h2>

Checks the name, looks at the domains of each registrar account with an API from its last sync to see whether it manages the domain, and asks RDAP what the registry knows. Nothing is saved. Unicode names such as `münchen.de` are converted to punycode.

:::form
Domain* = ___
[[ Look up ]]
:::

<h2 class="dh-label">// 2. save</h2>

*Account* is where the domain is registered, for example `Hetzner`. *Expires* is only needed where RDAP has no expiry date, for example for `.de` and `.eu`; a date from RDAP takes precedence. *Renewal cost* is the yearly price, for example `12.50`.

:::form
Domain* = ___
Account* = ___
Expires = ___:date
Renewal cost = ___
Currency = {(EUR), USD, GBP, CHF}
Notes = [___]:3
[[ Save domain ]]
:::
