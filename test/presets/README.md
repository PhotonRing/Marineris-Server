# Trying the OIDC presets with the real apps

`run.sh` starts the real Marineris stack with a test ACME CA, then, for Grafana,
Paperless-ngx, Forgejo, Gitea and Vaultwarden: creates the client from its preset
in the page, deploys the app as a stack with only the values the page shows (plus
the test CA), and signs Users in with a browser. One is off the Allow-list, one
has no e-mail, one already has an account in the app.

Run it by hand before a release that changes `internal/api/oidc_presets.json`, or to
move a preset to a new version of its app. The CI does not run it: it downloads
the apps, and a new version may change their pages.

- Needs Docker: it runs in one of its own (`docs/testing.md`), and brings `out/` back.
  With `DIRECT=1`, it also needs Go and Node.js, takes the names of a real installation
  and refuses to start next to one.
- A trial fails when someone who should sign in cannot, or the reverse. Read its
  log and look at the screenshots in `out/` too: they show what the app does
  with accounts, roles and e-mails.
- One app only: `run.sh vaultwarden`. Step by step, on this computer's Docker: `./stack.sh up`, `node setup.mjs`, then for example
  `node gitforge.mjs gitea admins`, and `./stack.sh down`. After a change to a
  preset, `./stack.sh update` rebuilds Marineris and keeps its data.

Nextcloud, Immich, Jellyfin and Home Assistant are set up in their own pages,
three of them through a plugin: they were tried step by step for 0.2.5, and have
no script here.
