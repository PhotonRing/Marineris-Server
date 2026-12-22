# Configuration rollback

Marineris already rolls back automatically when a new configuration fails to
load or fails its health check (the failed attempt is listed as *failed* or
*rolled back* in **Proxy & SSO** → **History**). Use this runbook when a change was applied
successfully but does something you did not want.

1. **Proxy & SSO** → choose *Caddy* or *Authelia* → **History**.
2. Find the last good version (*superseded*), press **View** to check it, then
   **Restore** (asks you to confirm your identity).
3. The restored version is applied through the same validate → apply →
   health-check cycle.

What comes back is what that version was made with on the **Proxy & SSO** page:
the Caddy Override for a *Caddy* version; the Authelia settings (sessions,
Login ban, passwords) and the Authelia Override for an *Authelia* version. It
lasts: the next change keeps it. An Override that was suspended in that version
comes back suspended. A version made without an Override removes the current
one; to get it back, restore the version that had it.

Everything else stays as it is now: routes, domains, Users, Groups, OIDC
clients, the Server e-mail, the general settings and whether CrowdSec is on. Fix those in their own pages.

If today's rules, Authelia or Caddy refuse the version (for example its Override
targets a site that is gone), nothing changes and the page says why.

**Versions made before 0.2.3** do not record what they were made with. Their
file is put back as it was, except the Users' e-mail addresses and the OIDC
clients, which stay the present ones. The next change replaces it. Until then:

- a *Caddy* version has the routes of that time, and not the security fixes made
  since;
- an *Authelia* version has the access rules and Users of that time: someone
  disabled or removed since could sign in again.

Use one only to get out of trouble, then press **Re-apply now**.

From the command line (UI unreachable): use [break-glass](break-glass.md).

**Verify:** the restored version is now *applied* at the top of the history and
the affected sites answer as expected.
