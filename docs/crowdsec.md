# The shield: CrowdSec

CrowdSec reads the access log of your routes, recognises addresses that attack
them and bans them. It works from the first start, with nothing to set. The
**CrowdSec** page (in the Edge section of the menu, for Administrators) shows
what it does and lets you correct it.

- [Before you start](#before-you-start)
- [Bans](#bans)
- [Detections](#detections)
- [Trusted addresses](#trusted-addresses)
- [The Community list](#the-community-list)
- [Sharing detected attacks](#sharing-detected-attacks)
- [Turning CrowdSec off](#turning-crowdsec-off)
- [What a banned visitor sees](#what-a-banned-visitor-sees)
- [When CrowdSec does not answer](#when-crowdsec-does-not-answer)
- [Troubleshooting](#troubleshooting)

## Before you start

**Use the `compose.yml` of version 0.2.6 or later.** With an older one, Bans are
enforced as before and CrowdSec can be turned on and off, but the rest of the
page only says what to update. See [Upgrade](runbooks/upgrade.md).

CrowdSec needs the real address of your visitors. If Detections or the access
log show a private one, read the note on IPv6 in
[Installation](install.md#1-prerequisites).

## Bans

A **Ban** refuses an address, or a range of addresses, for a set time: on every
route, the sign-in page and the Marineris web interface. One comes from:

- a **Detection**: CrowdSec bans the address, for 4 hours unless you changed its
  own configuration;
- an **Administrator**: **Ban an address**, for 4 hours to 1 year, with an
  optional reason that the visitor never sees;
- the **command line** of CrowdSec (`cscli`) on the server;
- the **Community list**, which the list of Bans leaves out.

**Is this address banned?** covers all of them, and the ranges around the
address. It says who banned it, why and until when.

**Lift** ends every Ban of that address or range. If a banned range still covers
the address, the page names it and lifts it only if you ask, since that lets in
every address of the range. The Detections are kept.

A Ban or a lift can take 15 seconds to reach Caddy.

Marineris refuses to ban your current address, private and other special
addresses, a Trusted address, one that CrowdSec's own allowlists hold, and a
range wider than a /16 (a /32 for IPv6). It says which one was met.

A Ban is not a **Login ban**, which blocks a Username after too many wrong
passwords and is set on the **Proxy & SSO** page.

## Detections

A **Detection** is suspicious behaviour that CrowdSec recognised, such as many
requests for pages that do not exist, whether or not a Ban followed. The list
gives the address, its country and network when known, what it did and the route
it aimed at. **Open** shows the requests that CrowdSec kept, often only some of
them, and lets you ban, lift or trust the address from there.

CrowdSec reads Caddy's access log only: it does not see SSH, nor what happens
inside your apps. It keeps Detections 7 days at most.

## Trusted addresses

A **Trusted address**, or range, is never banned: your home, or a service that
monitors your sites. Adding one asks you to confirm your identity.

- **Use my current address** proposes the address you come from for 30 days,
  because your provider may give it to someone else later. For IPv6, it proposes
  the /64 around it. It cannot be used through the SSH tunnel, where Marineris
  does not see your public address.
- Trusting an address **lifts the Bans that cover it, a banned range whole**. The
  form names those of this server before you save.
- The list says **waiting** until CrowdSec has applied the address, a few seconds
  later. Caddy can then need 15 more seconds.

Being trusted only avoids Bans. **The rate limits, the sign-in and the Login ban
still apply.** CrowdSec also reports nothing about a Trusted address: whatever it
does, there are no Detections.

Addresses trusted with `cscli` are listed as "Managed outside Marineris", which
never changes them. Leave alone the allowlist named `marineris`: it follows this
page.

## The Community list

CrowdSec sends every server a list of addresses reported by its users, several
thousand of them, and Marineris bans them too. A new server receives it within
its first two hours, so a count of 0 is normal until then.

You cannot lift a Ban of this list: the address would be banned again with the
next one. Make it a Trusted address instead.

## Sharing detected attacks

CrowdSec builds the Community list from what servers report. **Share detected
attacks with CrowdSec** is on unless you turn it off.

| | Sharing on | Sharing off |
|---|---|---|
| Each attack detected here: the attacker's address, what they did and when | sent | not sent |
| Bans made by hand, on the page or with `cscli`, and their reason | not sent | not sent |
| Usage figures, such as CrowdSec's version | sent | sent |
| The Community list | received | received, perhaps a shorter one |

Changing it restarts CrowdSec. The Bans in force stay enforced meanwhile, and
your choice holds even if CrowdSec's volumes are lost.

If you had already turned sharing off in CrowdSec's own `config.yaml.local`, it
stays off, but the page shows it as on until you choose there. Untick the box to
make the two agree.

## Turning CrowdSec off

**Turn off** asks you to confirm your identity, then lets every banned address
in, those of the Community list included. CrowdSec goes on recording Detections
and Bans, and the page says that Bans are not enforced. The rate limits, the
sign-in and the Login ban still apply.

## What a banned visitor sees

A short page: they are temporarily blocked, they can contact the administrator,
and their address, to pass on to you. It says neither why nor for how long. It
works even while Marineris is stopped.

When someone sends you their address, search for it in **Bans**, then lift the
Ban or trust the address.

## When CrowdSec does not answer

Your routes keep working, and the CrowdSec page says what is wrong. After two minutes, an
Alert opens too, unless CrowdSec is turned off. Meanwhile:

- Caddy keeps refusing the addresses it knows are banned. **If Caddy restarts, it
  lets everyone in until CrowdSec is back.**
- Bans cannot be seen, made or lifted, and Detections cannot be seen.
- Trusted addresses and the choice about sharing are saved, and applied when
  CrowdSec is back.

## Troubleshooting

| What you see | What to do |
|---|---|
| You are banned yourself | Open Marineris through the SSH tunnel ([break-glass access](runbooks/break-glass.md)): Bans do not apply there. Lift the Ban, then trust your address |
| "CrowdSec does not answer" | On the server, see `docker ps -a` and `docker logs marineris-crowdsec`, then `docker restart marineris-crowdsec` |
| "CrowdSec refuses Marineris's account" | `docker restart marineris-crowdsec`: it registers the account again when it starts |
| "Update compose.yml to use this page" | Follow step 4 of the [upgrade runbook](runbooks/upgrade.md) |
| A Trusted address keeps waiting | See `docker logs marineris-crowdsec`: it tries again every few seconds |
| CrowdSec keeps restarting and its log says that "the choice about sharing detected attacks could not be set" | `config.yaml.local`, in the volume `marineris_crowdsec-config`, is not valid YAML: correct it. CrowdSec does not start while it cannot respect your choice |
| A banned address still gets in | Wait 15 seconds, then check on the page that CrowdSec is on. The address in the access log may also not be the visitor's: see [Before you start](#before-you-start) |
| An address is refused but is not in the list of Bans | Search for it: the Community list may hold it. So may a decision of another kind made with `cscli`, such as a captcha, which refuses the address too: end it with `cscli` |
