# Backup and restore

Automated restic backups arrive in Phase 3. Until then, back up these items:

| Item | Location | Notes |
|---|---|---|
| Marineris data | `/opt/marineris/data` (`MARINERIS_DATA`) | database, **master key**, secrets, stacks, Authelia files, Trusted addresses, the choice about sharing detected attacks |
| Measurements | `measurements.db` and the files whose names start with it, in the Marineris data | optional: the graphs of the last 90 days, and nothing else. Marineris starts with an empty history without them |
| Caddy data | volume `marineris_caddy-data` | certificates and ACME account (re-issued automatically if lost) |
| CrowdSec | volumes `marineris_crowdsec-db`, `marineris_crowdsec-config` | optional: Bans, Detections, allowlists made with `cscli`, your own changes to CrowdSec's configuration |
| Your apps | their volumes / bind mounts | also before [an update of an app](../updates.md#what-comes-back-and-what-does-not) that matters: its previous image can come back, its data cannot |

The master key and the database belong together: one without the other cannot
decrypt the stored credentials. Store backups encrypted.

## Backup

```sh
cd /opt/marineris/src/deploy
sudo docker compose stop marineris        # consistent SQLite snapshot
sudo tar -C / -czf /root/marineris-data-$(date +%F).tgz opt/marineris/data
sudo docker compose start marineris
```

To leave the [measurements](../monitoring.md#what-it-costs) out, use this line instead of
the second one:

```sh
sudo tar -C / --exclude='opt/marineris/data/measurements.db*' -czf /root/marineris-data-$(date +%F).tgz opt/marineris/data
```

## Restore

```sh
cd /opt/marineris/src/deploy
sudo docker compose down
sudo rm -rf /opt/marineris/data
sudo tar -C / -xzf /root/marineris-data-YYYY-MM-DD.tgz
sudo docker compose up -d
```

Without its volumes, CrowdSec starts again with no Ban of its own, and receives
the Community list within two hours. Trusted addresses and the choice about
sharing come back with the Marineris data.

**Verify:** log in, check **Proxy & SSO** → **History** (a startup apply is recorded) and
the **Certificates** page, and that **CrowdSec** shows your Trusted addresses as
"applied".
