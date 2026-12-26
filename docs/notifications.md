# Notifications

DomainHaven tells you when something needs your attention: a domain is about
to expire, a registrar sync failed, a new version is out, or a security
notice covers the version that runs. It does this in two places:

- **In the UI**, as notices on the overview with a counter in the header.
  They are always on and need no setup.
- **Through [ntfy](https://ntfy.sh)**, as push notifications on your phone
  or desktop. They are off until you set a topic.

Both report the same events. This guide covers both: how to set up ntfy,
what each event says, which notices the UI shows to whom, and what to check
when nothing arrives.

## Contents

- [Events](#events)
- [Notices in the UI](#notices-in-the-ui)
- [Set up ntfy](#set-up-ntfy)
  - [1. Choose a server](#1-choose-a-server)
  - [2. Choose a topic](#2-choose-a-topic)
  - [3. Protect the topic with an access token](#3-protect-the-topic-with-an-access-token)
  - [4. Configure DomainHaven](#4-configure-domainhaven)
  - [5. Send a test message](#5-send-a-test-message)
  - [6. Subscribe](#6-subscribe)
- [Settings](#settings)
- [HTTPS in prod, HTTP in dev](#https-in-prod-http-in-dev)
- [Troubleshooting](#troubleshooting)

## Events

| Event | When | ntfy | UI notice |
| --- | --- | --- | --- |
| **Expiry soon** | A domain's expiry date reaches one of the days in `DOMAINHAVEN_NOTIFY_DAYS` (default 30, 14, 7 and 1 days before), and once more after it has expired | "portfolio.example expires in 14 days", high priority from 7 days on | Same title, `▲ due soon`; after expiry `✕ needs a look` |
| **Sync failed** | A registrar account fails to sync | "Sync failed: INWX", high priority; "Sync working again: INWX" once it recovers | Same title, `✕ needs a look`, linked to the account page; it goes away when the sync works again |
| **Update available** | A newer release is out (release images only, daily check) | "DomainHaven 0.2.0 is available", low priority, linked to the release notes | Same title, `i for your information` |
| **Security notice** | An advisory, or a `HIGH` or `CRITICAL` vulnerability, covers the running version (release images only, daily check) | "Security notice for DomainHaven 0.1.0", high priority, all findings in one message | One notice per finding, `✕ needs a look`, linked to the details |
| **Old build** | An edge image, which has no version number, is more than 30 days old (counted from the date of its commit, which the program carries; no network is used). A build from source reports it only if it was built with a date | Not sent | "This edge build of DomainHaven is 45 days old", `▲ due soon`, linked to the releases; also one line at `WARN` in the log |

Archived domains and domains without a known expiry date have no expiry
events. `DOMAINHAVEN_NOTIFY_DAYS=none` switches expiry events off in both
places. A sync failure names the account, the registrar and the time; the
error itself stays on the account page, so no credential and no registrar
response leave DomainHaven. Update events need `DOMAINHAVEN_UPDATE_CHECK`
`version` or `all`, security events `security` or `all`; the default `off`
shows neither. Edge images and builds from source have no
update check, so they show neither update nor security events; they report
their own age instead (see [Releases](releases.md)).

## Notices in the UI

The overview shows notices in its list `// needs a look`, below the summary
sentence. A notice about a domain or a registrar account adds **Dismiss** to
the row that is already there, so nothing appears twice; other notices get
a row of their own: what needs action first, with a coloured edge, a glyph
and a word, and update hints last in plain text. The header shows a short counter, for
example `● 2 notices`, on every page; it turns to the alarm colour when a
notice needs action, and leads to the overview.

**Dismiss** hides a notice; **Dismiss all** hides every notice shown. A
dismissed notice comes back only when something new happens:

- an expiry notice at the next reminder day, for example at 7 days after
  you dismissed the one at 14 days, and once more when the domain expires;
- a sync notice when the account fails again after a successful sync;
- an update notice for the next version;
- a security notice for a new advisory or vulnerability;
- the notice about an old build after another 30 days;
- the notice about an open ntfy topic not at all. The log warns again at
  every start for as long as the topic is open.

Which notices are dismissed is kept in `notices.json` in the data directory.
Delete the file to see every notice again. The notices themselves are worked
out from the current data and the latest update check whenever the UI asks
for them, so they are always current and need no extra storage.

### Who sees which notices

Update and security notices, the notice about an old build and the notice
about an open ntfy topic tell a reader which version runs or where the
instance is weak. DomainHaven therefore shows them
only to those who may know that. The server decides this, in one place, for
every request; a notice that is not allowed never leaves the server, neither
in the generated pages nor in the JSON of `/api/notices`.

| Sign-in | `DOMAINHAVEN_ENV` | Expiry soon, sync failed | Update available, security notice, old build, open ntfy topic, version |
| --- | --- | --- | --- |
| On (`DOMAINHAVEN_AUTH=basic`, the default) | `prod` or `dev` | Shown | Shown |
| Off (`DOMAINHAVEN_AUTH=none`) | `prod` (default) | Shown | Not shown anywhere |
| Off (`DOMAINHAVEN_AUTH=none`) | `dev` | Shown | Shown |

ntfy is not affected by this table: it reports every event to the topic you
chose. With sign-in off in `prod`, ntfy is the only place where update and
security notices appear. The notice about an old build is never sent to
ntfy; with sign-in off in `prod` it appears in the log only.

## Set up ntfy

### 1. Choose a server

- **ntfy.sh**, the public server run by the ntfy project. Nothing to install;
  free use has a daily message limit that DomainHaven stays well below. Anyone
  who knows a topic name can read and post to it. Reserving a topic for your
  account needs a paid plan.
- **Your own ntfy server**, for example in the same Docker host as
  DomainHaven. You decide who may read and post. Follow the
  [ntfy installation guide](https://docs.ntfy.sh/install/) and put the
  server behind TLS, as you would for DomainHaven itself. For the iOS app,
  also set `upstream-base-url: "https://ntfy.sh"` in its `server.yml`;
  without it, messages can arrive hours late (see
  [iOS instant notifications](https://docs.ntfy.sh/config/#ios-instant-notifications)).

### 2. Choose a topic

The topic is the channel DomainHaven posts to and your devices subscribe to:
1 to 64 letters, digits, `-` or `_`. On a server without access control the
topic name is the only secret, so make it long and random rather than
`domainhaven` or `domains`. For example:

```sh
echo "domainhaven-$(openssl rand -hex 16)"
# domainhaven-<32 random hex characters>
```

Keep the topic name secret, like a password. DomainHaven keeps it out of
the log.

#### What protects a topic

- **Your own ntfy server:** access rules. Deny access by default
  (`auth-default-access: "deny-all"`), add a user for DomainHaven with write
  access to the topic and a user for your devices with read access, and give
  each a token (step 3).
- **ntfy.sh:** a reserved topic, which only your account may read and post to
  (paid plan).
- **Without either:** only the name. A long random topic is hard to guess, but
  anyone who learns it can read and post.

An access token protects nothing by itself: it only tells the server who is
asking. The access rules or the reservation do the protecting.

#### The warning about an open topic

At start, DomainHaven asks the configured server once whether the topic can
be read without signing in (ntfy's access check, `GET /<topic>/auth`, sent
without the token). The start does not wait for the answer, and the check
gives up after 10 seconds.

| Answer | What DomainHaven does |
| --- | --- |
| Open, on your own server | Warns in the log and shows the notice **Your ntfy topic is open** |
| Open, on ntfy.sh, topic shorter than 16 characters | The same |
| Open, on ntfy.sh, topic of 16 characters or more | Nothing: a long random name is the usual protection there |
| Protected | Nothing, whatever the length of the topic |
| No answer or an unexpected one | Writes an `INFO` line. For a topic shorter than 16 characters on ntfy.sh it also warns that the topic is short |

```text
level=WARN msg="the ntfy topic can be read without signing in: anyone who can reach the server and knows the topic name can read these notifications, and publish to it unless the server forbids that" server=https://ntfy.example.com fix="..."
```

The warning names neither the topic nor its length. The check covers reading
only: a topic that everyone may post to but not read counts as protected. The
notice follows the rules in
[Who sees which notices](#who-sees-which-notices). Restart DomainHaven after
you change the access rules, so that it asks again.

### 3. Protect the topic with an access token

A token lets only DomainHaven post to the topic. It is optional on a server
that is yours alone, and strongly recommended on ntfy.sh and on any server
that others use.

**Self-hosted ntfy.** With access control on (`auth-file` set and
`auth-default-access: deny-all` in `server.yml`), create a user for
DomainHaven, allow it to write to the topic and create a token. Run the
commands where the ntfy server runs, for a container for example with
`docker exec -it ntfy ntfy user add domainhaven`; `user add` asks for a
password:

```sh
ntfy user add domainhaven
ntfy access domainhaven domainhaven-<your topic> write
ntfy token add domainhaven
```

Give your own user read access to the same topic for your devices. If you
have no ntfy user yet, create it first; `ntfy access` fails for a user that
does not exist:

```sh
ntfy user add <you>
ntfy access <you> domainhaven-<your topic> read
```

**ntfy.sh.** A token protects a topic only if the topic is reserved for your
account, which needs a paid plan: sign in to the ntfy web app, reserve the
topic in the account settings and create an access token there. With a free
account, leave the token out and rely on a long random topic name (step 2).

Tokens start with `tk_`. Keep the token secret, like a password. Pass it as
`DOMAINHAVEN_NTFY_TOKEN`, or better as a file with
`DOMAINHAVEN_NTFY_TOKEN_FILE` (for example a Docker secret). It is read from
the environment only, never from `config.json`, and never logged.

### 4. Configure DomainHaven

With `docker run` (leave out `DOMAINHAVEN_NTFY_URL` for ntfy.sh; the token
file holds the `tk_...` token on one line):

```sh
docker run ... \
  -v "$PWD/secrets/ntfy_token:/run/secrets/ntfy_token:ro" \
  -e DOMAINHAVEN_NTFY_URL=https://ntfy.portfolio.example \
  -e DOMAINHAVEN_NTFY_TOPIC=domainhaven-<your topic> \
  -e DOMAINHAVEN_NTFY_TOKEN_FILE=/run/secrets/ntfy_token \
  -e DOMAINHAVEN_BASE_URL=https://domains.portfolio.example \
  ghcr.io/domainhaven/domainhaven:0.1.0
```

With Docker Compose, in `compose.yaml`:

```yaml
services:
  domainhaven:
    environment:
      DOMAINHAVEN_NTFY_URL: https://ntfy.portfolio.example   # leave out for ntfy.sh
      DOMAINHAVEN_NTFY_TOPIC: domainhaven-<your topic>
      DOMAINHAVEN_NTFY_TOKEN_FILE: /run/secrets/ntfy_token
      DOMAINHAVEN_BASE_URL: https://domains.portfolio.example
    secrets:
      - ntfy_token

secrets:
  ntfy_token:
    file: ./secrets/ntfy_token   # contains tk_..., one line
```

`DOMAINHAVEN_BASE_URL` is optional: with it, tapping a notification opens
the domain or account page in DomainHaven.

### 5. Send a test message

```sh
docker exec domainhaven domainhaven notify-test       # docker run
docker compose exec domainhaven domainhaven notify-test
```

It prints `test notification sent to https://ntfy.sh` (or your server), or
the reason it failed. See [Troubleshooting](#troubleshooting).

### 6. Subscribe

In the ntfy app (Android, iOS) or web app, add a subscription to the same
server and topic. For a protected topic, sign in with your own user or use a
token with read access. Run `notify-test` again to see a message arrive.

## Settings

All settings are environment variables; most can also be set in
`config.json` in the data directory. The environment wins.

| Variable | `config.json` key | Default | Purpose |
| --- | --- | --- | --- |
| `DOMAINHAVEN_NTFY_TOPIC` | `ntfy_topic` | – | Topic to post to. Without it, ntfy is off; the UI notices stay on |
| `DOMAINHAVEN_NTFY_URL` | `ntfy_url` | `https://ntfy.sh` | ntfy server; `https://` only, `http://` also with `DOMAINHAVEN_ENV=dev`. A path such as `https://portfolio.example/ntfy` works behind a reverse proxy |
| `DOMAINHAVEN_NTFY_TOKEN` | – | – | Access token (`tk_...`), also as `DOMAINHAVEN_NTFY_TOKEN_FILE` |
| `DOMAINHAVEN_NTFY_PRIORITY` | `ntfy_priority` | by message | One priority for every message: `1` to `5`, or `min`, `low`, `default`, `high`, `max` |
| `DOMAINHAVEN_NTFY_TAGS` | `ntfy_tags` | – | Extra tags for every message, comma-separated |
| `DOMAINHAVEN_NOTIFY_DAYS` | `notify_days` | `30,14,7,1` | Days before expiry for reminders in ntfy, the UI notices and the calendar feed; `none` switches them off |
| `DOMAINHAVEN_BASE_URL` | `base_url` | – | Address of the UI as your browser opens it, for links in notifications |
| `DOMAINHAVEN_UPDATE_CHECK` | `update_check` | `off` | `version` sends update events, `security` security events, `all` both; `off` asks GitHub nothing |
| `DOMAINHAVEN_ENV` | – | `prod` | `dev` allows `http://` for ntfy and shows every notice without sign-in |
| `DOMAINHAVEN_AUTH` | – | `basic` | `none` switches sign-in off; see [Who sees which notices](#who-sees-which-notices) |

An invalid value stops the start with the reason. What was sent to ntfy is
kept in `notifications.json` (update and security notices in
`cache/update-check.json`), so a restart sends nothing twice; a message that
could not be sent is tried again at the next sync or check.

## HTTPS in prod, HTTP in dev

In `prod`, the default, DomainHaven reaches ntfy over HTTPS only, with a
timeout and up to three tries within a few seconds. An `http://` address
stops the start:

```text
config: ntfy URL "http://ntfy.local" must start with https:// (http:// only with DOMAINHAVEN_ENV=dev)
```

With `DOMAINHAVEN_ENV=dev`, for a local ntfy without TLS while you work on
DomainHaven, `http://` is accepted. Do not use `dev` for an instance that
others can reach: it also shows the version and every notice without
sign-in (see [Environment: prod and dev](../README.md#environment-prod-and-dev)).

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| `notify-test` says `notifications are off` | `DOMAINHAVEN_NTFY_TOPIC` is not set in the container. Check with `docker exec domainhaven env` that the variable reached it |
| `notify-test` fails with `401` or `403` | The token is wrong, expired or may not write to the topic. On a self-hosted server check `ntfy access`; on ntfy.sh, if the topic is reserved, the token must belong to the account that reserved it |
| `notify-test` fails with `404` | The server address is wrong, for example a missing path behind a reverse proxy |
| `notify-test` fails with `429` | The server limits the messages per day or per visitor. Wait, or use your own server |
| The start fails with `must start with https://` | Use the `https://` address of the server, or `DOMAINHAVEN_ENV=dev` on your own machine only |
| The notice or a `WARN` line says that the topic is open | The server lets anyone read the topic. See [What protects a topic](#what-protects-a-topic), then restart DomainHaven |
| The test message arrives, reminders do not | Reminders come once per reminder day and expiry date, after a sync. Check `DOMAINHAVEN_NOTIFY_DAYS` (not `none`), that the domain has an expiry date and is not archived, and the log lines `expiry reminder sent` or `not sent` (at `DOMAINHAVEN_LOG_LEVEL=info`) |
| A tap on a notification opens nothing | Set `DOMAINHAVEN_BASE_URL` to the address of the UI |
| No update or security notices | Only release images check for them; edge and source builds do not. Check that `DOMAINHAVEN_UPDATE_CHECK` is `version`, `security` or `all` (the default is `off`) and that `api.github.com` is reachable |
| A notice or a `WARN` line says that the build is some days old | An edge image or a build from source does not look for updates, so it reports its age from 30 days on. Pull the current image and start the container again, or switch to a released version; see [Edge image](releases.md#edge-image) |
| The UI shows expiry and sync notices but no update or security notices | Sign-in is off (`DOMAINHAVEN_AUTH=none`) in `prod`. This is intended; see [Who sees which notices](#who-sees-which-notices) |
| A dismissed notice is back | Something new happened, for example the next reminder day. See [Notices in the UI](#notices-in-the-ui) |
| Every notice should show again | Delete `notices.json` in the data directory |
