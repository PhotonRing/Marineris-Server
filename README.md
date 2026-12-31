<p align="center">
  <img src="branding/logo-full.svg" alt="Marineris" width="180">
</p>

<h1 align="center">Marineris</h1>

<p align="center">
  A self-hosted server platform for an internet-facing machine: containers and
  compose stacks, reverse proxy with automatic multi-domain TLS, single sign-on
  with 2FA and passkeys, and a shield — all managed from one UI, secure by default.
</p>

> **Status: Phase 2 finished (pre-release).** Containers, stacks, routes, multi-domain
> certificates with DNS profiles, first-run setup, authentication and, since
> 0.2.0, **users and groups** (invites and reset links without e-mail) and,
> since 0.2.2, **per-route access** by user and group, since 0.2.3, **Proxy &
> SSO editing**, since 0.2.5, **single sign-on for your apps** (OIDC clients),
> since 0.2.6, **the CrowdSec page** (Bans, Detections, Trusted addresses),
> since 0.2.7, **the Hub for people who are not signed in**, since 0.2.8,
> **updates of your apps**, since 0.2.9, **measurements and the Status
> dashboard**, since 0.2.10, **Alerts** by e-mail and webhook, since
> 0.2.11, **live logs** and, since 0.2.12, **the folders of your NAS** and other
> mount options are implemented. Backups, web terminal, marketplace and disk
> manager come next (see [Roadmap](#roadmap)).

<p align="center">
  <img src="docs/images/hub.webp" alt="The Marineris hub: server widgets and app tiles over the Mars background" width="900">
</p>

## Features

- **Users and Groups.** Share the server: one **Owner**, **Administrators**,
  and Groups of your own. Invite someone with a link (and its QR code) that
  works without an e-mail server: they choose a password and set up an
  authenticator app or a passkey on the sign-in page. **Reset links** for a
  lost password or phone; disable a User and they are signed out everywhere
  at once. People who are not Administrators see only the apps they may open
  and their Account.
- **Hub.** A home page listing your apps as tiles (icon, name, subtitle — all
  customisable) with live widgets: server time, CPU, memory, disk, network and
  uptime. The Status dashboard can be the home page instead. If you choose to,
  people who are not signed in see it too, with only the public apps you decide
  to show to everyone and a **Sign in** button.
- **Your branding.** Name, accent colour, favicon, header icon and background,
  changed from Settings → Branding (the login page uses them too).
- **One source of truth.** Marineris generates and applies the configuration of
  Caddy and Authelia from its own database. Every change is validated (by the
  real `caddy` and `authelia` binaries), snapshotted, applied, health-checked and
  **rolled back automatically** on failure. The **Proxy & SSO** page explains
  in plain terms what they do (sites, access, certificates, Authelia's access
  rules and sessions), with the full, encrypted history (one-click restore) and
  the generated files. Set session lifetimes, the login ban, the password
  policy and an e-mail server there, and add your own Caddy or Authelia
  configuration as **Overrides**, kept when the rest is generated again.
- **Containers & stacks.** List, start, stop, restart, live logs and details;
  docker-compose stacks (Docker Compose SDK) with a **security policy**: every
  Compose setting is allowed, unsafe (`privileged`, host namespaces, dangerous
  capabilities, devices, GPUs...) or refused (host-system mounts, any setting
  Marineris does not know). Unsafe ones are deployed only once the Owner has
  accepted each of them; the Docker socket also has to be [allowed on the
  server](docs/install.md#6-access-to-docker).
  Each stack has its own page: the status and icon of every service; start,
  stop, restart, recreate or update one service or the whole stack; tabs to
  read a service's logs and edit its image, environment, mounts, networks,
  ports and labels (with suggestions for the Marineris labels), all written back to `compose.yaml` and checked against the policy;
  or edit the whole file. Stacks can be renamed, keeping their data. Icons are picked automatically from the image name
  ([dashboard-icons](https://github.com/homarr-labs/dashboard-icons)), or set
  with an `io.marineris.icon` label or from the UI; the stack takes the icon
  of its main service (`io.marineris.main: "true"`, else the one published by
  a route, else the first one). Routes follow the icon of their service (or
  of any other stack or service), unless you give them one of their own.
- **Storage.** Give an app a volume, one folder of a volume, a folder of the server (with the
  disks mounted there later, if you want) or a folder in memory. **Use the folders of your NAS**
  through NFS or SMB from a form, without mounting anything on the server: the password is
  encrypted at rest, and a share that fails says why in plain words. An ordinary volume is
  never deleted to apply a change. See [Storage of your stacks](docs/storage.md).
- **Monitoring.** Graphs of the server (processor, memory, network, disks) and of every
  container, over 1 hour to 90 days, without anything to install. The **Status
  dashboard** shows first what is wrong, then which services use the most, the
  certificates and CrowdSec. See [Monitoring](docs/monitoring.md).
- **Alerts.** Told when a service stops by itself, restarts in a loop or is unhealthy, when a
  disk or the memory is nearly full, when a certificate is not renewed, when a part of Marineris
  is down or an Automatic update failed: on a bell at the top of every page, by e-mail, and to
  **ntfy, Gotify, Discord** or your own program (webhooks). A stop you asked for opens nothing.
  Choose what opens an Alert and where the critical ones and the warnings go, mute one, and look
  back over 90 days. A **Heartbeat** lets an outside service warn you when the whole server is
  down. See [Alerts](docs/monitoring.md#alerts-what-opens-each-one-and-what-to-do).
- **Live logs.** What a container, a service or a whole stack writes, as it writes it, merged
  by time. Filter, pause, go back up to 5,000 lines, keep the app's colours, and go on by
  itself when a container restarts or is replaced. Download the whole log of a container. An
  Alert about a service leads straight to them. See
  [Reading the logs](docs/monitoring.md#reading-the-logs-of-your-apps).
- **Updates of your apps.** Once a day, Marineris looks for newer images and shows
  "Update available". One button updates a service or a whole stack, recreating
  only what changed. If the new version does not start properly, **the previous
  image comes back by itself** (the image, not the data), and you can also return to it later.
  Let Marineris update the services you choose at night, or none: it is off by
  default. New versions of Marineris are announced, never installed by
  themselves. See [Updates of your apps](docs/updates.md).
- **Routes.** Pick a container (its port is selected automatically), an external
  host (LAN appliance, other server) or a static folder / single-page app.
  Per-route access — **Public**, **Signed-in** (any User, Authelia 2FA) or
  **Restricted** to the Users and Groups on the route's Allow-list (Authelia 2FA) —
  who sees the app on the Hub, and rate limits.
- **Single sign-on for your apps.** Apps that speak OpenID Connect, such as
  Nextcloud, Immich or Grafana, sign people in through Marineris: one password
  and one second factor. Presets fill in the settings and show what to paste into
  the app. Open each app to every User or only to the Users and Groups you
  choose; someone who loses access is refused at their next sign-in.
  See [OIDC clients](docs/oidc-clients.md).
- **Multi-domain TLS.** Let's Encrypt with **wildcard certificates through
  DNS-01** by default, or HTTP-01. **DNS credential profiles** for OVHcloud,
  Cloudflare, Gandi, Infomaniak and Route 53 — e.g. *OVH personal*, *OVH
  friend* — each with a **Test** button that creates, reads back and deletes a
  real TXT record. Live certificate status. Staging CA by default.
- **Authentication.** One account and **one sign-in** for the portal, every
  protected route and the UI: Authelia signs in (password + TOTP, or a
  **passkey** alone), and the UI trusts that sign-in. Marineris registers each
  user's authenticator in Authelia, and passkeys are added from the UI's
  **Account** page, so no e-mail server is needed. One-time
  recovery codes, step-up confirmation for sensitive actions, and a
  break-glass login of its own on the local listener.
- **Shield.** CrowdSec bans the addresses that attack your routes, and those its
  community reports. See who is banned and why, lift a Ban, ban an address, and
  trust your own so that it never is. A banned visitor gets a page that says what
  to do. You choose whether the attacks detected here are shared with CrowdSec.
  Rate limits per address. See [The shield](docs/crowdsec.md).
- **Secure by default.** No default passwords; the admin is locked until
  first-run setup, which is only reachable through an SSH tunnel and needs a
  one-time token from the server. Docker only through an allow-listing socket
  proxy. Every container non-root, read-only, all capabilities dropped.
  Break-glass access over SSH.

## Online demo

**[Try the web UI in your browser](https://photonring.github.io/Marineris-Server/)**:
the real interface with sample data, answered by your browser itself (nothing
is sent anywhere, changes are lost when you reload). It is published with
every release.

## Try it on your computer

The whole stack (Marineris, Caddy, Authelia and its session store, CrowdSec,
socket proxy) runs on a Linux computer or Windows with WSL 2, with Docker as the only requirement.
It builds the images from your checkout, so it also tests unreleased changes:

```sh
git clone https://github.com/PhotonRing/Marineris-Server.git && cd Marineris-Server
deploy/demo/demo.sh up      # prints the setup token and what to do next
deploy/demo/demo.sh down    # stops it and deletes everything it created
```

Apps are published under `*.marineris.localhost`, which every browser
resolves to your own computer; certificates come from Caddy's local CA (the
browser warns once per site). Nothing listens on your network.

## Quick start

Requirements: a Linux server with Docker Engine 28+ and the compose plugin,
ports 80 and 443 reachable from the internet, DNS records of your domains
pointing to the server.

```sh
git clone https://github.com/PhotonRing/Marineris-Server.git /opt/marineris/src
cd /opt/marineris/src/deploy
sudo ./install.sh          # creates /opt/marineris/data and .env
# edit .env: pin MARINERIS_IMAGE / MARINERIS_CADDY_IMAGE to a release tag
sudo docker compose up -d
sudo docker logs marineris 2>&1 | grep setup_token
```

From **your computer**, open an SSH tunnel and finish the setup in the browser:

```sh
ssh -L 8081:127.0.0.1:8081 you@your-server
# then open http://localhost:8081   (use "localhost", not 127.0.0.1, for passkeys)
```

Then, in the UI:

1. **DNS profiles** → create one per provider account and press **Test**
   ([OVH token guide](docs/runbooks/ovh-token.md)).
2. **Domains** → add your domains and attach a profile (wildcard certificate).
3. **Settings** → set the public UI host (e.g. `marineris.example.com`); once
   everything works, switch from the **staging** CA to production.
4. **Routes** → publish your apps.

Full guide: [docs/install.md](docs/install.md).

## Documentation

- [Installation](docs/install.md)
- [Single sign-on for your apps](docs/oidc-clients.md) (OIDC clients)
- [Updates of your apps](docs/updates.md) (what is checked, what comes back, Automatic updates)
- [Storage of your stacks](docs/storage.md) (which mount for which need, NFS and SMB shares of a NAS)
- [Monitoring](docs/monitoring.md) (what is measured, how to read it, Alerts, webhooks, Heartbeat, other disks)
- [The shield](docs/crowdsec.md) (CrowdSec: Bans, Detections, Trusted addresses)
- [Architecture](docs/architecture.md) and [threat model](docs/threat-model.md)
- [Testing strategy](docs/testing.md)
- Runbooks: [break-glass access](docs/runbooks/break-glass.md) ·
  [locked out](docs/runbooks/lockout.md) ·
  [configuration rollback](docs/runbooks/rollback.md) ·
  [certificate problems](docs/runbooks/certificates.md) ·
  [OVH token](docs/runbooks/ovh-token.md) ·
  [backup and restore](docs/runbooks/backup-restore.md) ·
  [upgrade](docs/runbooks/upgrade.md)
- [Branding](branding/README.md) · [Name and logo policy](TRADEMARKS.md) ·
  [Security policy](SECURITY.md) ·
  [Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md)

## Roadmap

| Phase | Scope |
|---|---|
| 1 ✅ | Repository, CI, compose stack, first-run setup, containers/stacks (stack page with per-service status, actions, editing of mounts, labels and more, icons), routes (public, 2FA or admins only), multi-domain certificates with DNS profiles, passkeys, branding from the UI, Proxy & SSO overview |
| 2 ✅ | In this order: **users and groups** ✅ 0.2.0 (an Owner, administrators, invites and reset links that work without e-mail, users who only see the hub and their account); **per-route access** ✅ 0.2.2 by user and group (Restricted routes with an Allow-list of Users and Groups); **Proxy & SSO editing** ✅ 0.2.3 for the Owner and the administrators they delegate it to: Authelia settings from the UI (session lifetimes, login ban, password policy, optional e-mail notifier) and raw Caddy/Authelia edits kept across regenerations (validated overrides); **OIDC clients** ✅ 0.2.5 (apps sign their users in through Marineris, with presets, Restricted or open to any User); **CrowdSec UI** ✅ 0.2.6 (Bans, Detections, Trusted addresses, sharing); **Hub for Visitors** ✅ 0.2.7 (people who are not signed in see the public apps you choose, off by default); **stack updates** ✅ 0.2.8 (a daily check, an Update button for one service or the whole stack, the previous image back when the new one does not start properly, Automatic updates for the services you choose, news of Marineris's own versions); **measurements and the Status dashboard** ✅ 0.2.9 (90 days of graphs of the server and of every service, collected by Marineris itself, the services using the most, problems apart from advice); **Alerts** ✅ 0.2.10 about stopped services, full disks and late certificates, in the UI, by e-mail or by webhook (ntfy, Gotify, Discord), and a Heartbeat for the server itself; **live logs** ✅ 0.2.11 (one container, a service or a whole stack merged by time, with a filter, colours and a download); **mount options** ✅ 0.2.12 (Network shares over NFS and SMB, folders in memory, disks mounted later, sub-folders of volumes) |
| 3 | Backups (restic); **web terminal** inside containers (the stack page's Terminal tab: needs Docker `exec` through the socket proxy, with audit and step-up); stacks built from a Git repository or Dockerfile ("rebuild"); marketplace (Cosmos-compatible catalogs, compose templates, app icons); hub bookmarks to external sites |
| 4 | Disk manager: SMART, mdadm RAID (incl. RAID10), privileged helper with a fixed command set |
| After 1.0.0 | First: a **Test button for network shares** (NFS, SMB), which tries the share before the stack is saved, so that a typing mistake does not stop an app that works |

## License

The code is licensed under the
[GNU Affero General Public License v3.0](LICENSE). If you run a modified
version as a network service, you must offer its source to its users.

The branding assets in [`branding/`](branding/) are under the same licence
with [additional terms](branding/LICENSE) (AGPL-3.0 section 7(c) and 7(e)):
forks that are distributed or offered over a network use their own name and
logo. See the [name and logo policy](TRADEMARKS.md).

The interface icons are [Lucide](https://lucide.dev) (ISC licence,
© Lucide Contributors); app icons are downloaded from
[dashboard-icons](https://github.com/homarr-labs/dashboard-icons) (Apache-2.0).
