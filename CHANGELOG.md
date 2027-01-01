# Changelog

All notable changes are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

**Versions before 1.0 follow the roadmap phases:** the minor number is the
phase (0.1.x = Phase 1, 0.2.0 starts Phase 2) and patch releases bring
features and fixes within the phase. 1.0.0 will mark a stable, complete
platform; from then on the usual rules apply (minor = features, patch =
fixes, major = breaking changes).

**Releasing is automatic:** move the entries of *Unreleased* to a new
`## [X.Y.Z] - date` section and merge to `main`. The release workflow sees the
new version, checks that the full test suite passed, publishes the signed images, creates the
tag `vX.Y.Z` and the GitHub release — whose body is that section, followed by
the list of commits and the image digests — then deletes merged branches.

## [Unreleased]

### Fixed

- Closing a live log while it scrolls no longer leaves an error in the browser's console.

## [0.2.12] - 2026-12-31

Your apps can now use **the folders of your NAS**, through NFS or SMB, from a form: you mount
nothing on the server. The Mounts tab also reads every mount of a file, and gains folders in
memory, sub-folders of volumes and disks plugged in later. Read the guide:
[Storage of your stacks](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/storage.md). This ends Phase 2.

**Upgrading from 0.2.11: changing the image tags is enough.** `compose.yml` did not change.

1. In `deploy/.env`, set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.2.12`
   tags.
2. In `deploy`, run `sudo docker compose pull && sudo docker compose up -d` (details in the
   [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

If you come from a version older than 0.2.11, read its section first: Docker Engine 28 or
newer is required.

On start, Marineris and Caddy are created again: your sites are unreachable for a moment.
Nobody is signed out, and your stacks are not touched.

### Added

- **Network shares**: "New volume…" offers an NFS or an SMB share. Several services of a stack
  can use it, and "Edit" opens it again to correct its address or its account. A share you
  wrote by hand opens in the same form when its options are known.
- **The password of an SMB share** goes to the stack's `.env`, encrypted at rest. The form never
  shows it again: it only replaces it. No finding, log, audit line, error or Alert shows it.
  Docker keeps it readable on the server:
  [use an account for this only](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/storage.md#where-the-password-can-be-read).
- **A changed share is applied when you deploy**, after a question that names the services that
  stop for a moment. You can cancel and apply it later. It is refused when another stack uses
  the share.
- **A folder in memory**, with a size, for temporary files.
- **Follow disks mounted later in this folder**: an app sees a disk plugged in after it started.
- **Sub-folder**: give a service one folder of a volume or of a share.
- **Errors in plain words** when a share cannot be mounted: the machine refuses, does not answer,
  rejects the account or does not have the folder.
- **The Alert about a stopped service names the share** that could not be mounted, when the NAS
  was off as the server started, for example.
- "Volumes & networks" shows the type and the address of a share.

### Changed

- **The Mounts tab reads every mount.** One it does not know all of is shown, left as it is, and
  no longer locks the others. You can remove it there.
- Saving a tab changes only what you changed in `compose.yaml`: the rest keeps its comments, its
  empty lines and its layout.
- When a volume of the file is not the one Docker has, the stack's page says so. An ordinary
  volume is never deleted to apply a change.
- Deleting a share, or a stack that has one, says that the files stay on the other machine.
- A service that could not start for a share now opens an Alert, whatever its exit code. An old
  container that never started for that reason opens one after the upgrade.

### Fixed

- Options of a mount in the short syntax, such as `z` or `nocopy`, are kept when you save the tab.
- A container that Docker cannot describe for a while no longer delays the Alerts about the others.

## [0.2.11] - 2026-12-30

The logs are now **live**: lines appear as your apps write them, for one container, for a
service, or for a whole stack, merged by time. Read the guide:
[Reading the logs of your apps](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/monitoring.md#reading-the-logs-of-your-apps).

**⚠ Docker Engine 28 or newer is required** (24 before). Check yours with `docker version`,
and upgrade Docker first if it is older. Docker no longer maintains 24 since June 2024, and it
was never tried whole; the tests run on 28 and 29.

**Upgrading from 0.2.10: changing the image tags is enough.** `compose.yml` did not change.

1. In `deploy/.env`, set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.2.11`
   tags.
2. In `deploy`, run `sudo docker compose pull && sudo docker compose up -d` (details in the
   [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

If you come from a version older than 0.2.8, follow the steps of 0.2.8 first: it needs its
new `compose.yml`.

On start, Marineris and Caddy are created again: your sites are unreachable for a moment.
Nobody is signed out, and your stacks are not touched.

### Added

- **Live logs**, in the Logs tab of a service and in the window of the Containers page. A
  service with several containers shows them together, or one of them.
- **Logs of a whole stack**: "Logs · all services" on the stack page, with the service's name
  in front of each line.
- **Reading in peace**: scroll up and the view stays there while lines keep arriving; a button
  says how many are new and goes back to the end. Pause freezes everything. Earlier lines
  come on request, up to 5,000.
- **Stops, restarts and replacements** leave the lines in place, add a mark with the time, and
  the view goes on by itself: watch a deployment or an Update from one place.
- **Reading tools**: a text filter, times in your own time zone or hidden, line wrap, the
  app's colours, and a sign on the lines of the error output.
- **Download**: all that Docker keeps of a container's log, whatever its size, or the lines
  shown for several containers. A log may contain secrets: read it before sharing it.
- **A "Logs" link on the Alerts** about a service that stopped, restarts in a loop or is
  unhealthy.
- The logs have an address: a reload or a bookmark brings you back.

### Changed

- When an app writes more than about 1,000 lines a second, lines are skipped on screen, and
  the view says how many. The download has them all.
- Limits protect the server: 10 live views per user, 100 containers read at once and 3
  downloads at once on the whole server. Past them, a message says so.
- A live view ends within a minute for someone who loses their rights or signs out.
- Marineris still stores no log: it shows what Docker keeps. The log of a replaced container
  is gone once you leave the view.

### Removed

- The "Follow" box and the "Refresh" button of the logs, and
  `GET /api/containers/{id}/logs`, which the live endpoints replace.

## [0.2.10] - 2026-12-30

Marineris now tells you when something goes wrong: a service that stops, a disk nearly full,
a certificate renewed too late, one of its own parts that no longer answers. These are the
**Alerts**: a bell on every page, a page of their own with 90 days of history, e-mail, and
webhooks to ntfy, Gotify, Discord or your own script. Read the guide:
[Monitoring](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/monitoring.md).

**⚠ If your server has a Server e-mail, it starts sending Alerts by e-mail after the
upgrade**, to every Administrator. To stop it:

- for you alone: Account → Alerts, turn off "Get the Alerts by e-mail";
- for everybody: Alerts → Settings → "Where Alerts are sent", remove "E-mail" from
  "Critical Alerts" and from "Warnings", then save.

**Upgrading from 0.2.9: changing the image tags is enough.** `compose.yml` did not change.

1. In `deploy/.env`, set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.2.10`
   tags.
2. In `deploy`, run `sudo docker compose pull && sudo docker compose up -d` (details in the
   [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

If you come from a version older than 0.2.8, follow the steps of 0.2.8 first: it needs its
new `compose.yml`.

On start:

- Marineris and Caddy are created again: your sites are unreachable for a moment. Nobody is
  signed out, and your stacks are not touched.
- The watch starts by itself. Containers that were already stopped open nothing.

### Added

- **Alerts**, critical or warnings, that open and close by themselves:
  - a service that stopped by itself, restarts in a loop or stays unhealthy. A stop that
    somebody asked for, here or with `docker stop`, a task that ends normally, a deployment
    and an Update open nothing;
  - a disk or the memory nearly full;
  - a certificate that should have been renewed and was not;
  - Docker, Caddy, Authelia, Valkey or CrowdSec that no longer answers;
  - a configuration that was not applied, a DNS profile whose test fails, an Automatic update
    that failed.
- **A bell on every page** for the Administrators, red when an Alert is critical, and a mark
  on the stack concerned.
- **The Alerts page**: those that are open, their history over 90 days, and the settings
  (which types alert, the thresholds, the services left out). Mute a problem you already
  know: it stays visible, and nothing more is sent about it.
- **Alerts by e-mail**, as soon as the server has a Server e-mail: one message a minute at
  most, one when it is resolved, and a reminder a day while it lasts.
- **Webhooks** (System → Webhooks) for ntfy, Gotify, Discord or a documented JSON format.
  Choose which ones get the critical Alerts and which the warnings. Your own ntfy or Gotify
  can be behind a Public route of this server and, for the Owner, on the local network.
- A message that does not get through is tried again for an hour. The other Destinations are
  then told.
- **Heartbeat** (Alerts → Settings), off by default: Marineris calls an outside service every
  minute, and that service warns you when the calls stop. It is the only way to learn that
  the whole server is down.

### Changed

- **A certificate is late when less than a sixth of its lifetime is left**, on every page,
  instead of 14 or 30 days. The rule stays right when Let's Encrypt shortens its certificates.
- The problems of the Status dashboard are now the open Alerts, with the time they opened.

### Fixed

- A service that restarts in a loop can be stopped and restarted from its page: only "Start"
  was offered. It no longer shows as stopped.
- Starting a service right after stopping it could leave without a network the services that
  share its own.

**If you use Marineris's API** in scripts of your own: in `GET /api/overview`, each of the
`alerts` now has an `id` and `opened_at`. They are found every ten seconds or so, and no
longer worked out at each call.

## [0.2.9] - 2026-12-24

Marineris now measures your server and every app on it, and keeps 90 days of history.
The Dashboard becomes the **Status dashboard**: what is wrong first, then graphs, the
services using the most, certificates and CrowdSec. Read the guide:
[Monitoring](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/monitoring.md).

**Upgrading from 0.2.8: this time, changing the image tags is enough.** `compose.yml` did
not change.

1. In `deploy/.env`, set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.2.9`
   tags.
2. In `deploy`, run `sudo docker compose pull && sudo docker compose up -d` (details in the
   [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
3. If you use CrowdSec, run `sudo docker restart marineris-crowdsec` once (see "Fixed"
   below).

If you come from a version older than 0.2.8, follow the steps of 0.2.8 first: it needs its
new `compose.yml`.

On start:

- Marineris and Caddy are created again: your sites are unreachable for a moment. Nobody is
  signed out, and your stacks are not touched.
- Measurements start by themselves, without a new container and without a new right on
  Docker. The graphs fill up from then on.
- **A new file, `measurements.db`, appears in the data folder.** It grows for 90 days, up to
  about 60 MB for 30 services. It holds only the measurements: you may leave it out of your
  backups.
- If you had chosen the Dashboard as your home page, you land on the Status dashboard.

### Added

- **Graphs of the server**: processor, memory, network and disk, over 1 hour, 24 hours, 7
  days or 90 days. Read the exact value and time with the mouse, by touch or with the
  keyboard. A time without measurements stays empty.
- **A "Metrics" tab for each service of a stack**, with its processor, memory and network. A
  service that uses the network of another one says so and leads there. The page of the stack
  shows what the whole stack uses now.
- **A "Metrics" button on every container**, those outside your stacks and Marineris's own
  included.
- **The services using the most** processor or memory over the period you choose.
- The history goes on after an Update, "Recreate" or "Apply changes". It follows a stack you
  rename, and is deleted with the stack.
- **Other disks**: a few lines in a `compose.override.yml` are enough to follow them
  ([how](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/monitoring.md#following-other-disks)).
  Marineris sees only an empty folder of each.

### Changed

- **The Dashboard is now the Status dashboard.** Problems (Alerts) come first, the critical
  ones on top; advice about your setup (Suggestions) comes below. The counters are now one
  line at the bottom. Nothing is sent by e-mail yet: that comes with the next version.
- Certificates that end soon or have a problem, the Bans in force and the Detections of the
  last 24 hours are on that page too.

### Fixed

- **On a new installation, CrowdSec could detect no attack until its next start.** It could
  start before Caddy had written its first log, and then never read it. Bans made by hand
  worked. On a server already installed, restarting CrowdSec once is enough. You may also
  replace `crowdsec/acquis.yaml` with the one of this version.

**If you use Marineris's API** in scripts of your own: in `GET /api/overview`, `alerts` holds
only problems (`critical` or `warning`) and the rest moved to `suggestions`.
`automatic_failures` is gone: a failed Automatic update is now an alert, with the code
`automatic_update_failed`.

## [0.2.8] - 2026-12-23

Updates of your apps: Marineris tells you when an app of a stack has a newer image,
installs it with one button, and brings the previous one back by itself if the new one
does not start. You can also let it update the apps you choose at night. Read
[Updates of your apps](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/updates.md)
first.

**⚠ This version needs its new `compose.yml`. Changing the image tags in `.env` is not
enough.** Upgrading from 0.2.7:

1. Get the new `compose.yml`: check out `v0.2.8` in the source folder
   (`cd /opt/marineris/src && sudo git fetch --tags && sudo git checkout v0.2.8`). If you
   keep that file elsewhere, copy the new one over it.
2. In `deploy/.env`, set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.2.8`
   tags.
3. In `deploy`, run `sudo docker compose pull && sudo docker compose up -d` (details in the
   [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

- **What changes in `compose.yml`:** the filter between Marineris and Docker lets it do two
  more things, needed to bring a previous image back and to delete those that were
  replaced: name an image, and delete one, by its exact identifier only.
- **If you keep the old file:** your stacks run as before and you see which have an
  update, but **every update is refused, also those you ask for by hand**. The Dashboard
  and the Stacks page say what to replace. Installing the file later is enough.

On start:

- The database moves to its new schema by itself. Marineris, Caddy and the filter in front
  of Docker are created again: your sites are unreachable for a moment. Nobody is signed
  out, and your stacks are not touched.
- **Nothing is updated automatically** until you choose it, service by service.
- About ten minutes later, Marineris makes its first check, then one every day at 04:00
  **UTC**. Choose your own time and time zone in Settings → Updates.

**Your server now contacts the registries of your images** (Docker Hub, GitHub...) and
GitHub once a day, without downloading anything. They see its address and which images it
asks about. To stop it, untick "Check for updates every day" in the Settings: Automatic
updates and the news of Marineris's versions then stop too.

**Good to know before your first update:**

- **Only the image comes back, never the data.** If a new version converted its database,
  the previous one may refuse to start: make a backup first if it matters.
- Without a healthcheck, only a crash at start is noticed. With one, an app that needs more
  than 5 minutes to become healthy is returned to its previous image.
- "Up to date" is about the tag you chose: with `app:2.3.1`, you are not told that `2.4.0`
  exists.
- Private images, and those of a registry on your own network, cannot be checked.

**If you use Marineris's API** in scripts of your own:

- `POST /api/stacks/{name}/pull` is now `/api/stacks/{name}/update`. This one and
  `/api/stacks/{name}/services/{service}/update` answer `202` at once: read `update` in
  `GET /api/stacks/{name}/services` until it has an `outcome`.
- While an update runs, what would change its stack or its containers answers `409`
  (`update_running`).

### Added

- **Update available**, on the list of stacks, on the page of a stack and on each service,
  with the tag it follows and the date of the last check. An image that cannot be checked
  says why. **Check now** does not wait for the next day.
- **An update that watches what it does**: it goes on when you leave the page, says where it
  is, and waits until each service has started properly. If one has not, every service
  updated with it gets its previous image back, and the page says which one failed and why.
- **Return to previous image**, on each service, when a problem shows later.
- **Automatic updates**, off by default, for the services you choose, right after the daily
  check. One that fails is undone, stays on the Dashboard until someone closes it, and is not
  tried again with the same image. On a stack with unsafe settings, only the Owner chooses.
- **New versions of Marineris** are announced on the Dashboard, with a dot in the menu, and
  never installed by themselves. The notice can be hidden until the next version.
- The images that updates replaced are deleted, except the previous one of each service.
- The [online demo](https://photonring.github.io/Marineris-Server/) plays an update, one that
  fails, a return and the Automatic updates.

### Changed

- **"Update images" is now "Update", and recreates only the services that have a newer
  image.** Before, it recreated all of them, your database included.
- **It no longer applies a `compose.yaml` that you saved but did not apply**: it is refused
  until you press "Apply changes".
- A new stack is refused a volume that belongs to another stack and that it would only get
  because of its name. To share one on purpose, declare it `external`. Stacks already
  deployed with such a volume are not concerned.
- Deleting a stack with its volumes keeps those that another stack or container uses, and
  says which. It now also removes the volumes without a name, and those that followed the
  stack when it was renamed. The named volumes of a stack renamed before 0.2.8 stay: delete
  them by hand.
- Recreating one service no longer marks the changes of the whole stack as applied.

### Fixed

- **Data in volumes without a name is no longer left behind.** "Recreate", "Apply changes", an
  update, a rename, or "Stop" then "Deploy" gave the service a new, empty volume when
  `compose.yaml` did not name it.
- Renaming a stopped stack keeps its data. A rename is refused while Docker does not answer.
- Routes follow a stack that is renamed, and still reach their app after "Recreate", or
  "Stop" then "Deploy".
- A service that uses the network of another, such as an app behind a VPN container, no
  longer loses it when that one is recreated or restarted: it is recreated or restarted with
  it.
- The dot in the state of a container or a stack is centred.

## [0.2.7] - 2026-12-23

A Hub for people who are not signed in: family and friends without an account can
find the public apps you choose to show them, at the usual address. It is off
until you turn it on.

**Upgrading from 0.2.6:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.2.7` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
`compose.yml` is unchanged. On start:

- The database moves to its new schema by itself. The Hub stays closed to people
  who are not signed in. The routes that were on the Hub are shown to Users only,
  the others stay hidden.
- Marineris and Caddy are created again: your sites are unreachable for a moment.
  Nobody is signed out.

**Some Users will see more apps on their Hub.** An app's OIDC client no longer
hides it: the Hub shows every app whose route the User may open, because many apps
can be used without single sign-on. Nobody gains access to anything: someone the
client does not admit is still refused when they sign in to the app through
Marineris. To take an app off the Hub, edit its route and untick "Show this app on
the Hub".

**If you use Marineris's API** in scripts of your own:

- In a route's `hub`, `visibility` (`hidden`, `users` or `everyone`) replaces
  `visible`, which is now refused. `everyone` is only for a Public route.
- Icons are read at `/api/hub/icons/{id}/image` and
  `/api/stacks/{name}/icons/{service}/image`. The addresses that change an icon
  are the same as before.
- `/api/meta` no longer gives the version. The Dashboard still shows it.

### Added

- **Open the Hub to people who are not signed in**, in Settings → Home page. They
  see the Hub's title, your logo and background, their local time, a search, the
  apps you show to everyone and a **Sign in** button, which leads to the full Hub.
  Everything else in Marineris still asks for a sign-in, and links to the settings
  or the Account go straight to it. Opening or closing the Hub asks you to confirm
  your identity and is in the audit log. Closing it works at once.
- **Who sees each app on the Hub**: no one, the Users who may open it, or everyone.
  Only a Public route can be shown to everyone. If it stops being Public, it is
  shown to Users only from then on, even if you make it Public again later. Changes
  are in the audit log.
- The [online demo](https://photonring.github.io/Marineris-Server/) shows this Hub
  when you log out.

### Changed

- **The form of a route asks two separate questions**: "Who can open the app?" and
  "Who sees it on the Hub?". A sentence sums up your choices before you save. The
  list of routes answers both, in two columns.
- While the Hub is open, logging out leads to the Hub of people who are not signed
  in.
- The Proxy & SSO page says when the Hub is open, and shows which methods (GET,
  POST...) each Authelia rule covers.
- Search engines are asked not to index the web interface (`noindex`).

### Fixed

- CrowdSec could ban a signed-in User whose Hub, Routes or Stacks page showed more
  than 40 icons: it took them for a crawl.
- When your session ends while a page is open, the page now leads to the sign-in,
  then back. Text typed in an open form is lost.
- The Proxy & SSO page no longer says that Users and Groups are still to come.

## [0.2.6] - 2026-12-23

See and correct what CrowdSec does, from the web interface: who is banned and
why, what was detected, and which addresses are never banned.

**Upgrading from 0.2.5:** check out `v0.2.6` in the source folder (**its
`compose.yml` is required for the CrowdSec page**), set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` in `.env` to the `0.2.6` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

- **What changes in `compose.yml`:** Marineris joins CrowdSec's network, to ask it
  for its Bans, and refuses the connections that come from there. CrowdSec's
  container gets a password for Marineris's account and a read-only folder, and
  its start command applies the Trusted addresses and your choice about sharing.
- **If you keep the old file:** Bans are enforced as before and CrowdSec can still
  be turned on and off. The rest of the page says what to update, and so does the
  Dashboard.

On start:

- The database moves to its new schema by itself. Bans, whether CrowdSec is on, and
  whether it shares attacks stay as they were.
- Marineris, Caddy and CrowdSec are created again: your sites are unreachable for a
  moment, then Bans are not enforced until CrowdSec has started. Nobody is signed
  out.

**Check what is sent to CrowdSec.** For each attack detected on your server,
CrowdSec receives the attacker's address, what they did and when. Earlier versions
did this too, without telling you. To stop it, untick "Share detected attacks with
CrowdSec" on the CrowdSec page: the Community list you receive may then be shorter.
The Bans you make by hand are never sent; usage figures, such as CrowdSec's version,
always are. If you had turned sharing off yourself in CrowdSec's
`config.yaml.local`, it stays off, but the page shows it as on until you untick the
box.

### Added

- **The CrowdSec page**, for Administrators, in the Edge section of the menu. Start
  with [The shield](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/crowdsec.md).
- **Bans**: the addresses and ranges banned by this server, why and until when.
  Lift a Ban, or ban an address or a range for 4 hours to 1 year. Marineris refuses
  to ban your own address, private addresses and Trusted addresses.
- **Is this address banned?** A search that also covers banned ranges and the
  Community list, the addresses reported by CrowdSec's users.
- **Detections**: what CrowdSec noticed in the last 7 days, in plain words, with the
  route aimed at and whether a Ban followed. Open one to see its requests, and to
  ban, lift or trust its address.
- **Trusted addresses**: addresses and ranges that are never banned, with a note and
  an end date. "Use my current address" fills in yours. The rate limits, the sign-in
  and the Login ban still apply to them, and they leave no Detections.
- **Share detected attacks with CrowdSec**, on by default as before.
- A banned visitor gets a page that says they are temporarily blocked, whom to
  contact and what their address is, instead of an empty answer. It gives neither
  the reason nor the duration.
- The Dashboard says when CrowdSec does not answer. Your routes keep working
  meanwhile.
- Bans, lifts, Trusted addresses and the choices about CrowdSec are in the audit log.

### Changed

- CrowdSec is turned on and off on its own page, no longer in the Settings. Turning
  it off still asks you to confirm your identity, turning it on no longer does. The
  rate limits stay in the Settings.

## [0.2.5] - 2026-12-22

Single sign-on for your apps: Nextcloud, Immich, Grafana and other apps that
speak OpenID Connect can sign people in through Marineris, with the password
and second factor they already have.

**Upgrading from 0.2.4:** check out `v0.2.5` in the source folder (**its
`compose.yml` is required for OIDC clients**), set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` in `.env` to the `0.2.5` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).

- **What changes in `compose.yml`:** only the command that starts Authelia. It
  now also reads a second configuration file, which holds the signing key of
  the OIDC clients.
- **If you keep the old file:** everything you have today works as before, but
  Marineris refuses to create an OIDC client and says to update `compose.yml`.
  Do it, run `docker compose up -d`, then create the client again.

On start:

- The database moves to its new schema by itself. There is no OIDC client until
  you create one.
- With the new `compose.yml`, Authelia's container is created again: signing in
  is unavailable for a moment. Sessions are kept: nobody is signed out.

**Check the e-mail addresses on the Users page.** Apps now only get an address
that belongs to one User, also in the `Remote-Email` header that routes send:

- A User without an e-mail no longer passes for the certificate address: apps
  get an empty one. Give an address to those whose apps need it.
- Users who share an address are flagged, and apps get none for them. Give each
  their own.
- An Owner without an e-mail gets the certificate address as their own, unless
  another User has it.

**Check the Stacks page.** A service name, container name, hostname or network
alias can no longer be a host of the sign-in page, such as `auth.example.com`.
A stack that uses one keeps running and is marked "refused": change the name
before its next deployment.

### Added

- **OIDC clients**, a new page after Routes. Every Administrator can create a
  client for an app, linked to its route or hosted elsewhere, and gets every value
  to paste into it. The Client secret is shown once and can be replaced. Start
  with [Single sign-on for your apps](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/oidc-clients.md).
- **Presets** for [common apps](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/oidc-clients.md#apps-with-a-preset): they fill
  in the settings and give the steps to follow in the app. Any other app that
  speaks OpenID Connect can be set up by hand, mobile and browser apps included
  (Public clients).
- **Who may sign in**: any User, or only the Users and Groups on the client's
  Allow-list, as for a route. The Hub shows an app only to those whom its route
  and its client both admit.
- **Losing access**: someone who is disabled, deleted or taken off the Allow-list
  is refused at their next sign-in, and their tokens and Consent for the app are
  deleted. The app itself may keep them signed in until its own session ends.
- **Consent**: the sign-in page asks each User before an app gets their name,
  e-mail and Groups. It asks at each sign-in, unless they turn on "Remember
  Consent", which lasts a year.
- Apps on the apps network reach the sign-in page without access to the
  internet. The apps on it are unreachable for a moment when the first client is
  created, and when the hosts of the sign-in page change after that.
- Deleting a User or a Group, renaming a Group, removing a domain and changing
  the portal's subdomain first name the OIDC clients concerned. The pages of a
  User and of a Group list the clients that admit them.
- An Authelia Override can set how long the tokens of OIDC clients last. It cannot
  change the clients, who may sign in to them, or the signing key.

### Changed

- Two Users can no longer have the same e-mail address, and an address held by a
  pending Invite is refused for anyone else.
- Changing a User's e-mail address asks you to confirm your identity. The audit
  log gives the old and the new address.
- First-run setup saves the certificate address as the Owner's own e-mail.
- The audit log says which names on a route's Allow-list are Groups and which are
  Users.
- A stack can no longer create a volume under a name reserved for Marineris
  (`marineris_` followed by a name without `_`). Volumes that already exist
  keep working.

### Fixed

- Saving the whole file of a stack no longer replaces, without a word, what
  someone else saved meanwhile: nothing is saved, your text is kept and the
  page shows the stored file next to it.
- The Dashboard alert for a failed configuration change opens **Proxy & SSO**.
- In a dialog, the list for choosing Users and Groups is no longer cut off at the
  edge.

## [0.2.4] - 2026-12-22

Security release for stacks. An Administrator could take control of the
server, or of Marineris itself, with a stack: upgrade now if anyone else is
an Administrator of your server. From this version, only the Owner accepts
what can give a stack control of the server, setting by setting.

**Upgrading from 0.2.3:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.2.4` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
`compose.yml` is unchanged. On start:

- **No stack is stopped.** The new rules apply at a stack's next deployment.
- **The Owner opens the Stacks page and accepts each stack marked "to
  accept"** before that. The former "Allow unsafe settings" box is gone, and
  what it allowed is not carried over: check each setting, and the image that
  gets it.
- Stacks marked "refused" keep running and can be started, restarted and
  edited. Their page says what to change. Stopping one removes its containers,
  and it then needs a deployment.
- The Hub title, the brand name and the titles of routes are cleaned of the
  characters that are no longer allowed.

These stacks deployed before and no longer do as they are:

- To accept by the Owner: `annotations`, logging drivers that connect to
  another machine (syslog, gelf...), sysctls that are not the container's own,
  shared mount propagation, a few more capabilities, storage and network
  drivers or options Marineris does not know, and the folder of another stack.
- Refused: `volumes_from`; a service name, container name, hostname or network
  alias that is, or whose first label is, `marineris`, `authelia`, `crowdsec`
  or `marineris-...`; a mount that holds Marineris's data folder or the folder
  of its `compose.yml` (all of `/srv` when Marineris is in `/srv/marineris`,
  for example); a stack named `marineris`; a setting Marineris does not know.

### Security

- The stack policy only knew the settings that are dangerous, and let the
  others through: hooks run before a service, volumes backed by a disk or a
  folder of the host, newer Compose settings. Every setting is now known as
  allowed, unsafe or refused, and an unknown one is refused.
- A stack could use the volumes and the data of Marineris, enter its
  containers, answer to the name of its sign-in on a shared network, or carry
  the name of its Compose project. All of this is now refused, for the Owner
  too, and so are the files Marineris starts from.
- "Allow unsafe settings" was one switch for the whole stack, open to every
  Administrator, and it covered whatever was added later. The Owner now accepts
  each setting with its value, after confirming their identity. One that is
  added or changed, through `.env` too, waits for the Owner again.
- Once a setting is accepted, only the Owner edits, renames or deletes the
  stack, or deletes its volumes. Other Administrators still start, stop,
  restart and deploy it as it is, and update its images. Another stack that
  uses one of its volumes waits for the Owner.
- The Hub title and the brand name, which every User sees and e-mails carry,
  can no longer form a link or an address.

### Added

- **Accepting an unsafe stack**: any Administrator can write and save one; it
  waits for the Owner, who sees the images, the settings, their values and what
  they allow, then accepts and deploys in one go. If the file changed since the
  page showed it, nothing is accepted. Each acceptance is in the audit log.
- **Access to Docker** for apps such as container managers, once the server
  allows it (`/var/run/docker.sock` in `MARINERIS_ALLOWED_BIND_ROOTS`) and the
  Owner accepts it. Such a container controls the whole server: read
  [Access to Docker](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/install.md#6-access-to-docker)
  first.
- The list of stacks marks those to accept and those refused.
- The Proxy & SSO page says how to let someone else manage it.

### Changed

- Settings that cannot work here (`pre_start`, `post_start`, `pre_stop`,
  `provider`, `models`, `credential_spec`) are refused with the reason, instead
  of failing during the deployment.
- On the page of a stack, text you have not saved stays when someone else
  changes the file, with a notice and the stored file next to it.

### Fixed

- The page of a stack fits the width of a phone.
- Only Marineris's own containers are protected from being stopped: a label
  carried by an image no longer counts.

## [0.2.3] - 2026-12-22

Proxy & SSO editing: change how Authelia signs people in, connect an e-mail
server, and add your own Caddy or Authelia configuration without losing it at
the next change. It also fixes security problems of 0.2.2: upgrade soon,
above all if someone else is an Administrator of your server.

**Upgrading from 0.2.2:** check out `v0.2.3` in the source folder (**its
`compose.yml` is required**), set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` in `.env` to the `0.2.3` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
On start:

- The database moves to its new schema by itself. The Authelia settings keep
  the values 0.2.2 had, and there is no Server e-mail and no Override until
  you add one.
- Authelia restarts once. Sessions are kept: nobody is signed out.
- `compose.yml` gives Authelia the password of your e-mail server when there
  is one, and an outbound network to reach it. It also passes
  `MARINERIS_APPS_NETWORK` to Marineris: with a custom apps network and the
  old file, stacks on that network are refused.
- A stack attached to an internal network of Marineris keeps running, but
  cannot be deployed again until it leaves that network. Use the apps network
  to publish a service.

### Security

- An Administrator could act as another User, the Owner included, through a
  route to the Marineris web interface or through a stack attached to
  Marineris's internal networks. Routes to Marineris's own containers are now
  refused, every route drops the identity headers it does not set itself, and
  stacks can no longer join the networks of Marineris, except the apps network.
- Any Administrator could read the Users' password hashes in Authelia's
  configuration history. They are now hidden. If you do not trust every
  Administrator you have had, ask your Users to change their password.
- The logs of the Caddy and Authelia containers are now for the Owner and
  the Proxy & SSO Administrators, because they can quote an Override.
- Authelia's own password change is turned off: it did not follow
  Marineris's rules. Passwords are changed from the Account page.
- The Caddy image is always built with the latest Alpine security updates,
  which fixes CVE-2026-124747 and CVE-2026-38754 in busybox.

### Added

- **Authelia settings** on the **Proxy & SSO** page: how long a session
  lasts, "remember me", the Login ban and the password policy, each within
  safe limits. Invites, Reset links and the Account page follow the same
  password policy.
- **Server e-mail** (optional): Authelia sends its messages through your SMTP
  server, over TLS or STARTTLS only. A button sends a test e-mail to you. The
  password is encrypted and never shown again.
- **Overrides**: your own additions to the generated configuration, kept
  when Marineris generates it again. For Caddy, a list of operations on named
  anchors (add handlers to a site, add a site Marineris does not manage,
  complete the TLS or PKI settings); for Authelia, YAML merged into its file.
  **Preview** shows what would change before you apply. What would weaken the
  sign-in or reach Marineris itself is refused, with the reason.
- **Suspended Overrides**: an Override that no longer fits, for example
  because its site was removed, never blocks another change. Marineris runs
  without it, and a banner on every page says why until it is fixed or
  deleted. The change that finds this out can take 2 to 3 minutes when the
  Override keeps Caddy or Authelia from starting.
- Only the Owner and the Proxy & SSO Administrators can edit all this and
  read an Override; other Administrators only see that there is one. Every
  change is in the audit log.

### Changed

- **Restoring a version** from the configuration history lasts: it brings
  back the Override of that version and, for Authelia, its settings. Routes,
  Users and Groups stay as they are now; change those on their own pages. A
  version made before 0.2.3 is still put back exactly as it was until the
  next change, without the fixes made since: the page warns you first.
- An Invite or a Reset link answers within 45 seconds, and says so when the
  sign-in is still getting ready.

### Fixed

- An apply interrupted halfway (Marineris stopped, power cut) is checked
  again at the next start and undone when Authelia does not run with it,
  instead of being taken for a success.
- A change that could not be recorded in the history is taken back.
- The route form no longer closes when it is opened right after saving
  another route.
- Switching tabs quickly on the Proxy & SSO page no longer shows Caddy's file
  under Authelia.

### Tests

- `scripts/check.sh` fails when a Go test fails; it could report a success.
- Every new value that reaches a generated file has a fuzz test, and the demo
  is checked against the server's own refusals.

## [0.2.2] - 2026-12-13

Route access by Allow-list: open an app to the Users and Groups you choose,
not only to everyone signed in or to the Administrators.

**Upgrading from 0.2.1:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.2.2` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
`compose.yml` is unchanged. On start:

- The database moves to schema version 7 by itself: every
  Administrators-only route becomes **Restricted** with the `admins` Group
  on its Allow-list. Nobody gains or loses access, and Authelia's rules come
  out the same, so it does not restart: nobody is signed out.
- **The Allow-list is the only rule.** Administrators (and the Owner) get no
  implicit access to a Restricted route: they open it only when they are on
  its Allow-list, directly or through a Group. Migrated routes keep the
  `admins` Group, so nothing changes for them; but a new Restricted route
  whose Allow-list does not name `admins` is closed to the Administrators,
  in Authelia and on their Hub.
- API clients: a route's `auth` is `none`, `authelia` or `restricted`; the
  old `admins` value is refused with a field error pointing to `restricted`
  plus an `allow_list` naming the `admins` Group.

### Added

- **Restricted routes.** A route's access is **Public**, **Signed-in** (any
  User, two factors) or **Restricted** to the Users and Groups on its
  **Allow-list** (two factors), for example "the family Group plus Sam".
  Only they get through Authelia and see the app's tile and icon on their
  Hub; everyone else is refused right after the password. The routes list
  and the **Proxy & SSO** page say who may open each route.
- **Allow-lists follow Groups and Users.** Renaming a Group keeps it on
  every Allow-list. Deleting a Group first lists the routes that lose it;
  deleting a User removes them from every Allow-list. A Restricted route
  left with an empty Allow-list refuses everyone and is flagged in the
  routes list until it gets one. Adding someone to a Group, or removing
  them, changes their access on their next request, open sessions included.
- A Group's page and a User's page list the Restricted routes that allow
  them (for a User, directly or through their Groups).
- **A searchable multi-select** wherever the app picks several items: a
  route's Allow-list (Users and Groups told apart), a Group's members, a
  User's Groups and an Invite's Groups. Type to filter, chosen items show as
  removable chips, and it works with the keyboard alone.
- The audit log records access and Allow-list changes (with the old and new
  Allow-lists), and the deletion of a Group or a User with the Allow-lists
  it leaves.

### Changed

- A route's icon choices only offer its own stack: its current icon, its
  service's automatic icon, its stack's icon or one of that stack's
  services, the icon pack, a URL or an upload. A route without a stack gets
  no stack choice, the server refuses a link to another stack, and moving a
  route to another stack's container drops the link to the previous one.
  Links made before this rule are kept until changed.
- The Marineris UI is now called the **Marineris web interface** in the
  pages and messages.
- The online demo shows Restricted routes (Jellyfin for the family Group,
  the NAS for the Administrators and Léa).

### Tests

- The whole-stack browser suite covers a Restricted route: a member opens
  it, a User outside its Allow-list is refused and has no tile, then gets in
  without signing in again once added to the Group.

## [0.2.1] - 2026-12-12

Security fixes: a Reset link always blocks the old password at once, and
patched Go, Caddy and container images.

**Upgrading from 0.2.0:** check out `v0.2.1` in the source folder (its
`compose.yml` updates Valkey, CrowdSec and the socket proxy), set
`MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` in `.env` to the `0.2.1` tags,
then `docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
No database or configuration change: nobody is signed out.

### Security

- A Reset link now always blocks the old password at once. When two changes
  to the users came less than half a second apart (for example a User
  re-enabled, then a Reset link for them), Authelia skipped the second one
  and kept accepting the old password until the next change. Marineris now
  spaces its writes of Authelia's users file by one second.
- Go 1.27.5 and patched dependencies (net/http, http2, OpenTelemetry,
  containerd, x/net, compress); Caddy 2.11.9 on fresh Alpine packages.
- Container images: Valkey 9.2.2, CrowdSec 1.8.3, socket proxy (latest 1.x).

### Fixed

- Pages use the full width left by the sidebar on wide windows (they stopped
  at 1300 px).
- The hub clock shows your local time; its tooltip gives the server's time
  zone. The host name after the date is labelled.
- First-run setup: password managers no longer split the one-time code into
  the hostname field.

## [0.2.0] - 2026-10-29

Users and Groups: the first Phase 2 version. Invite the people you share the
server with; each of them signs in once and sees only their own apps.

**Upgrading from 0.1.10:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.2.0` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
`compose.yml` is unchanged. On start:

- The database moves to schema version 6 by itself: every existing user
  joins the **admins** Group, and the oldest one becomes the **Owner**
  (hand ownership over later from **Users** → the person → **Make Owner**).
- Authelia restarts once to apply its new setting `refresh_interval: always`
  (it re-reads the Users on every request, so a disabled User is out at
  once). Sign-ins are kept in Valkey: nobody is signed out.
- The **Account** card showing Authelia's messages, and the endpoint behind
  it (`GET /api/authelia/notification`), are gone: one-time codes now come
  from Invites and Reset links, without e-mail.

### Added

- **Users and Groups.** One **Owner**, **Administrators** (the built-in
  `admins` Group), **Proxy & SSO Administrators** (`proxy-admins`) and
  Groups of your own, managed from the new **Users** and **Groups** pages.
  Only the Owner manages Administrators and hands ownership over;
  Administrators manage everyone else. A User can be disabled (signed out
  everywhere at once, everything kept), enabled again or deleted.
- **Invites without e-mail.** An Administrator invites someone by Username
  and gets a link (with its QR code) to pass on. The person opens it on the
  sign-in portal's address, chooses a password and sets up an authenticator
  app or a **passkey**; only then does the User exist. Links work once and
  expire; pending Invites are listed and can be revoked.
- **Reset links.** For someone who lost their password or phone: a link
  that resets the password, the second factor or both. The User is signed
  out and blocked until the link is used or revoked.
- **Everyone sees only their apps.** The Hub lists only the routes each
  User may open; people who are not Administrators see the Hub and their
  Account, nothing else, and every Administrator endpoint answers them 403.
  Every endpoint now states who may call it, checked at start-up.

### Changed

- The Marineris UI behind Authelia opens for every signed-in User (it was
  Administrators-only in Authelia); the API decides what each may do there.
  Administrators-only routes stay closed to everyone else.
- API error codes: a disabled User's sign-in and open session are refused
  with `user_disabled` (403), a User blocked by a Reset link with
  `reset_pending` (403).
- New web UI dependency: [uqr](https://github.com/unjs/uqr) 0.1.2 draws the
  QR codes of links in the browser, without any external service.
- The online demo shows the version of its release (it showed 0.1.0).

### Fixed

- A demo browser test opened a route again before its save had finished,
  and failed now and then.

### Tests

- A browser suite on the whole stack (`deploy/demo/demo.sh up`): an Invite
  accepted with an authenticator or a passkey, sign-in through Authelia, a
  non-Administrator's view, a disabled User's open session refused, a Reset
  link. It runs in the CI on every change to the code or the images.

## [0.1.10] - 2026-10-29

Signing in survives configuration changes and restarts.

**Upgrading from 0.1.9:** check out `v0.1.10` in the source folder (its
`compose.yml` adds Valkey), set `MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE`
in `.env` to the `0.1.10` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)). `marineris-init` creates
Valkey's password and data folder: nothing else to do by hand. Everyone signs
in once more after this upgrade, then no longer after restarts.

### Fixed

- **Editing a route signed everyone out.** Authelia kept sign-ins in its
  memory, and every change to its configuration restarts it: creating,
  editing or deleting a protected route, adding a domain, changing the
  public address, upgrading. Its sessions now live in **Valkey**, a small
  session store next to it, saved to disk: signing in survives Authelia's
  restarts, Valkey's own and the server's, until the usual 30 min of
  inactivity or 12 h. Valkey is reachable by Authelia only, with a generated
  password, and runs as hardened as the rest of the stack.

## [0.1.9] - 2026-10-28

Passkeys are added from the UI.

**Upgrading from 0.1.8:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.9` tags, then
`docker compose pull && docker compose up -d`.

### Added

- **Passkeys are added from the UI again.** Behind Authelia, **Account →
  Passkeys** lists your passkeys, adds them and removes them, without the
  Authelia portal and its e-mailed one-time code. The browser goes to the
  sign-in page's address for a moment (a passkey belongs to the address it
  is created on: there, it signs in to every app, the portal and the UI),
  then comes back. Marineris checks the passkey and registers it in Authelia.

### Changed

- **CI: image jobs back on GitHub's runners.** Measured on the first runs:
  the self-hosted runners match GitHub's speed on tests and scans, but image
  builds were slower there (GitHub's build cache is next to GitHub's
  runners), and pull requests waited for a free runner behind them. Image
  builds, publishing and the image tests run on GitHub's runners again; the
  self-hosted runners keep their own Go and npm caches instead of
  downloading GitHub's.

## [0.1.8] - 2026-10-28

Passkeys are added where they sign you in.

**Upgrading from 0.1.7:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.8` tags, then
`docker compose pull && docker compose up -d`. If **Account → Passkeys**
lists passkeys, remove them there and in your password manager, then add
yours from the same card.

### Fixed

- **Passkey sign-in failed with "user not found"** when the passkey had been
  added from **Account** on the public UI: such a passkey belonged to this
  interface only, could not sign in (Authelia does), yet password managers
  offered it on the sign-in page. Behind Authelia, **Account → Passkeys** now
  opens the Authelia portal to add or manage passkeys, and flags the old
  interface-only ones for removal.

### Changed

- **CI runs on the project's self-hosted runner**, except pull requests from
  forks and the integration test, which stay on GitHub's runners (see
  [the runner runbook](docs/runbooks/ci-runner.md)). The jobs no longer need
  sudo, and the security scan's test instance only listens on loopback.

## [0.1.7] - 2026-10-28

The sign-in page carries your branding, and passkey fixes.

**Upgrading from 0.1.6:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.7` tags, then
`docker compose pull && docker compose up -d`. If signing in with a passkey
failed, delete that passkey in your password manager and add it again in the
Authelia portal.

### Changed

- **The Authelia sign-in page shows the brand's logo and favicon** (from
  **Settings → Branding**, or the Marineris ones), and follows changes right
  away. Authelia reads PNG (JPEG and GIF are converted); an SVG or WebP logo
  shows the default one there.

### Fixed

- **Passkey sign-in:** Authelia now requires passkeys to be discoverable,
  which sign-in without a username needs. A passkey saved otherwise was
  refused ("failed to initiate security key sign in").
- **Account:** password managers (such as Proton Pass) no longer offer to fill
  a one-time code into the passkey name field, or into the code of a new
  authenticator.
- **Demo:** `demo.sh down` reminds that passkeys saved for the demo stop
  working once it is deleted.

## [0.1.6] - 2026-10-28

Single sign-on: sign in once, on the Authelia portal or on any protected
route, and the portal, every route and the Marineris UI are open, with your
authenticator code or with a passkey alone.

**Upgrading from 0.1.5:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.6` tags, then
`docker compose pull && docker compose up -d`. Passkeys added in **Account**
on the public UI before now only confirm sensitive actions there: to sign in
with a passkey, add it in the Authelia portal (**Account → Passkeys** links
to it).

### Changed

- **The UI trusts the Authelia sign-in.** When Authelia protects the public
  UI (the default), Marineris opens a session for the user Authelia vouches
  for, so there is no second login page. Signing out of the UI signs out of
  Authelia too. Sensitive actions still ask for a confirmation (password and
  code, or a passkey of the UI). The break-glass listener keeps its own
  login.
- **Passkeys work everywhere.** A passkey added in the Authelia portal signs
  in alone (it is unlocked on the device, which makes it two factors) to the
  portal, every protected route and the UI. Adding it asks for no one-time
  code: the second factor of your sign-in is enough.
- Caddy deletes the `Remote-*` identity headers sent by clients on the UI
  route even when Authelia does not protect it.
- README: the Phase 2 roadmap shows Authelia's messages per user.

## [0.1.5] - 2026-10-28

One account, one authenticator: the Authelia portal accepts the same
authenticator app as Marineris.

**Upgrading from 0.1.4:** this release changes `deploy/compose.yml` (the
socket proxy allows one more folder): check out the new tag, then set
`MARINERIS_IMAGE` and `MARINERIS_CADDY_IMAGE` to the `0.1.5` tags in `.env`
(see the [upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)).
On its first start, Marineris registers each user's authenticator in
Authelia; an authenticator registered in the Authelia portal before is
replaced, and its entry can be deleted from your authenticator app.

### Changed

- **One authenticator for Marineris and the Authelia portal.** Marineris
  registers each user's authenticator (from the first-run setup, or from
  **Account**) in Authelia, so the portal asks for the same code and no longer
  for a device registration confirmed by a one-time e-mail code. Users get
  the same setup whatever their role: the administrator is a user with more
  rights. A new authenticator reaches Authelia right away; one set by
  `marineris admin reset-mfa` within ten minutes, or on restart.
- Account: the *Authelia enrolment codes* card is now *Authelia messages*,
  for the actions that still need a one-time code (e.g. adding a passkey in
  the portal).

### Fixed

- **Routes: any port can be typed.** When a container's image declared
  several ports, the route form only offered those in a list, so an app
  listening on another port could not be published. The port is now a field
  with the declared ports as suggestions.
- **Demo:** the example app listens on port 80, which its image declares,
  instead of 8000, which the route form did not offer.

## [0.1.4] - 2026-10-28

Fixes for running Marineris with Docker Desktop on Windows (WSL 2), and for
the demo.

**Upgrading from 0.1.3:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.4` tags, then
`docker compose pull && docker compose up -d`. Nothing else changes.

### Fixed

- **`deploy/demo/demo.sh up` on Windows (WSL 2).** When Docker Desktop's
  credential helper (`docker-credential-desktop.exe`) cannot run in the WSL
  distribution, every image pull failed with `exec format error`. The demo
  now detects it and pulls its public images without the helper, leaving
  your Docker configuration untouched.
- **`deploy/demo/demo.sh up` with Docker Desktop.** `marineris-init` failed
  with `crowdsec-bouncer.key is not a regular file`: Docker Desktop created
  the missing key as a directory when compose created the CrowdSec
  container. The demo now prepares the data directory before starting the
  stack.
- **Authelia changes failing with Docker Desktop.** Applying Authelia's
  configuration failed with `error while creating mount source path …: file
  exists`, then Authelia could not restart (`error mounting … to rootfs at
  "/config"`). Docker Desktop cannot bind-mount a folder deleted and created
  again at the same path: Marineris now keeps the folder it validates
  Authelia's configuration in, and each demo started with `demo.sh up` gets
  a data folder of its own.
- **Settings: errors show next to the Save button**, instead of at the top
  of the page, out of sight.

## [0.1.3] - 2026-10-28

Icons belong to your apps, not to their routes.

**Upgrading from 0.1.2:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.3` tags, then
`docker compose pull && docker compose up -d`. On its first start,
Marineris moves the icon of each route to a stack's container onto that
service when the service has none, and the route then follows it (routes
whose service already has an icon keep theirs).

### Changed

- **Services and stacks own their icons; routes follow them.** A route to a
  stack's container shows its service's icon automatically, and a route can
  follow the icon of any other stack or service. Changing a service's icon
  changes the icon of every route that follows it. A route stores an icon of
  its own only when you give it one (dashboard-icons name, URL or file), and
  going back to the service's icon is one choice in its Icon menu.
- Services no longer show the icon of the route that publishes them.

### Fixed

- Route icon → "The icon of another stack or service" only offered services
  with an icon of their own stored on the service (jellyfin was missing in
  the demo); every stack and service with an icon is offered.
- Replacing a route's icon lost the app's original icon for good, since it
  only existed in the route.
- Reopening a route right after saving it showed its previous settings.

## [0.1.2] - 2026-10-28

Stacks you can rename, routes that reuse the icons of your stacks, and stack
buttons that say what they do.

**Upgrading from 0.1.1:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.2` tags, then
`docker compose pull && docker compose up -d`.

### Added

- **Rename a stack** (stack page → Rename). A running stack is stopped and
  started again under its new name: its volumes keep their data (their
  current names are written into `compose.yaml`), its service icons follow,
  and routes to its containers are updated to the new container names.
- **Routes can use the icon of a stack or of one of its services** (route →
  Hub → Icon → "Same as a stack or service"). It is preselected when the
  route's container belongs to a stack service that has an icon.
- **Start** button on a stack whose containers are stopped.
- "Changes not applied" badge when `compose.yaml` was saved after the last
  deployment.

### Changed

- Stack buttons follow the stack's state and explain themselves: **Deploy**
  only for a stack that is not deployed; on a running stack it becomes
  **Apply changes** (highlighted when there is something to apply), next to
  Start, Restart, Update images, Stop, Rename and Delete. Every button of
  the stacks list and of the stack page has an icon and a tooltip saying
  exactly what it does (and what it keeps).
- The routes page loads containers and stack icons in parallel.

### Fixed

- Stack page: saving a service no longer clears the form of another service
  picked meanwhile, nor the user's input when the change is refused.

### Security

- Caddy image: `go-jose` 4.1.6 (CVE-2026-116587, denial of service when
  parsing JSON Web Keys with RSA keys), used by the DNS providers and ACME.
  Upgrade from 0.1.1 to get it.

## [0.1.1] - 2026-10-28

Phase 1, continued: a stack editor, branding, administrators-only routes and a
clearer view of the proxy and single sign-on.

**Upgrading from 0.1.0:** in `.env`, set `MARINERIS_IMAGE` and
`MARINERIS_CADDY_IMAGE` to the `0.1.1` tags, then
`docker compose pull && docker compose up -d` (see the
[upgrade runbook](https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md)). The database is
migrated automatically. Note that the public Marineris UI host is now limited
to Authelia's `admins` group, which every existing account belongs to.

### Added

- **Online demo** on GitHub Pages, published with every release: the real web
  UI with sample data and an in-browser backend.
- **Stack page** (Stacks → a stack): every service with its icon, status and
  containers; stack actions (deploy, update images, restart, stop, delete) and
  service actions (start/stop, restart, recreate, update image); tabs for a
  service's logs (with follow), environment, mounts, networks and ports — saved
  into `compose.yaml` with comments and other services kept, checked against
  the policy, optionally recreating the service — and its icon; the
  `compose.yaml`/`.env` editor. The stacks list shows each stack's status and
  the icon of its main service.
- **Service icons**: downloaded once after a deployment from the image name or
  an `io.marineris.icon` label, or set from the UI (name, URL or upload);
  `io.marineris.main: "true"` picks the stack's main service.
- **Administrators-only routes**: a third access policy next to public and
  2FA, enforced by Authelia (group `admins`).
- **Branding from the UI** (Settings → Branding): name, accent colour,
  favicon, header icon and background image.
- **Proxy & SSO** overview: what Caddy serves (address, target, access, rate
  limit, certificate) and Authelia's access rules, portals, sessions and
  accounts, each with a link to the page that changes it.
- Stack page: a **Labels** tab, suggesting the labels Marineris reads
  (`io.marineris.main`, `io.marineris.icon`) with their meaning; a **Mounts**
  tab with typed mounts: a volume (of the stack, another existing Docker
  volume or a new one, declared in the file automatically), an anonymous
  volume or a host folder, and read-only.

### Changed

- The *Configuration* page is now **Proxy & SSO** (Overview, History,
  Generated file): it was easy to confuse with *Settings*.
- Icons: one open-source set ([Lucide](https://lucide.dev), ISC licence),
  single-colour, in the menu, the top bar, the hub and the stack page; the
  account is shown with a user icon and Settings with a cog.
- The public Marineris UI host is restricted to administrators in Authelia
  (it was open to any Authelia account; there are no others yet).
- The hub background covers the whole window (it stopped at the content
  column on wide screens, leaving dark bands).

### Security

- The stack policy refuses the `io.marineris.system` label, which would have
  let a user stack pass for a protected Marineris container.

### Fixed

- The demo banner no longer makes every page scroll.

## [0.1.0] - 2026-10-27

First public version: Phase 1.

### Added

- **First-run setup** on a loopback-only listener (SSH tunnel), protected by a
  one-time setup token; the public listener serves nothing until setup is done.
- **Admin authentication**: argon2id passwords (Authelia-compatible), TOTP with
  replay protection, one-time recovery codes, **passkeys** (passwordless
  WebAuthn login), step-up confirmation for sensitive actions, login
  throttling, hardened `__Host-` session cookies, audit log.
- **Break-glass CLI**: `marineris admin reset-password | reset-mfa |
  remove-passkeys | revoke-sessions | disable-ui-authelia`.
- **DNS profiles** for OVHcloud, Cloudflare, Gandi, Infomaniak and Route 53,
  encrypted at rest, with least-privilege guides and a real TXT-record test.
- **Domains & certificates**: wildcard certificates through DNS-01 per domain
  profile, HTTP-01 fallback, Let's Encrypt staging by default, live
  certificate status.
- **Routes** to containers (automatic port selection, apps network
  attachment), external hosts and static folders/SPAs, with per-route
  Authelia 2FA and rate limits.
- **Containers, volumes, networks** management; system containers protected.
- **Compose stacks** through the Docker Compose SDK with a security policy and
  encrypted `.env`.
- **Safe configuration engine** for Caddy and Authelia: validation with the real
  binaries, encrypted history, health checks and automatic rollback.
- **Authelia** generated configuration with passkey login and 2FA rules.
- **CrowdSec** bouncer in Caddy, per-IP rate limiting.
- **Hardened compose stack**: allow-listing Docker socket proxy, internal
  networks, non-root read-only containers without capabilities.
- **Hub** home page (or the dashboard, see Settings → Home page): app tiles
  with customisable title, subtitle and icon (upload, https URL or a
  dashboard-icons name, downloaded once with SSRF protection and served by
  Marineris), and widgets for server time, CPU, memory, disk, network and
  uptime of the host.
- **Web UI** (Svelte) with a neutral theme, Mars-orange accents and swappable
  branding. Branding assets carry additional terms under AGPL-3.0
  section 7(c) and 7(e): distributed forks use their own name and logo
  (`TRADEMARKS.md`).
- **Local demo** (`deploy/demo/demo.sh`): the whole stack on one computer
  with Docker only, under `*.marineris.localhost`, built from the checkout.
- **CI**: lint (golangci-lint with gosec), unit tests with race detector and
  coverage gate, fuzzing, configuration validation against real Caddy and
  Authelia, Playwright end-to-end tests (incl. passkeys), integration tests on
  the real stack with a test ACME CA, gitleaks, govulncheck, Trivy, CodeQL,
  OWASP ZAP; multi-arch signed images with SBOM and provenance.

[Unreleased]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.7...HEAD
[0.2.7]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.6...v0.2.7
[0.2.6]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.5...v0.2.6
[0.2.5]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.4...v0.2.5
[0.2.4]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.3...v0.2.4
[0.2.3]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/PhotonRing/Marineris-Server/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.10...v0.2.0
[0.1.10]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.9...v0.1.10
[0.1.9]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.8...v0.1.9
[0.1.8]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.7...v0.1.8
[0.1.7]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.6...v0.1.7
[0.1.6]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/PhotonRing/Marineris-Server/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/PhotonRing/Marineris-Server/releases/tag/v0.1.0
