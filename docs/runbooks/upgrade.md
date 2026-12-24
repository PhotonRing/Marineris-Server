# Upgrade

This is about Marineris itself. For your apps, see [Updates of your apps](../updates.md).
The Status dashboard announces a new version, once a day at most; Marineris never installs it by
itself.

In the commands below, replace `X.Y.Z` with the version you want.

1. Read the [release notes](https://github.com/PhotonRing/Marineris-Server/releases)
   of every version since yours: they list the changes, what to do before or
   after, and the signed digests.
2. Verify the images (command in the release notes), e.g.:
   ```sh
   cosign verify ghcr.io/photonring/marineris:X.Y.Z \
     --certificate-identity 'https://github.com/PhotonRing/Marineris-Server/.github/workflows/release.yml@refs/heads/main' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com
   ```
3. [Back up](backup-restore.md) the data directory.
4. Update the source, **which brings the `compose.yml` of that version**, and the
   image tags:
   ```sh
   cd /opt/marineris/src && sudo git fetch --tags && sudo git checkout vX.Y.Z
   cd deploy && sudo nano .env      # MARINERIS_IMAGE / MARINERIS_CADDY_IMAGE
   sudo docker compose pull && sudo docker compose up -d
   ```
   Do not change the image tags alone: a new version may need its own
   `compose.yml`. If you keep that file elsewhere, copy the new one over it.
   **0.2.8 needs its own**: with an older one, every update of your apps is refused.
5. Database migrations run automatically; a binary refuses to start on a
   database newer than itself (downgrades need the backup).

**Verify:** `docker compose ps` all healthy, the **Status dashboard** shows the new
version, **Proxy & SSO** → **History** shows a successful *startup* apply. Neither the
Status dashboard nor the **Stacks** page says that `compose.yml` is older than this version of
Marineris. If one does, step 4 was not complete: replace the file, run
`sudo docker compose up -d` in its folder, then reload the page.
