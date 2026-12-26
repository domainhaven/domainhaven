# UI design

This document records the visual direction of the DomainHaven user interface
and the rules behind it. It was decided on 28 November 2026. Parts of it
describe views that do not exist yet; they are marked as planned.

## Direction: "Shell" in brand colours

The UI looks and feels like a good developer tool, in the DomainHaven brand
colours:

- Domain names, dates, record values and status codes are set in
  JetBrains Mono; sentences are set in Inter.
- Each page opens with a command-style line, for example
  `$ domainhaven status`, followed by a one-sentence summary.
- Sections are introduced by comment-style labels such as `// needs a look`
  and `// expiry`.
- Data is shown in rows, lists and tables. There is no grid of cards or tiles.
- The keyboard works throughout: `/` focuses the filter, `j` and `k` move
  between rows, `Enter` opens the details, `Esc` goes back. A footer bar lists
  the keys of the current page. (Built: `/` on the Domains and by-expiry
  pages. Planned: the other keys come with the detail view; until then the
  footer bar shows a one-line summary of what DomainHaven does.) On the
  right, the footer bar shows the running version and commit, only when
  sign-in is on (or with `DOMAINHAVEN_ENV=dev`). Update and security
  notices follow the same rule (see [Notices](#notices)).

## Emphasis rule

Colour and weight go to what needs action, never to what is fine.

- "3 domains need a look." is set in the alarm colour. "9 are fine." is set in
  normal text, without a marker or highlight.
- Expired and due-soon domains, failed syncs and security findings get a
  coloured left edge, a status glyph and a coloured number.
- Domains, hosts and records without findings stay in normal or secondary text,
  without a glyph, and their sections start collapsed.
- Summary numbers and charts follow the same rule: only the "needs a look"
  figure is coloured.

## Colours

The palette is the brand palette from `brand/tokens/`, plus one alarm red.
Contrast ratios are WCAG 2.x.

| Role | Colour | Hex | Contrast |
| --- | --- | --- | --- |
| Top bar and footer bar | Deep Sea | `#0B2A3C` | – |
| Page background | Sand | `#F6F4EF` | – |
| Table and row background | White | `#FFFFFF` | – |
| Text | Deep Sea | `#0B2A3C` | 14.89:1 on white |
| Secondary text | Fog | `#5B6B75` | 5.52:1 on white |
| Section labels, links, bars in charts | Deep Lagoon | `#0B6E77` | 5.98:1 on white |
| Expiry after 90 days in the dashboard (fill only) | Light Lagoon | `#4FB8C1` | – |
| Text and keys in the top bar | Sand, Light Fog, Light Lagoon | `#F6F4EF`, `#9FB0BA`, `#4FB8C1` | 6.35:1 or more on Deep Sea |
| Due soon (fill under Deep Sea text, left edge) | Beacon | `#E8A33D` | 6.90:1 with Deep Sea text |
| Expired, failed, alarm (text and left edge) | Alarm red | `#B42318` | 6.57:1 on white |
| Focus ring on the top bar and footer bar | Light Lagoon | `#4FB8C1` | 6.35:1 on Deep Sea, 7.31:1 on the dark-mode bar |
| Focus ring elsewhere | Lagoon (dark mode: Light Lagoon) | `#0E7C86` | 4.95:1 on white |

Beacon is never used as text on a light background, only as a fill, a line or
on Deep Sea (brand rule). Status is never shown by colour alone: every status
also has a glyph (`✕` expired or failed, `▲` due soon, `i` tip) and a word.

Dark mode swaps the roles as defined in `brand/tokens/tokens.css`: Deep Sea
becomes the page background, Sand the text, and Beacon may then be used as
text. Alarm red on Deep Sea is too dark, so dark mode uses `#FF9B91`
(6.09:1 on Deep Sea 2), derived from it.

## Typography

| Use | Typeface |
| --- | --- |
| Sentences, headings, buttons | Inter |
| Domain names, dates, numbers in tables, records, the command line and section labels | JetBrains Mono |

Both typefaces are self-hosted under the SIL Open Font License. No external
font service is used.

### Sizes and targets

Text uses four sizes from `tokens.css`, and no others: `--dh-text-l`
(20 px) for the page title, `--dh-text-m` (16 px) for body text, controls and
domain names, `--dh-text-s` (14 px) for meta text and tables and
`--dh-text-xs` (12 px) for labels such as `// needs a look`.
`web/tests/typescale.test.mjs` fails on any other size in the stylesheets.
Where twelve month columns get too narrow, month and year run vertically
instead of shrinking.

Every page starts with its command line (`$ domainhaven …`) and below it one
visible `h1`.

Controls and links are at least `--dh-target` high: 24 px, and 44 px with a
coarse pointer (touch). For a checkbox the whole label is the target.

## Top bar

From left to right:

1. The DomainHaven mark (`brand/logo/mark.svg`) at 24 px, with the faint Light
   Lagoon outline used in `wordmark-dark.svg` (stroke `#4FB8C1`, opacity 0.5)
   so that the Deep Sea tile stays visible on the Deep Sea bar. The mark is not
   recoloured or cropped. Clear space around it is at least 6 px.
2. `domainhaven_` in JetBrains Mono, with the underscore cursor in Beacon. This
   is the command-line name, not the wordmark; the wordmark is not used
   alongside it.
3. The navigation: overview, domains, security, stats, timeline, registrars.
   The current page is underlined in Beacon.
4. On the right: the *add domain* link. The time of the last change to the
   data sits on the command line of each page (`updated …`), filled in by
   `updated.js`; when it cannot be loaded, the place stays empty.
5. Only when there are notices: after *add domain*, the counter
   `● 2 notices`, a link to `// needs a look` on the overview. Text in Sand with
   the dot in Beacon; when a notice needs action (expired, due soon, failed
   sync, security), text and dot take `--dh-bar-alarm`. No outline: it is a
   count, not a warning about the instance.
6. With `DOMAINHAVEN_ENV=dev`, the dashed note *DEV – do not run publicly*;
   only with `DOMAINHAVEN_AUTH=none`, the note
   *authentication is off* in a thin outline, text and line in
   `--dh-bar-alarm` (`#FF9B91`, 7.3:1 on Deep Sea). It needs the reader's
   attention, so it follows the emphasis rule and uses the alarm colour.

On narrow screens the navigation moves to a second row below mark and name;
with four items it needs no menu yet. The first row then shows short forms:
*+ add*, the number of notices and *auth off* (*DEV*); screen readers still get
the full words. Below 22rem only the mark stays of mark and name.

## Views

| View | Content | Status |
| --- | --- | --- |
| Overview | One-sentence summary, then `// needs a look`: one row per failed sync and per domain that needs action (expired, due soon, transfer in progress, unlocked, no expiry date), each with a hint, and the notices (see below). Then the domains that are fine as one collapsed line (without those that have a reminder row), the sync state as one line, the dashboard (see below) and `// recent changes`. Each domain appears once | built |
| Domains | List of all domains: name with the top-level domain set apart, registrar account, expiry date, days-left badge, what needs attention (lock off, auto-renew off, unusual status codes), cost per year; search, filters behind one button and sort, as a table or a compact list (see below). Tabs lead to the same domains by expiry and to the domains entered by hand | built |
| Domains: calendar | Above the by-expiry list, `// calendar` with the subscription link for calendar apps (iCal feed, one all-day event per expiry date with reminders), a *Copy link* button, *Open in calendar app* and *Create new link*; before the first link there is only *Create link* | built |
| Domains: export | Export as CSV and JSON | planned |
| Domain detail | Summary (expiry, lock, auto-renew, account, next step), registration dates, status codes with explanations, name servers, prices, one source note per section, `// history` (every recorded change and price, newest first, before → after), notes, contacts from RDAP, links to external check tools (see below), and `// archive` with a plain button to archive or restore the domain; an archived domain says so in a muted note at the top, not in the alarm colour | built |
| Domain detail: monitoring | Status headline, security hints first, then SSL, DNS (A/AAAA, MX, SPF, DMARC, DNSSEC, CAA) and change history | planned |
| Security | All SSL and DNS findings across all domains, sorted by urgency, then a matrix per domain (certificate, TLS version, DNSSEC, SPF, DMARC, CAA) | planned |
| Stats | One-sentence summary, expiries per month for the next 12 months, domains per registrar and per top-level domain, known renewal cost per year, lock and auto-renew shares, registration dates by decade, a collapsed table per domain (registration date, age, expiry, cost) | built |
| Registrars: dashboard widget | At the end of the registrars page (the stats page links to it), `// dashboard widget` with the key for dashboards such as Homepage, *Copy key* and *Create new key*; before the first key there is only *Create key*. The same field and buttons as the calendar link, without *Open* | built |
| Timeline | One lane per registrar with a dot for each registration date, a line for today, markers only for problem deadlines, and a log by year | planned |
| Add domain | Two steps: the look-up asks for the domain; its result and then the save form appear, so the domain is asked for once | built |
| Registrars | Accounts and their sync state; one page per account; `// configured accounts` with each referenced variable marked *set* or *not set* (alarm colour), and a form to add, change and remove accounts (variable names only, never secret values); the add form starts collapsed | built |

On phone width the domain list opens in the compact view (see below) with
two lines per domain; the table view, when chosen, scrolls sideways.

Every other table, such as the key-value tables of the detail and account
pages or the tables on the stats page, also scrolls sideways when it is
wider than the screen. Only then does a small button appear above its right
edge, in the line of the section heading where there is one
(`assets/js/tables.js`); it opens the table enlarged in a dialog over the
page; *Close*, Escape or a click beside it closes the dialog. Large
images get the same button. The domain lists have no such button: the
enlarged copy would lose their search, filters, sort buttons and compact
view.

## Notices

The same events that go to ntfy appear in the UI, with or without ntfy:
expiry soon, sync failed, update available and security notice (see
[Notifications](notifications.md)).

- On the overview, notices share the list `// needs a look` with the
  overview's own rows, so nothing appears twice. A notice about a domain or
  an account (expiry, failed sync) adds a *Dismiss* button to the row that
  is already there; the row itself stays, because the domain still needs a
  look. Every other notice (update, security, an expiry reminder for a
  domain that is not due within 30 days yet) gets a row of its own: the
  title (a link to the domain, the account, the release notes or the
  advisory), the status mark and a *Dismiss* button on one line, the text
  in secondary text below. Rows that need action come first, information
  last. On phone width the date and account of a row take their own line,
  with *Dismiss* on the right below them.
- Emphasis rule: expired, failed syncs and security notices get the alarm
  edge and `✕ needs a look`; due soon gets the Beacon edge and
  `▲ due soon`; an update hint has no coloured edge and a muted
  `i for your information`.
- Below the rows, *Dismiss all* (from two notices on) and one muted line
  that says when a dismissed notice comes back. Errors appear in a polite
  live region below.
- The header counter (see [Top bar](#top-bar)) and the buttons and rows of
  the notices come from `GET /api/notices`, loaded once per page by
  `notices.js`; each generated row carries the start of the id of its
  notice (`data-dh-notice`). Texts come from `render/strings.go` with the
  response. Without JavaScript the list shows the overview's own rows
  without *Dismiss*. When nothing needs a look, the list is hidden: the
  summary sentence already says that all domains are fine. The sentence
  follows the list: `notices.js` counts domains with a reminder row as
  domains that need a look, and "All domains are fine." appears only while
  the list is empty; a failed account or any other row is named instead.
- Without sign-in in `prod`, the server leaves out update and security
  notices altogether (see
  [Who sees which notices](notifications.md#who-sees-which-notices)).

## Dashboard

The overview is the home page, so the dashboard sits on it, below the list
of what needs a look and the lines for the domains that are fine and the
sync state, instead of on a page of its own. It has two sections, all rows
and lines, no tiles:

- `// expiry`: one horizontal bar of all domains with a known expiry date,
  split into expired (alarm red), within 30 days (Beacon), in 31–90 days
  (Deep Lagoon) and after 90 days (Light Lagoon). Below it, one line per
  group with a colour swatch, the glyph and the count as text. Expired and
  within 30 days are links to the *by expiry* list with the matching *Show
  only* filter (`?page=deadlines&status=expired`, `…&status=soon`). The
  expired group appears only when a domain is expired; an empty group keeps
  a colourless swatch and muted text. Domains without a known expiry date
  are not in the bar; a muted note below counts them.
- `// next 12 months`: a timeline from the start of the current month,
  one column per month. Each expiry is a short mark at its date, stacked
  when marks are close; a dark line marks today. Marks take the colour of
  their group. Under the strip, each month shows its count and its name;
  months with a domain due within 30 days carry `▲` on Beacon. A note
  counts the expiries after the twelfth month and links to the stats. A
  link below leads to the full *by expiry* list.

The thresholds are named constants in `render/dashboard.go`
(`ImminentDays` = `SoonDays` = 30, `ComingDays` = 90). Archived domains are
left out. Bar and strip are inline SVG without `style` attributes and are
hidden from screen readers; the counts next to them carry the same
information as text (each month reads "Dec 2026, 2 expiring"). The page
needs no script.

At the end of the overview, `// recent changes` lists up to eight changes of
the last 30 days in the same plain rows as `// history`, each with the domain
name (a link to its detail page while it is in the portfolio), the change and
the date. It is left out when nothing changed, and it shows no prices: the
first sync records a price for every domain.

## Pages beyond the lists

Each page opens with one short sentence; longer explanations sit in a closed
disclosure below it. *Entered by hand* is a row list (domain, account,
expiry, days left, RDAP result) with the other values in a closed *details*
block per row. On phone width the account page shows its domains as rows
(domain, days badge) instead of the table.

## Search, filter and sort

The Domains page and its by-expiry tab have one row of controls above the
table: the search field, a *Filters* button, the status line and the view
buttons. *Filters* opens a panel below the row with the select boxes and
check boxes (a disclosure button with `aria-expanded`). While filters are
set, the button reads *Filters (2)* and the panel is open on load. A
collapsed *About the columns and filters* below the lead explains the
*Attention* column and the source values.

- One search field for domain name (ASCII and Unicode), registrar, account
  and notes. Several words must all match. `/` jumps to it. Typing only
  shows and hides rows; rows are reordered when the sort changes. In lists of
  more than 200 domains the search applies after a typing pause of 150 ms,
  because showing hundreds of rows again takes longer than a keystroke
  should. Rows that become visible again appear in chunks of 100 per
  animation frame, from the top in the shown order; the count is right at
  once, and a new keystroke or filter drops the chunks still waiting.
- Select boxes for registrar, top-level domain, source and whether a renewal
  price is known, each with an "all" entry first. The options come from the
  rows in the table, so there are no empty choices. A registrar option names
  the account; when the account name does not contain the registrar, both
  (*IONOS · ionos-shop*). Sorting by the *Registrar* column uses the same
  text.
- A *Show* box with *current* (default) and *archived*; it
  appears only when a domain is archived. Archived domains are hidden from
  every other view and marked *archived* in muted text next to the name;
  their days left carry no soon or expired mark.
- *Show only* check boxes for the findings: due soon, expired, unlocked,
  auto-renew off. Ticking several shows domains with any of them.
- Column headings that can be sorted are buttons with an arrow (`↕`
  unsorted, `↑` ascending, `↓` descending); the sorted column carries
  `aria-sort`. Empty values always sort last.
- A status line ("4 of 11 domains") is a polite live region. When nothing
  matches, the table is replaced by one sentence and a link-style button
  clears search and filters.
- The state is written to the address with `history.replaceState`
  (`?page=domains&q=…&tld=de&sort=days&order=desc`) and restored on load,
  so a view can be bookmarked. Unknown values are dropped.
- *View* switches between *table* and *compact* (two buttons with
  `aria-pressed`). The choice is written to the address (`view=compact`;
  *table* is left out) and kept per browser in `localStorage`, so both tabs and the
  next visit open in the same view. An address with `view=` wins over the
  stored choice. Without a choice the list opens as a table, and on screens
  up to 40rem wide as the compact list; that default is not written
  anywhere. Clearing the filters keeps the view and the sort.

## Domain list

The rows of the Domains and by-expiry lists, in both views:

- **Name.** The domain in JetBrains Mono, the part before the last dot in
  the text colour, the ending (`.de`, `.example`) in Deep Lagoon at normal
  weight. The two parts are adjacent spans in the same link, so the name
  is copied and read by screen readers as one word. The link leads to the
  detail page as before.
- **Registrar.** The account name, linked to its account page
  (*INWX (demo)*). When the account name does not contain the registrar
  (the adapter's name as on the Registrars page), the registrar comes
  first and the account follows smaller in Fog. A domain entered by hand
  whose account is not configured shows that name, for example *Hetzner*.
- **Expires.** The date; `rdap` next to it in Fog when it came from RDAP.
- **Days left.** A badge in the groups of the dashboard
  (`render/dashboard.go`: `bucketFor`, `ImminentDays`, `ComingDays`), with
  the days always as text (*12 days*, *expired 13 days ago*):
  expired in alarm red with `✕` and a thin outline; within 30 days on
  Beacon with `▲`; 31–90 days and after 90 days in normal text with a small
  swatch in Deep Lagoon or Light Lagoon, the colours of the dashboard bar;
  no expiry date as muted *unknown*. Archived domains get the days as plain
  text without a glyph or swatch. The page itself carries only the expiry
  time; `days.js` fills in the badge when the page is shown, so a page does
  not change from one day to the next (see
  [architecture.md](architecture.md#days-left)).
- **Attention.** Only what differs from the usual and needs a look:
  `✕ unlocked` in alarm red when the transfer lock is off, *auto-renew off*,
  and status codes other than the usual ones (`ok`, `active`, the transfer,
  update and delete locks, the grace periods). Empty when all is well. Every
  value, the usual ones included, is on the detail page.
- **Renewal.** Cost per year, right-aligned.

The two views are both lists of rows; there are no cards or tiles:

- **Table** (default on wider screens): all columns, one line per domain,
  as described above.
- **Compact** (default up to 40rem): one dense line per domain without
  cell borders, the columns aligned under their sort buttons; source
  markers and empty cells are left out. On phone width two lines: the name
  on its own line, wrapping when long; below it on the left what needs
  attention, or the registrar when nothing does, and on the right the
  days-left badge. Expiry date and renewal price are in the table view and
  on the detail page. Rows that need action get the coloured left edge of
  the overview rows (alarm red, Beacon).

How the compact view is built: every heading carries `data-dh-col` with
its column key, `domain-list.js` copies that key onto each cell (and marks
cells that hold only `–` or nothing with `data-dh-empty`), and `app.css` lays out
`table.dh-view-compact` rows on one shared grid (`subgrid`) by those keys. Rows, order
and filters are the same as in the table, so search, filters, sort and the
archive filter work unchanged. Without JavaScript the table stays as it is.

It follows the emphasis rule: the filters sit in a plain panel with
muted labels; nothing is coloured unless it needs action. On phone width the
select boxes sit two per row and the check boxes wrap.

How it is built: the generated Markdown stays a complete table, so the page
works without JavaScript. `render/` adds an empty `data-dh-list` element
with the texts as JSON, a `data-dh-sort` key on sortable headings and an
empty `data-dh-row` element per row with the values to search, filter and
sort by (all escaped like any other value); days left and the states
*expired* and *due soon* are added to it by `days.js` from the expiry time.
`web/assets/js/domain-list.js`
builds the controls from that with DOM APIs only; no inline script or style,
so the Content Security Policy stays as it is. The texts live in
`render/strings.go` (`ListUI`). Search, filter, sort and the address state
are plain functions in `web/assets/js/core-list.js`, tested with `node --test`
(see [architecture.md](architecture.md#ui)).

## Domain detail

Every domain name in the overview, the tables, the stats and the account
pages is a link to `?page=domain-<punycode>`. In tables the link keeps the
text colour and gets a faint underline, which turns into the link colour on
hover, so a column of names stays calm.

The page follows the other pages: the command line
(`$ domainhaven domain portfolio.example`), then the Unicode name large in
JetBrains Mono with the Punycode form next to it in Fog. Then comes the
summary: one plain row with expiry and days left, lock, auto-renew and
account. When the domain needs a look, the row gets the coloured left edge of
the overview rows and ends with *Next step:* and the same hint. A transfer in
progress counts as needing a look. Then follow sections with comment labels,
each folded to one line (`details`/`summary`) with the label and a short note
of what it holds, so that a domain with little data fits on one screen. A
section is open only when it needs action: the status codes during a transfer,
and `// archive` for an archived domain. Sections:

- `// registration`, `// status codes`, `// name servers`, `// prices`,
  `// history`, `// notes` (manual domains only),
  `// contacts (RDAP)` and `// check with external tools`.
- Registration and prices are two-column tables: item and value. One note
  under each section names its source; only values from elsewhere carry a
  muted *rdap* or *by hand* mark. Only days left keeps its marks for due
  soon and expired.
- Empty rows and sections are left out and named in one muted line
  (*No data for: …*). Sections without entries, such as an empty history,
  become one muted line without a label.
- Sentences are at most about 70 characters wide.
- Status codes are listed one per row with a one-sentence explanation in
  plain English.
- Contacts are a two-column table, one row per role. Published fields are
  listed one per line with a muted label; *redacted* and *not published*
  are muted text, because a redacted contact is the normal case, not a
  finding. A sentence below explains registries without contact data.
- The external check tools are a plain list of links, each with a short
  note on what the service checks.
- `// history` is a list of plain white rows, newest first: one sentence per
  change with the old and new value in JetBrains Mono ("Lock `unlocked` →
  `locked`"), and on the right in Fog the date and, where it matters, the
  account. A muted note above says since when DomainHaven keeps track. A
  change is information, not a finding, so the rows get no colour, edge or
  glyph, even when a lock was turned off; the overview's `// needs a
  look` already marks that.

The detail tables are HTML tables with the class `dh-detail-table`, because
Markdown tables cannot carry a class. On phone width they become stacked
rows: the label on top in Fog, the value below it. Columns whose name adds
nothing (value, meaning, contact) carry no prefix.

## Charts

Charts use a single colour (Deep Lagoon) for amounts. Only status uses other
colours: Beacon for the due-soon part of a month, alarm red for expired
domains and unlocked domains. Auto-renew off is shown in Fog, not as a
finding. The expiry bar on the dashboard adds Light Lagoon for domains that
expire after 90 days, so that the calm groups differ from each other
without a warning colour. Charts are HTML lists with inline SVG bars: sizes are SVG
attributes in a `viewBox`, colours are classes from `app.css`, so they need
no `style` attribute and no script, and follow dark mode. Labels and values
are HTML text next to the bar, so they keep their size on phone width; there
the label and value share a line and the bar sits below. Every figure is
shown as text, and the month chart has a table with the same numbers under
*Show as table*.

## Accessibility

The target is WCAG 2.2 AA. Every page has `lang="en-GB"`, a title ending in
`| DomainHaven`, the landmarks banner, main menu, main and footer, a skip
link as the first tab stop, one `h1` and no skipped heading levels. Every
control has a name; icon buttons carry `aria-label`. The focus ring is a
3px outline (it survives forced colours), never hidden behind the top bar.
Pages reflow at 320 px and at 200 % zoom without sideways scrolling; wide
tables scroll inside their own frame, which then takes keyboard focus, and
can be enlarged in a dialog
(Escape closes it, focus goes back to its button). Results, counts and
errors are announced through `role="status"` regions that exist before
their first text; confirmations use the browser's own dialog. Archiving and
restoring reload the page: the script keeps the result in `sessionStorage`,
writes it into a status line after the reload and moves focus there (the line
of the domain's `// archive` section, or one at the top of the page after
*Archive N domains*). Charts are
hidden from screen readers and come with a table. Row and command-line
metadata start with a hidden comma, so screen readers keep it apart from
the text before it (Chromium drops the space between flex items).

axe-core checks every page and the states the browser tests open (filters,
compact view, no match, dialogs, notices, form errors, results) in three
browsers against WCAG 2.2 AA; a violation fails the run, and no rule is
turned off. `e2e/accessibility.spec.mjs` checks the parts that are cheap to check on
every page in three browsers. A screen reader pass with NVDA or VoiceOver
is not automated; an NVDA pass (2026-12-26, Edge) is recorded in issue
#142.

## Tone of the UI copy

- British English (en-GB). All strings are kept in one place so that a
  translation can be added later.
- Short and dry, with numbers instead of adjectives: "3 domains need a look.",
  "Certificate expires in 9 days.", "Synced 4 min ago".
- Hints say what is wrong and what to do, and where: "Turn on auto-renew at
  INWX or renew by hand."
- No exclamation marks, no urgency tricks.

## Alternatives considered

Three directions were compared on 28 November 2026: a calm version of the
brand ("Leuchtfeuer"), a developer-tool style ("Shell") and a loud pop style
with coloured bands and stickers. The decision was the Shell layout in the
brand colours. A version of the top bar with the bare mark drawn without its
tile looked calmer but was rejected because the brand guidelines do not allow
the mark to be altered.
