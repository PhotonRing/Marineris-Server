# Installation

## 1. Prerequisites

- Linux server (amd64 or arm64), Docker Engine 28+ with the compose plugin.
- Ports **80/tcp, 443/tcp and 443/udp** open to the internet; SSH for you.
- DNS: an `A`/`AAAA` record for every host you will serve (or a wildcard
  `*.example.com`) pointing to the server.
- Recommended: a host firewall allowing only 22, 80 and 443.

> **Client IPs and IPv6.** Rate limiting and CrowdSec need the real client IP.
> Docker preserves it for IPv4. If clients reach the server over IPv6 while
> containers only have IPv4, Docker's userland proxy replaces the address with
> its own: enable IPv6 in Docker (`"ipv6": true`, `"ip6tables": true` in
> `/etc/docker/daemon.json`) or disable the userland proxy.

## 2. Install

```sh
sudo git clone https://github.com/PhotonRing/Marineris-Server.git /opt/marineris/src
cd /opt/marineris/src/deploy
sudo ./install.sh
```

`install.sh` creates `.env` from `.env.example`, creates the data directory
(`/opt/marineris/data`, owned by UID 65532, mode 0700) and records the group
of the Docker socket. Edit `.env`:

- `MARINERIS_IMAGE` / `MARINERIS_CADDY_IMAGE`: pin a release, e.g.
  `ghcr.io/photonring/marineris:0.2.11` (and verify it, see the release notes).
- `MARINERIS_ALLOWED_BIND_ROOTS`: host folders your stacks may mount
  (default `/srv,/mnt,/media`). Marineris's own data folder and the folder
  of this `compose.yml` stay refused there, and so does a folder that holds one
  of them. For an app that manages Docker, see
  [Access to Docker](#6-access-to-docker).

Start:

```sh
sudo docker compose up -d
sudo docker compose ps          # marineris and authelia report "healthy"
```

## 3. First-run setup (over SSH)

Until setup is complete, Marineris has **no account** and its public side
answers only "setup pending". The setup page is served **only** on the
loopback listener and needs the setup token:

```sh
sudo docker logs marineris 2>&1 | grep setup_token
```

On your computer:

```sh
ssh -L 8081:127.0.0.1:8081 you@your-server
```

Open **http://localhost:8081** (write `localhost`: passkeys do not work on an
IP address) and follow the wizard: token → administrator name → authenticator
app (scan the QR code) → password, Let's Encrypt e-mail (also your own until
you change it in **Users**), optional public UI host → **store the recovery
codes**.

## 4. First configuration

1. **DNS profiles** → *New profile* for each provider account; press **Test**
   with one of its zones. See [OVH token](runbooks/ovh-token.md).
2. **Domains & certificates** → add each domain and choose its profile
   (wildcard on). Domains without a profile use HTTP-01.
3. **Settings** → *Public hostname* of the UI, e.g. `marineris.example.com`
   (must be inside one of your domains). The UI is then behind Authelia,
   whose sign-in opens it.
4. Open the public UI (`https://<public hostname>`): Authelia signs you in
   with the same password and authenticator app (Marineris registers them in
   Authelia), and that one sign-in opens the UI, the portal and every
   protected route. To sign in with a **passkey** everywhere, add it in
   **Account → Passkeys**: the browser goes to the sign-in page's address for
   a moment (a passkey belongs to the address it is created on), then comes
   back.
5. **Routes** → publish applications.
6. When certificates show as *staging* everywhere and everything works,
   **Settings → untick "staging"**. Production certificates replace them.
7. Optional: let your apps sign people in through Marineris, in **OIDC clients**.
   See [Single sign-on for your apps](oidc-clients.md).
8. Optional: in **CrowdSec**, trust your own address so that it is never banned,
   and choose whether detected attacks are shared with CrowdSec (they are by
   default). See [The shield](crowdsec.md).
9. Optional: in **Settings → Updates**, choose your time zone and when Marineris
   looks for newer images of your apps (04:00 UTC until you do). Nothing is
   installed by itself unless you choose it. See [Updates of your apps](updates.md).

## 5. Day-to-day

- How the server and your apps are doing: [Monitoring](monitoring.md).
- Where your apps keep their files, and how they use your NAS: [Storage of your stacks](storage.md).
- New versions of your apps: [Updates of your apps](updates.md).
- New versions of Marineris, which the Status dashboard announces:
  [upgrade runbook](runbooks/upgrade.md).
- Backups (until Phase 3 automates them): [backup and restore](runbooks/backup-restore.md).
- If anything goes wrong: [rollback](runbooks/rollback.md),
  [break-glass](runbooks/break-glass.md), [locked out](runbooks/lockout.md).

## 6. Access to Docker

Some apps, such as container managers, ask for the Docker socket (a mount of
`/var/run/docker.sock`, or `use_api_socket: true`). **A container that has it
controls the whole server, Marineris included**: it can read every file and
secret, start a container with any right and change or remove the others.
Mounting it read-only (`:ro`) changes nothing to that. No stack gets it until
two things are done:

1. The server allows it. In `.env`, add the socket to the folders already
   there, without spaces, then start again:

   ```sh
   MARINERIS_ALLOWED_BIND_ROOTS=/srv,/mnt,/media,/var/run/docker.sock
   ```

   ```sh
   cd /opt/marineris/src/deploy
   sudo docker compose up -d
   ```

   Marineris gives this line, with your own folders, when it refuses such a
   stack. It opens the socket only, no folder around it.
2. The Owner accepts it for each stack that asks, as for any unsafe setting.

Only `/var/run/docker.sock` is accepted: write that path, even if your system
also has the socket elsewhere (`/run/docker.sock`). Marineris gives the
container no registry credentials with `use_api_socket`.

Without this line the socket proxy also refuses the socket, whatever a stack
says. With it, that second barrier is gone for the socket: only the Owner's
acceptance is left. Remove the path and run `docker compose up -d` again when
no stack needs it any more; containers already created keep their access until
their stack is stopped or deleted.
