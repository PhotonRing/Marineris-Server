# Glossary

## People and access

**User**:
A person who can sign in, to the apps behind routes and to Marineris itself. There is one kind of User: what one may do depends only on the Groups they belong to.
_Avoid_: account, Authelia user, Marineris account

**Visitor**:
A person who is not signed in, whether or not they are a User. Someone who has given only their password is still one. A Visitor reaches the Public routes and, when it is open to them, the Hub.
_Avoid_: guest, anonymous user

**Administrator**:
A User who is a member of the `admins` Group. Administrators manage the server; other Users only see the Hub and their Account.
_Avoid_: admin role

**Owner**:
The one Administrator who holds the server: the User created at first-run setup, until they hand ownership to another Administrator. No one else can change, disable, delete or reset the Owner, and only the Owner makes Users Administrators or Proxy & SSO Administrators, or stops them being one. Only the Owner accepts an Unsafe stack, and adds or changes a Webhook on the local network.
_Avoid_: super user, root, super admin

**Proxy & SSO Administrator**:
An Administrator the Owner has also put in the built-in `proxy-admins` Group, allowing them to change the Proxy & SSO settings and Overrides that are otherwise the Owner's alone. Stopping being an Administrator ends it too.
_Avoid_: backend admin, SSO admin

**Group**:
A named set of Users, created by Administrators. A User may belong to several Groups; a Group never contains other Groups. The built-in `admins` and `proxy-admins` Groups cannot be deleted; `admins` always keeps at least one member.
_Avoid_: role, team

**Invite**:
A one-time link, valid for a limited time, that an Administrator creates for a new User; the invited person chooses their own password and second factor through it. Users cannot sign up or request an Invite themselves.
_Avoid_: registration, sign-up

**Reset link**:
A one-time link, valid for a limited time, that an Administrator creates for an existing User who lost their password, their second factor or both; the User sets new ones through it, and is signed out everywhere. It is how Users get back in when e-mail is not set up.
_Avoid_: password reset e-mail, recovery link

**Username**:
The name a User signs in with. It never changes once the User exists; the **display name** shown everywhere else can.

**Disabled User**:
A User who can no longer sign in, kept with everything they had so an Administrator can enable them again. Deleting a User, unlike disabling them, removes them for good.
_Avoid_: locked (a Stack is, see Unsafe stack), suspended, banned

**Account**:
The part of Marineris where a User manages their own password, second factor and passkeys. Every User has access to it.
_Avoid_: profile, settings

**Marineris web interface**:
The host serving the Hub and the Account to every User, and the settings to Administrators. Visitors get nothing from it but the Hub, once it is open to them.
_Avoid_: Marineris UI, dashboard

**Hub**:
The home page listing the apps as tiles. Every User has access to it and sees only the apps they may open, except those hidden from it (see Hub visibility); Administrators also see the server widgets. When an Administrator has opened it to Visitors, they see it too, with only the apps shown to everyone.
_Avoid_: dashboard (the status dashboard is a different page), home, public Hub (there is one Hub)

## Routes

**Route access**:
Who may reach a route: **Public** (anyone), **Signed-in** (any User, after a two-factor sign-in) or **Restricted** (only the Users and Groups on the route's allow-list, after a two-factor sign-in). There are no deny rules: whoever is not allowed is refused.
_Avoid_: auth, protection, policy

**Allow-list**:
The Users and Groups a Restricted route or OIDC client admits, and nobody else: the Owner and Administrators get no implicit access (see `docs/adr/0002-allow-list-is-the-only-rule.md`). "Administrators only" is the Allow-list holding the `admins` Group.

**Hub visibility**:
Who finds a route on the Hub: no one, the Users who may open it, or everyone, Visitors included. Only a Public route can be shown to everyone. It never changes who may reach the route.
_Avoid_: access (see Route access), public tile

## Stacks

**Stack**:
A set of containers deployed together from one Compose file, which Administrators manage in Marineris.
_Avoid_: project, app

**Unsafe stack**:
A Stack with at least one setting that can give its containers control of the server. It is deployed only once the Owner has accepted each of those settings; until then, or when one is added or changed, it waits for the Owner. Once one is accepted, the Stack is **locked**: only the Owner edits, renames or deletes it, and other Administrators run it as it is and update its images.
_Avoid_: privileged stack, dangerous stack, trusted stack

**Update**:
Replacing the image a service of a Stack runs with the newer one its registry publishes under the same tag. A higher tag (`v2.4.0` when the file says `v2.3.1`) is not an Update: someone changes the file for that. Marineris's own components never have one: they change with a new version of Marineris, which it only announces.
_Avoid_: upgrade (moving Marineris itself to a new version), pull, new version

**Automatic update**:
An Update Marineris makes by itself after its daily check, for the services an Administrator has chosen, one by one. In an Unsafe stack, only the Owner chooses them.
_Avoid_: auto-pull, scheduled update

**Pinned**:
Said of an image that never has an Update, because the Compose file names it by its digest or says never to download it (`pull_policy: never`).
_Avoid_: locked (a Stack is, see Unsafe stack), frozen

**Follower**:
A service that shares the network, IPC or PID namespace of another one, directly or through a third. It is recreated or restarted with the service it follows, because Docker would cut it off, and keeps the image it runs.
_Avoid_: dependency (`depends_on` makes no Follower), child

**Previous image**:
The image a service ran before its last Update, kept so the service can return to it: by itself when the Update fails, or when an Administrator asks. Only the image returns, never the data.
_Avoid_: backup, old version, rollback (of a configuration, see Proxy & SSO)

**Network share**:
A folder of another machine (NFS or SMB) that a Stack uses as a volume. Its files belong to that machine: they stay there when the volume or the Stack is deleted.
_Avoid_: remote volume, NAS (the machine, not the folder), CIFS (say SMB), mount

## Single sign-on

**OIDC client**:
An app that signs its users in through Marineris's single sign-on instead of keeping its own passwords (e.g. Nextcloud, Immich). Administrators manage them. Any User may sign in to it unless it is Restricted to an Allow-list, as a route can be; the app also receives the User's Groups to decide what each one may do. It may be linked to the route that serves the app (a route has at most one): a new client starts with the route's access, then each keeps its own. The client's access does not change who sees the route on the Hub. Deleting the route leaves the client, without a route.
_Avoid_: OAuth app, SSO app, integration

**Preset**:
What Marineris knows of an app that can be an OIDC client: its Callback addresses, the options it needs, whether it needs an e-mail, and the steps to follow in the app. A client is created from one, or from none; it keeps its own values afterwards.
_Avoid_: template, app profile

**Public client**:
An OIDC client that cannot keep a secret, such as a mobile app or one running in the browser. Unrelated to a Public route, which anyone may reach.
_Avoid_: public app

**Client secret**:
The password an OIDC client proves itself with. Marineris shows it once, when it is created or replaced.
_Avoid_: API key, token

**Callback address**:
An address of the app where a User may be sent back after signing in; any other is refused.
_Avoid_: redirect URI (the apps' own word for it)

**Consent**:
A User's agreement that an OIDC client receives their name, e-mail and Groups. It is asked at each sign-in, unless the User turns on "Remember Consent": it is then remembered for a year. It cannot be remembered for a client that keeps Users signed in.
_Avoid_: authorization, permission

**Override**:
A patch the Owner or a Proxy & SSO Administrator writes, in the file's own format, over the configuration Marineris generates for Caddy or Authelia. It is kept whatever changes are made in the UI afterwards, and cannot touch the settings that keep the server secure. Other Administrators see that an Override exists, not what it says.
_Avoid_: raw config, custom config, manual edit

**Suspended Override**:
An Override that no longer fits the generated configuration after a later change (it targets a site that was removed, the result fails validation, or the component is not healthy with it while it is without). The change goes through, the configuration is applied without the Override, and the Owner and Proxy & SSO Administrators are told until someone fixes or deletes it.
_Avoid_: broken override, disabled override

**Login ban**:
Authelia blocking a Username for a while after too many failed sign-ins in a short time. It can be tuned but never turned off.
_Avoid_: regulation, lockout (a Disabled User is a different thing)

**Server e-mail**:
The one SMTP account the server sends e-mail from. Optional: without it, nothing goes out by e-mail and Invites and Reset links are handed over by hand.
_Avoid_: notifier, SMTP settings, mail config

## Shield

**Ban**:
An IP address or a range refused on every route for a set time. CrowdSec decides one after a Detection, an Administrator adds one by hand, or it comes from the Community list. Unlike a Login ban, it blocks an address, not a Username.
_Avoid_: decision (CrowdSec's own word), block, blacklist

**Detection**:
Suspicious behaviour of an address that CrowdSec recognised in the server's traffic, whether or not a Ban followed.
_Avoid_: alert (an Alert is a notice to the Administrators), attack (except in the setting “Share detected attacks”), event

**Trusted address**:
An IP address or a range that is never banned. Every other protection still applies to it: the rate limit, the sign-in and the Login ban.
_Avoid_: allow-list (the Users and Groups of a route), whitelist

**Community list**:
The addresses CrowdSec's users have reported, which the server receives from CrowdSec and bans too.
_Avoid_: blocklist, CAPI

## Monitoring

**Alert**:
A notice to the Administrators that something on the server is wrong (a service down, renewals failing, a disk filling up). It opens when the problem starts and closes by itself when it ends; only one about something that already happened, such as a failed Automatic update, is closed by hand. It shows in the UI and, when set up, goes out by e-mail and by webhook.
_Avoid_: notification (Authelia's messages), event, warning, incident

**Muted Alert**:
An open Alert that an Administrator has silenced: it stays visible, and nothing more is sent about it.
_Avoid_: acknowledged, closed, ignored

**Webhook**:
An address outside Marineris that it sends messages to, in the format of the app that receives them. It is used only once it is chosen as a Destination.
_Avoid_: integration, hook, notifier

**Destination**:
Where the Alerts of a level are sent: the e-mail of the Administrators, or a Webhook.
_Avoid_: channel, recipient, target

**Suggestion**:
Advice about the server's setup (add a first domain, leave the staging certificates). Nothing is broken: it shows on the Status dashboard only and is never sent.
_Avoid_: Alert, info alert, tip

**Heartbeat**:
The call Marineris makes every minute to an outside monitoring service, when set up, so that this service can warn when the calls stop: Marineris cannot announce its own failure.
_Avoid_: ping, health check (a container's)

**Live log**:
What a container writes, shown to the Administrators as it is written, for one container, a service or a whole Stack. Marineris keeps none of it: the lines are gone when the container is replaced.
_Avoid_: follow (see Follower), tail, stream, audit log (what people did in Marineris)

**Status dashboard**:
The Administrators' page showing the server's state and its history: open Alerts, Suggestions, graphs, certificates and CrowdSec. It can replace the Hub as their home page.
_Avoid_: dashboard (alone), monitoring page
