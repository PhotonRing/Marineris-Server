# Architecture

```
                      internet
                         │ 80/443
                ┌────────▼─────────┐   access log    ┌──────────────┐
                │      Caddy       │────────────────▶│   CrowdSec   │
                │ TLS, routing,    │◀── decisions ───│   (LAPI)     │
                │ bouncer, limits  │                 └────────▲─────┘
                └─┬──────┬───────┬─┘                          │ Bans,
     forward-auth │      │ ui    │ apps network               │ Detections
                  │      │       │ (internal)                 │
          ┌───────▼──┐ ┌─▼──────────────┐ ┌─────────────────┐ │
          │ Authelia │ │   Marineris    │ │ your containers │ │
          └──────────┘ │ API + web UI   │ └─────────────────┘ │
                       │                ├─────────────────────┘ crowdsec network
                       └─┬──────┬───────┘
          admin socket   │      │ docker-api network (internal)
          (unix, volume) │   ┌──▼───────────┐     ┌────────────────┐
           Caddy admin ◀─┘   │ socket proxy │────▶│ docker.sock(ro)│
                             └──────────────┘     └────────────────┘
          127.0.0.1:8081 ◀── SSH tunnel (setup / break-glass)
```

## Components

| Component | Role | Image |
|---|---|---|
| `marineris` | API, web UI, configuration engine. Single static Go binary. | distroless, UID 65532 |
| `marineris-init` | One-shot: data directory layout and generated secrets | same image |
| `caddy` | Edge proxy, ACME (DNS-01/HTTP-01), CrowdSec bouncer, rate limits | custom xcaddy build, UID 65532 |
| `authelia` | Forward-auth portal (2FA, passkeys) and OpenID Connect provider of the OIDC clients | upstream, UID 65532 |
| `valkey` | Authelia's session store: signing in survives Authelia's restarts (configuration changes, upgrades) | upstream, UID 65532 |
| `crowdsec` | Log analysis and ban decisions; Marineris lists, searches, makes and lifts Bans through its API, and gives it the Trusted addresses in a file | upstream |
| `socket-proxy` | Allow-list in front of the Docker API | wollomatic/socket-proxy |

## Data and source of truth

Everything an administrator edits lives in SQLite (`data/marineris.db`, mode
0600). Credentials (DNS API keys, TOTP secrets, the SMTP password, the OIDC signing key, stack `.env`, the addresses
and tokens of the webhooks, the address of the Heartbeat), what
the Owner accepted of each Unsafe stack, the Overrides and the configuration history are sealed with AES-256-GCM using the master key
`data/secrets/master.key` (0600). Each sealed value is bound to its row (the
GCM additional data), so ciphertexts cannot be swapped between rows.

The measurements are apart, in `data/measurements.db` ([Measurements](#measurements)):
the server can be rebuilt without them.

Generated files:

| File | Consumer |
|---|---|
| Caddy JSON | pushed through the admin API (unix socket); Caddy persists it in its own volume |
| `data/authelia/configuration.yml`, `users_database.yml` | Authelia (read-only mount) |
| `data/authelia-unfinished` | Marineris itself: Authelia's last good files, sealed, while a change is being applied. Found at startup, it means that the change was interrupted: Authelia is restarted and checked again |
| `data/secrets/authelia/*` | Authelia `*_FILE` variables; `redis` is also Valkey's password; `smtp` is the Server e-mail's password, empty without one; `oidc.yml` is a second configuration file of Authelia with the signing key and HMAC secret of OIDC, empty without an enabled client (compose.yml loads it when it is not) |
| `data/secrets/crowdsec-bouncer.key` (0640) | CrowdSec registers it; Caddy uses it, and Marineris to search for a banned address and count the Community list |
| `data/secrets/crowdsec-machine.password` (0640) | password of Marineris's own account in CrowdSec, which registers it at each start: after replacing it, restart CrowdSec's container |
| `data/crowdsec/trusted-addresses` (0640) | CrowdSec's container, which mounts the folder `data/crowdsec` read-only: the Trusted addresses in force, one per line, and nothing else. Written again when one is added, removed or ends, and at start-up |
| `data/crowdsec/sharing` (0640) | CrowdSec's container, through the same folder: `true` or `false`, whether detected attacks are shared. Missing until an Administrator has chosen; `marineris-init` writes it again from the database |
| `data/stacks/<name>/compose.yaml`, `.env` (0600) | Docker Compose SDK |

The data directory is mounted at the **same absolute path** in the Marineris
container as on the host, so relative bind mounts in stacks resolve the same
way for the Docker daemon.

## Applying configuration

```
change ─▶ validate candidate (allow-list validators + full config build)
       ─▶ save in DB
       ─▶ render ─▶ validate with the real binary (Caddy /load is atomic;
                    authelia validate-config in a throw-away container)
       ─▶ snapshot (sealed history) ─▶ apply ─▶ health check
       ─▶ on failure: previous config restored, DB change reverted,
          attempt recorded as failed / rolled back
```

What is saved on the Proxy & SSO page (Overrides, Authelia settings, Server
e-mail) and what a restore brings back follow another order: the configuration
made from them is applied first, and they are stored only once the component is
healthy with it. So does a change to the OIDC clients, which are stored as the
hash of their secret, never the secret. If storing them fails, the component goes back to what is
stored. Changes are applied one at a time, each one with its undo.

Caddy is checked through its admin API and a plain-HTTP probe listener that
only answers when the new HTTP app is running; Authelia through `/api/health`
after a restart. Authelia's users file is hot-reloaded, so a password change
does not restart it.

Authelia keeps the tokens, codes and Consent of OIDC clients in its own
database. After each Authelia apply, and every minute, Marineris compares them
with who is admitted now and deletes those of whoever lost access (`internal/configmgr/lostaccess.go`).
A failure is logged and left to the next pass; it never undoes the change.

## Updates

`internal/updates` makes the Updates of stacks. The API starts one, which goes on in
the background, and reads where it is. The operation is recorded before anything
changes: the images the containers run, and where their names point.

1. **Download** the images. If that fails, the names point back to where they did.
2. **Start** new containers for the services whose image changed: not for their
   dependencies, and without any other download, whatever `pull_policy` says. A
   service that was stopped gets its new container, which is not started.
3. **Watch** them (`watch.go`). With a healthcheck, it has to pass in the time it
   needs: start period + retries × (interval + timeout), 5 minutes at most. Without
   one, the container stays up for 30 seconds without a restart. A one-shot task
   (another service waits for it with `service_completed_successfully`) ends with
   code 0 within 30 minutes. Every container of a service has to. A service that was
   already failing never makes the Update fail: the result says that it still is.
4. **Return**, if one fails: the name points to the Previous image again, so that a
   later "Recreate" keeps it, and the service is recreated and watched once more
   ([ADR 0008](adr/0008-a-failed-update-moves-the-tag-back.md)). Every service of the
   operation returns, whichever failed. One that cannot, because its older image is
   gone, stays on the newer one; the others return all the same. The policy does not
   judge a return again: it recreates what ran a moment ago, from the same file.

[Updates of your apps](updates.md) says what this means for an Administrator.

Services that share the network, IPC or PID namespace of another, directly or not, are
its **Followers** (`stacks.WithFollowers`): Docker cuts them off when its container is
replaced, or starts again. An Update and a return recreate them too. So does "Recreate",
which Compose limits to the service (`internal/updates/followers.go`), and "Apply changes"
for one that names the container it follows, which Compose does not see. They keep the
image they run, and one that was stopped is not started. When the service is started or
restarted, those that run are restarted. The services answer lists them (`followers`).

An Administrator can also return one service to its Previous image later (`return.go`).
It is the fourth step alone, recorded and refused like an Update; when that image does
not start either, nothing else is tried. The service then has no Previous image.

Two things are remembered of each service: its Previous image, and the newer image it
**left**, by a failed Update or by hand, with the digests its registry knows it by. As
long as the registry gives that same image, "Update available" says which of the two
happened, and deployments do not download it again although `pull_policy` asks for it
(`Manager.SetImagesLeft`). Every image left under the same name is remembered, not only
the last. An Update that succeeds forgets them. All of this is forgotten when another
image name is applied, and follows its stack.

Replaced images are **deleted** (`clean.go`): the former Previous image once an Update
has succeeded, the image left once a return has, and a Previous image that is forgotten
with its image name, its service or its stack. A failed Update leaves the Previous image,
and a failed return leaves both. A service that stayed on the newer image can then return
to the one it ran before, if it is still there, and its older Previous image goes. Only
images that Marineris replaced are considered, by full ID and never forced, and one stays
when it has a name, a container (even stopped), or is the Previous image of any service or
part of an operation that is not over. Docker
deletes an image that has a single name along with it, so Marineris checks the names
itself. This takes its turn among the Updates; a refusal is logged, and changes no result.

From the moment it is recorded until it is over, everything else that would change the
stack or its containers is refused (`update_running`). An Update is itself refused
(`internal/updates/refusal.go`) for a stack that is not deployed, may not be deployed as
it is, or has a saved file that was not applied: an Update never applies one. Changes and
the start of an Update take turns, per stack.

Which services are updated **automatically** is a choice per service
(`internal/api/stack_automatic.go`, `internal/store/automatic.go`), off without one. It
follows a renamed stack and goes with the service or the stack. The server decides who
changes it: any Administrator, only the Owner once the stack has an unsafe setting,
accepted or waiting, or could not be checked. Each choice records whether the stack was
unsafe when it was made. One made before does not hold on a stack that is unsafe now,
whatever made it so: a save, an acceptance, or another stack that was locked. Saves and
acceptances delete these, say so in their answer and in the audit log. A stack that has
no unsafe setting left starts over.

A restart of Marineris in the middle leaves the operation recorded, so the stack still
refuses changes. At start, before anything is served, `internal/updates/resume.go` puts
what is recorded back in the queue, ahead of new Updates, and waits for Docker to answer.
One that waited is made. When every service to replace has its new containers, they are
watched from that moment. Otherwise the operation returns: only the names point back if
nothing was replaced yet. A return goes to its end, and what it had already brought back
is watched, not replaced again.

A `compose.yml` older than 0.2.8 has a socket proxy that refuses to tag and delete
images: the Previous image could not come back, so no Update starts (`old_compose`).
Marineris finds out by asking for both with an image ID that cannot exist: `403` comes
from the proxy, `404` from Docker. Each Update asks again. The pages ask until the
answer is yes, so a new file is noticed without a restart of Marineris.

`internal/updatecheck` tells which services have an Update available. A check asks the
registries (`internal/registry`) for the digest each image name leads to now, each
name once, and keeps the answers by name. The state of a service is computed when it
is read, from that answer and the image its **container** runs: it changes with the
container, without another check. What Docker downloads in between counts as the
registry's last answer.

Once a day, `internal/updatecheck/daily.go` makes that check by itself, then what follows
it (`Daily.Follow`); "Check now" makes only the check. It looks every minute whether the
last time of the settings has passed since the last daily check, which the database
keeps: that is what makes one check a day across the changes of clocks, and shows a
missed one, made ten minutes after the start. A check that fails (Docker does not
answer) is tried again ten minutes later. The time zones are in the binary: the image
needs no zone files.

The **Automatic updates** come last (`internal/api/automatic_updates.go`): one stack at a
time, one operation per stack. Nobody looks, so everything that forbids one is read again
when the turn of the stack comes, and an image that a service left is not installed again.
When Marineris stops, the update that runs is concluded at the next start, and the stacks
whose turn had not come wait for the next daily check. Why a stack is skipped is worked
out when its page is read, and never stored; a failure is kept with the stack
(`stack_updates.failure`) until it is closed or an update succeeds.

The latest version of Marineris is read then too (`internal/release`): GitHub is asked
for the latest release, without being told which version runs. The database keeps the
version, and the one an Administrator hid; whether to announce it is worked out when an
Administrator's session is read, from the version installed. The links are built from
the version, never taken from the answer.

## Listeners

| Listener | Reachable from | Serves |
|---|---|---|
| edge `:8080` | Caddy, as `marineris-ui` on the `ui` network; never the `crowdsec` network | nothing but `/api/health` and `/api/meta` before setup; the UI after setup (behind Authelia by default), and the [Visitors' Hub](#the-hub-of-visitors) while it is open |
| local `:8081` | host loopback `127.0.0.1:8081` (SSH tunnel); never a container of the `crowdsec` network | first-run setup, break-glass login (not affected by edge lockouts); never the Visitors' Hub |

## The Hub of Visitors

Closed by default. When an Administrator opens it, people who are not signed in
get the Hub at the usual address, with the routes shown to everyone only
([ADR 0007](adr/0007-visitors-get-a-short-list-of-paths.md)):

- **Authelia** gets one more rule for the host of the web interface, before the
  one that asks for two factors: `bypass`, for GET and HEAD, on a short list of
  exact paths (`visitorsPaths` in `internal/authelia/authelia.go`). They are the
  home page, the built files, a few brand files and `/api/visitors/*`. With the
  Hub closed, the generated configuration has no trace of it. Caddy's
  configuration is the same either way.
- **Marineris** serves `/api/visitors/hub`, `/api/visitors/icons/{id}/image` and
  `/api/visitors/brand/{asset}`, which ignore any identity in the request. It
  reads the setting on each request, so closing the Hub works before Authelia
  has restarted.
- **The page**: on `/`, the UI asks for `/api/meta` without following redirects.
  A redirect means that Authelia is in front and nobody is signed in: it then
  asks for the Visitors' Hub. Without Authelia in front, `/api/meta` answers and
  says whether someone is signed in. **Sign in** loads `/hub`, which is not on
  the list: Authelia, or Marineris's own page without it, asks for the sign-in.

The edge listener refuses paths that Authelia and Marineris could read
differently (`..`, `//`, an encoded slash), so what Authelia let through is what
is answered.

A route holds who finds it on the Hub: `hidden`, `users` or `everyone`, the last
for a Public route only. Two functions decide who sees a tile and its icon,
`OnUsersHub` and `OnVisitorsHub` (`internal/store/routes.go`); OIDC clients have
no part in it.

## Hub metrics

CPU, memory, uptime and load come from `/proc` (not namespaced: they are the
host's values), disk usage from the filesystem of the data directory. Network
counters are per namespace, so compose.yml bind-mounts the host's
`/proc/1/net/dev` read-only at `/host/net-dev` (counters only, no other host
information). Hub icons, service icons and branding images are stored in the database and
served by Marineris (the browser never loads third-party images); remote
icons are downloaded once over HTTPS from public addresses only. The addresses
of the icons all end with the same name (`/image`): CrowdSec takes many different
names without a file extension, asked for within seconds, for a crawl. After a stack
is deployed, Marineris looks up an icon for each service that has none on the
dashboard-icons CDN (cdn.jsdelivr.net), by its `io.marineris.icon` label or
its image name. The only other requests it makes to the internet by itself are those of the
daily check ([Updates](#updates)), and those an Administrator set up: the Alerts it sends
([Sending them](#sending-them)) and the Heartbeat. [Networks](#networks) lists them all.

## Measurements

`internal/measurements` measures the server and every running container every ten seconds,
and keeps the history ([ADR 0001](adr/0001-built-in-monitoring.md)).
[Monitoring](monitoring.md) says what the figures mean.

- **A round** reads the server with the code of the Hub's widgets but counters of its own,
  asks each disk for its size, then asks Docker for the counters of the containers
  (`stats`, one sample), four at a time. All of these have a time limit. What does not
  answer leaves a gap, and a round that overruns skips the next one. The processor and the
  network are differences between two rounds: a first sample, or a counter that went down,
  gives no point.
- **A series belongs to a subject**: the server, a disk by its name, a service (Compose
  project and service name), or a container that Compose did not make, by its name.
  Renaming or deleting a stack does the same to its series, right after the main
  database has accepted it. A round under way then writes nothing about that stack.
- **The file**, `data/measurements.db` (0600), is SQLite, and nothing but this package opens
  it. Three tables hold the same figures: the samples for 24 hours, averages of 1 minute
  for 7 days and of 15 minutes for 90 days. The averages are worked out from the samples
  once their time is over, those missed while Marineris was stopped included.
- **No migrations.** The format of the file is a checksum of its schema. One of another
  format, or damaged, becomes `measurements.db.old`, and an empty one takes its place.
- **Other disks** are folders mounted read-only under `/host/disks`. Marineris asks for
  the size of their filesystem, and never lists them. One on the filesystem of the data is
  reported instead of being followed.

## Alerts

What is wrong is looked for after each round of measurement, in what the round has read
(`internal/api/watch.go`). `internal/alerts` owns the Alerts: told what was found at a
time, it opens them, changes their level and closes them. It knows neither Docker nor HTTP.

- **Kept** in the main database, so that a restart neither closes nor repeats one. The
  copy in memory is the one that counts: when the database cannot be written, the watch
  goes on, the failure is logged once, and what is missing is written at a later round.
- **What cannot be read changes nothing**: the Alert of a disk that hangs stays as it is.
  Without Docker, Valkey is not judged: only Docker tells how it does.
- **The components** (Docker, Caddy, Authelia, Valkey, CrowdSec) are asked apart from the
  round, within five seconds (`internal/api/watch_components.go`): one that hangs holds up
  neither the measurements nor the other Alerts. Each has two minutes to come back before
  its Alert opens (`MARINERIS_ALERT_GRACE`, which only the tests change).
- **No error text is kept.** The page adds the one of a failed change when it is read, and
  shows it to those who may see it.
- **An Alert that names a stack** gives it a mark, in the list and on its page.
- **Muted or closed by hand**, it says by whom. The module closes an Alert with the reason,
  a code (`ClosedEnded`, `ClosedByHand`, `ClosedTypeOff`, `ClosedLeftOut`),
  which the History tab puts into words. A muted Alert stays marked so once it is closed.
- **The history** is the closed Alerts, deleted 90 days later. They follow the rename of
  their stack, and are taken off it when it is deleted: a later stack of the same name has
  nothing to do with them.
- **A level ends 2 points under its threshold**, so that a disk that wavers around it has
  one Alert.
- **The settings** are with the general ones, and changed through an endpoint of their own.
  They are applied in one place (`Server.judge`): what they do not want is closed with its
  reason, then taken out of what was found. The types kept are those turned **off**, so that
  one added by a later version is on.
- **The memory** is judged on averages of what the rounds read (`internal/api/watch_memory.go`),
  held in memory: after a restart, or more than a minute without a figure, ten minutes have to
  pass before its Alert can open.
- **The bell of every page** comes with the session (`GET /api/auth/session`), for
  Administrators only. The page reads it again when it opens and after a change, never by a
  timer, which would keep the session of a forgotten tab alive.

`internal/services` follows the containers, and knows since when each one runs or is down. Docker's
exit codes do not tell a crash from a stop that was asked for: its events do (`stop`, `kill`).
They come as one stream, which the [live logs](#live-logs) use too (`GET /events`, which the
socket proxy already let through: no new right),
taken up again where it broke, and never at intervals: Docker remembers only the last 250 or so. What ends while Marineris changes a
stack (`changingStack`, or an Update) does not count.

What was last seen of each container that ran (running, stopped on request, ended and how) is
in the main database, by the container's ID, and written as soon as an event changes it:
Marineris may be the next to stop. A container that ran and no longer does, without an event
that tells how it ended, is inspected after two minutes for its exit code. One that was never
seen running is left alone, unless a Network share kept it from starting.

No event tells of a start that fails: Docker only keeps its error with the container
(`State.Error`). Each container that does not run is therefore inspected when it is first seen
so, then every minute. When the error is that of a Network share (`stacks.ShareNotMounted`), the
Alert "Service stopped" keeps the name of the volume, never the text. Docker answers no
inspection of a container while it mounts its volumes: all are asked at the same time, for three
seconds in all, so that one holds up no other, and nothing is told of that one for up to four
minutes, until the reason is known.

The Suggestions of the Status dashboard are worked out when the page asks
(`internal/api/notices.go`), and are not kept.

### Sending them

`alerts.Outbox` knows, for each Destination, which Alerts it was told of and what it has yet
to be told (the table `alert_news`), and how the Destination does (`alert_destinations`). `internal/api/alert_sending.go` writes and sends it.

- **What waits is what to say, not a text.** The message is written when it goes, with the
  Alert and the settings as they are then. It survives a restart. When Marineris
  stops, it gives the messages on their way five seconds to arrive; one cut short is sent again.
- **After each round**, a Destination gets one message at most, a minute after the first thing
  that waits and never sooner than a minute after the last one. It is sent apart from the
  rounds, so a slow server holds up neither the watch nor another Destination.
- **The end of an Alert** goes only where its opening was sent.
- **What fails** has its own times to be tried again, up to an hour, and goes along with any other
  message to that Destination. A rise, or the end of an Alert that was told, starts them again.
- **A Destination that fails for an hour** is a finding of the next round, like a full disk: the
  Alert "Sending fails", which is never sent to the Destination it is about. As there is one for
  each, two broken ones do not answer each other.
- **A reminder** is due a day after the oldest of what a Destination was last told, and holds all
  of its open Alerts, so that the next ones come together.
- **As for the Alerts, memory counts**: a full disk does not stop the sending.

## Live logs

`internal/livelogs` shows what containers write, as they write it. It stores nothing: a view
begins with what Docker still has. It knows neither HTTP nor Users:
`internal/api/live_logs.go` gives it a scope (a container, a service, a stack) and a
question, whether this User may read that container, which it asks for each one before it
reads anything, those that join later included.

- **Turns of one minute.** The answer is a stream of Server-Sent Events that the server ends
  after a minute; the browser asks again at once, through Caddy and Authelia. The session and
  the rights are thus checked every minute, and nothing is kept on the server between two
  turns but the place among the limits, for five seconds. When Marineris stops, it ends the
  views first.
- **Where the browser was** is a position for each container: the newest time it has, and how
  many lines since the first one of that time. It comes back in `Last-Event-ID`, which Caddy
  does not pass on to Authelia: the header can be larger than Authelia accepts. If Docker's
  answer does not begin with that line, some are missing, and the view says so.
- **From one container to the next.** The view learns of stops and starts from the one stream
  of Docker's events that the [Alerts](#alerts) follow, then asks Docker about the container.
  What that stream missed, the next turn finds.
- **Nobody waits for a browser.** Each container has a reader, and all of them fill one
  queue, sent every 200 ms: 200 lines or 128 KB at most, and a burst of up to 4,000 lines
  more. What does not fit is dropped and counted, from the container that has the most
  waiting, so that a quiet service is not drowned.
- **Text only.** Escape sequences, control characters and those that change the direction of
  the text are removed on the server. The 16 basic colours and bold are sent apart, as places
  in the text, and shown with classes.
- **A download** (`internal/api/log_download.go`) is sent as it is read, and never held in
  memory. It waits for its browser, up to 15 minutes, and Caddy one minute. The session, the
  rights and the sign-in at Authelia are asked again every minute; two answers in a row that
  do not come are tolerated, for Authelia restarts when its configuration changes. What ends
  it early cuts the connection, so that the browser does not take the file for a whole one.
- **The limits** (`internal/livelogs/limits.go`) are 10 views for each User, and 100
  containers and 3 downloads for the server. They come from measurements on the real stack:
  the socket proxy, with 64 MB and 64 threads, gives way before Marineris does. A slow
  download makes it hold about 10 MB. [Monitoring](monitoring.md#limits) says what happens
  past them. Marineris collects its garbage more often from 384 MB on, unless `GOMEMLIMIT`
  says otherwise.

## Networks

All networks except `edge` (Caddy's internet side), `crowdsec` (hub updates)
and `outbound` are `internal: true`. Through `outbound`, Authelia reaches the SMTP
server of the Server e-mail, and Marineris:

- the APIs of the DNS providers, and the SMTP server for the Alerts and the test e-mails;
- the servers of remote icons and the dashboard-icons CDN;
- the registries of the images your stacks use, and the servers they name to give an
  anonymous token (`internal/registry`);
- GitHub, for the latest version of Marineris (`internal/release`);
- the webhooks that Administrators added, and the Heartbeat (`internal/webhooks`).

Icons, registries and GitHub are asked through `internal/publichttp`, which connects to
public addresses only. Webhooks go through `internal/outbound`, which knows three kinds of
addresses ([ADR 0009](adr/0009-a-webhook-goes-to-one-of-three-kinds-of-addresses.md)):

| Kind | How it is reached | Who chooses it |
|---|---|---|
| The internet | HTTPS, public addresses only, and none of Docker's networks | any Administrator |
| A route of this server, on and Public | HTTPS, straight to Caddy, with a verified certificate | any Administrator |
| The local network or a VPN | HTTP or HTTPS, private addresses that are none of Docker's | the Owner |

The networks of Docker are asked for before each message to the local network, and once a
minute by the watch: the last list is used while Docker does not answer.

The Heartbeat follows the same rules, but no route of this server is accepted: it would
stop with it. Marineris calls its address every minute, only if a round of the watch ended
within the last two minutes (`internal/api/heartbeat.go`).

Your applications join `marineris-apps`, shared only with Caddy; the stack policy
refuses your stacks the other networks of Marineris, and the names its containers
answer to (`marineris`, `authelia`, `crowdsec`, `marineris-*`). It also refuses
them Marineris's volumes, its data folder and the folder it is started from.
Marineris knows its own containers by their label together with their name.

A container that is on `marineris-apps` only because the Routes page attached it
loses that network when it is replaced: Compose knows the networks of the file
only. After "Deploy", "Recreate" and a rename, Marineris attaches the containers of
the stack that a route which is on leads to, unless Caddy already shares a network
with them. Routes follow a renamed stack at once, stopped or not: the names its
file gives its containers tell which ones lead to it.

CrowdSec's API only reads its allowlists, and the socket proxy offers no `exec`.
Trusted addresses therefore go through that file ([ADR
0006](adr/0006-trusted-addresses-go-through-a-file.md)): a loop in the start
command of CrowdSec's container (`compose.yml`) gives CrowdSec's allowlist
`marineris` the same content, within a few seconds, and touches no other
allowlist. Marineris reads the allowlist back through the API to tell a Trusted
address that is applied from one that waits.

Whether CrowdSec shares the attacks it detects goes through that folder too. The
start command puts the choice into CrowdSec's own configuration
(`config.yaml.local`, key `api.server.online_client.sharing`) before anything of
CrowdSec runs, so new, empty volumes change nothing; CrowdSec does not start if
that fails. Without the file, CrowdSec keeps the setting it has. A change
restarts the container through the socket proxy. CrowdSec's API does not tell this
setting, so Marineris calls a choice applied when the container runs, mounts the
folder and has started since the file was written. Until someone chooses, it shows
sharing as on, whatever an administrator wrote in `config.yaml.local`. Turned off, CrowdSec still
sends its Central API usage figures, without any attack.

Marineris is on the `crowdsec` network to call CrowdSec's API, and its listeners
refuse the connections that arrive through it (`internal/netguard`). Docker gives
a container every name on every network, so `compose.yml` adds two names that
exist on one network only, and tells them to Marineris:

- `marineris-ui`: Caddy, which shares several networks with Marineris, always
  reaches it through `ui`;
- `marineris-crowdsec-side`: Marineris looks this name up to know which of its
  interfaces is the refused one, again whenever its addresses change. While the
  name has no answer, every connection from outside the container is refused.

Docker routes a published port through the network that holds the container's
default gateway: the first one by name, here `crowdsec`. The local listener
therefore accepts one address of that network, its gateway, which is the host
itself. `gw_priority` would choose the network instead, but an older Compose, which is
updated apart from Docker, refuses a file that uses it (tried: 2.29).

When CrowdSec cannot be used, the CrowdSec page and the Status dashboard say why: it does
not answer, takes too long, or refuses the account (`internal/api/crowdsec_health.go`).
The Status dashboard does so once it has lasted two minutes, unless CrowdSec is turned off. A `compose.yml` older than 0.2.6 is not a
failure: Marineris is not told about the network (`MARINERIS_CROWDSEC_SIDE`), or
CrowdSec's container does not mount `/run/marineris`. The page then says what to
update, and Trusted addresses are refused, since nothing would apply them.
Turning CrowdSec on and off goes through Caddy and works either way.

Apps that are OIDC clients call the sign-in portal from `marineris-apps`, where
Caddy answers to each portal host (ADR 0005). Docker sets such names only when
a container joins a network, and a recreated container has lost them. While a
client is enabled, Marineris therefore looks at them after each Authelia apply,
at start-up and every minute, and makes Caddy leave and rejoin the apps network
if a name is missing or no longer a portal host, keeping its other names.
Routes to containers stop for that moment. If Caddy cannot rejoin, Marineris
tries again at once, then every minute, also after its own restart; the
Status dashboard shows Administrators the failure until it is fixed. Without an enabled
client, Caddy's network is left alone, unless Marineris itself could not bring
Caddy back.

## Volumes of stacks

Docker files a volume under the name its stack had when it was created, for good, so
that name does not tell whose the volume is. A stack deleted with its volumes leaves
those that another stack names in its file (saved or last deployed) or took along when
it was renamed, and those that any other container has, running or not; when the file of
another stack cannot be read, all of them stay. The answer and the page say which ones,
and why. For the same reason a new stack is refused a volume of another one that Compose
would give it only because of its name: its file has to declare it `external` to share it.

Docker never changes a volume that exists. At each reading of a stack's page, Marineris
compares the driver and options of the volumes its file declares, variables resolved, with
those Docker reports (`internal/stacks/volume_changes.go`), and the page says which ones
differ; nothing is stored, and the answer holds no option.

A **Network share** (`internal/stacks/shares.go`, `share_fields.go`, `nfs.go`, `smb.go`) is a
volume of the Compose file with the driver `local` and the type `nfs` or `cifs`: Docker mounts it
through the kernel of the server, and there is no other record of it. The form of the Mounts tab
is read from the file and written back to it. The password of an SMB share goes to the stack's
`.env`, and everything that quotes options or an error of Docker masks it with the functions of
that part.

Applying a changed share deletes the volume and makes it again
(`internal/stacks/share_changes.go`). A deployment, or the recreation of a service, answers
`409 share_changed` with the shares and the services that stop, and does it when the request
comes again with the same list. The images are downloaded first; the containers of the services
that use the share are then removed, their volumes without a name being held as for a rename,
and the volume is deleted once Docker says again that it is a share. The rules that protect the
volumes of others at a deletion refuse it with `409 share_in_use`. An Update, the return to a
Previous image and a rename leave the share as it is.

`GET /api/stacks/{name}/volumes` tells which volumes would go with a stack, by the function that
deletes them, so that the page can say what is lost and which files stay on another machine.
Docker's errors about mounts get a sentence before them (`mount_errors.go`, `share_errors.go`),
from the text recorded from a real Docker and from what the volume is. Docker waits about three
minutes for an NFS machine that does not answer: Marineris gives a start or a restart 14 minutes,
and every request 15; Caddy does not cut it.
