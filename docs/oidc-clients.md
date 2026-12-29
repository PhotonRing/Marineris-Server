# Single sign-on for your apps

An **OIDC client** is an app that signs its users in through Marineris instead
of keeping its own passwords. People use the Username, password and second
factor (or passkey) they already have, and the app receives their name, e-mail
and Groups. The app must speak OpenID Connect, which many self-hosted apps do.

- [Before you start](#before-you-start)
- [Add an app](#add-an-app)
- [Apps with a preset](#apps-with-a-preset)
- [Any other app](#any-other-app)
- [Who may sign in](#who-may-sign-in)
- [What Users see](#what-users-see)
- [When someone loses access](#when-someone-loses-access)
- [E-mail addresses and accounts in the app](#e-mail-addresses-and-accounts-in-the-app)
- [Changing a client later](#changing-a-client-later)
- [Troubleshooting](#troubleshooting)

## Before you start

1. **Use the `compose.yml` of version 0.2.5 or later.** With an older one,
   Marineris refuses to create a client and says so. See
   [Upgrade](runbooks/upgrade.md).
2. **Switch to production certificates** (**Settings**, untick "staging"). Apps
   refuse the staging ones.
3. **Put the app's container on the `marineris-apps` network**, as for a route.
   Marineris makes the **portal** (its sign-in page, such as
   `https://auth.example.com`) reachable from there, without giving the app access
   to the internet. An app hosted elsewhere works too, if it can reach the portal
   at its public address.
4. **Give each User an e-mail address of their own** on the **Users** page. Some
   apps refuse a User without one.

## Add an app

Every Administrator can do this.

1. Publish the app in **Routes**, if this server hosts it.
2. In the form of the route, press **Add single sign-on**. For an app without a
   route, open **OIDC clients** and press **New client**.
3. Choose the app's **preset**, or none.
4. Check the Callback addresses and who may sign in, then press **Create
   client** and confirm your identity.
5. **Copy the Client secret now: it is shown once.** Marineris keeps only a hash
   of it and cannot show it again.
6. Follow the instructions on the screen. They show every value to paste into the
   app, with a copy button.
7. Sign in to the app once yourself before you turn off its own sign-in.

**Instructions**, in the list of clients, opens the same page again, without the
secret. If the secret is lost or leaked, press **Replace the secret** there: the
old one stops working, and nobody can sign in until you paste the new one into
the app.

When the first client is created, the apps on `marineris-apps` are unreachable
for a moment, while Marineris prepares that network.

## Apps with a preset

A preset fills in the Callback addresses and the options, and gives the steps to
follow in the app:

- Nextcloud
- Immich
- Jellyfin
- Paperless-ngx
- Grafana
- Forgejo
- Gitea
- Vaultwarden
- Home Assistant

The steps are in the web interface only, with your own values in them. Choosing a
preset says first what the app needs, such as a plugin to install.

## Any other app

Choose no preset, and look for "OpenID Connect", "OIDC" or "OAuth" in the app's
documentation.

**Callback addresses** are where the app takes people back after they sign in.
Apps often call them redirect URIs. Copy them exactly from the app's settings or
documentation. Marineris accepts:

- `https://` addresses;
- the app's own scheme, such as `app.immich:///oauth-callback`, for mobile apps;
- `http://` for `localhost`, `127.0.0.1` and `[::1]` only.

Wildcards (`*`) are refused.

**Type and options** suit most apps as they are. Change them only if the app's
documentation asks for it:

| Setting | When to change it |
|---|---|
| Public client | The app cannot keep a secret: a mobile app, or one that runs in the browser. It has no Client secret. This cannot be changed later |
| Require PKCE (S256) | Turn it off only for an app that does not support it. A Public client always uses it |
| Include name, e-mail and Groups in the ID token | The app signs people in but does not get their name, e-mail or Groups |
| Keep Users signed in | The app needs refresh tokens (`offline_access`). Users are then asked for their Consent at each sign-in |
| How the app sends its secret | The app is refused as an invalid client although the secret is right |

The app must be set the same way: the instructions repeat what you chose.

## Who may sign in

A client is open to **any User**, or **Restricted** to the Users and Groups on
its Allow-list. The Allow-list is the only rule: the Owner and the Administrators
are refused too unless they are on it. A Restricted client whose Allow-list has
become empty refuses everyone, and the list of clients says so.

A client can be linked to the route of its app:

- A new client starts with the route's access. After that, each keeps its own:
  changing one does not change the other.
- The client does not change who sees the app on the Hub: only the route does. A
  User whom the client does not admit may see the app there, and is refused when
  they sign in to it through Marineris.
- Deleting the route keeps the client, without a route.

**If the route is not Public**, people sign in at the portal before they reach
the app, then sign in to the app without typing their password again. The app's
own mobile and desktop apps usually cannot pass the portal. If you need them,
make the route Public: the app's sign-in alone then protects it.

The app receives the User's Groups at each sign-in, and may use them to give
roles. If you rename a Group, change the name in the app too.

## What Users see

At the first sign-in, the portal asks for their **Consent** to give the app their
name, e-mail and Groups. It asks again at each sign-in, unless they turn on
**Remember Consent** on that page: it is then remembered for a year.

With the option **Keep Users signed in**, Consent can never be remembered: they
are asked at each sign-in.

Someone who is not admitted is sent back to the app without being signed in. The
message they see there is the app's.

## When someone loses access

This is what happens when you disable or delete a User, create a Reset link for
them, take them off the Allow-list, or turn off or delete the client:

- Their next sign-in to the app is refused.
- Marineris deletes their tokens and their Consent for that app, so the app
  cannot renew their access. If they get access again, they are asked for their
  Consent again.

**The app may keep them signed in until its own session ends.** Marineris cannot
end that session. When it matters, sign them out in the app too, or disable their
account there.

## E-mail addresses and accounts in the app

Apps recognise people by their **e-mail address** or their **Username**. So:

- **Apps only get an address that belongs to one User.** Two Users cannot take the
  same one. If two already share an address, the **Users** page says so, and apps
  get no e-mail for either until you change one.
- **Deleting a User does not delete their account in the app.** A later User with
  the same Username or e-mail could inherit it, with everything in it. Delete the
  account in the app too.
- **The same goes for accounts that were in the app before.** Check first that
  each belongs to the User with that Username or e-mail.
- Marineris does not check that an address really belongs to the person: be
  careful with the one you type. Changing it asks you to confirm your identity.

## Changing a client later

- **Edit** changes the name, the route, the Callback addresses, the access and
  the options. The client ID and the type never change.
- **Turn off** stops all sign-ins through Marineris and keeps the setup and the
  secret. **Turn on** brings them back.
- **Delete** is final: a new client has a new secret.

These changes give the clients another **issuer**, the address of the portal that
each app has in its settings. Marineris names the clients concerned before
you confirm:

- **Another portal subdomain** (Settings): paste the new issuer into every app. It
  is in the instructions of each client.
- **Removing a domain**: choose another domain for its clients, then paste the
  new issuer into their apps.

The Owner and the Proxy & SSO Administrators can change how long tokens last with
an Authelia Override, under `identity_providers.oidc.lifespans`. An Override
cannot change the clients themselves.

## Troubleshooting

| What you see | What to do |
|---|---|
| "Authelia's container does not read the file with the OIDC signing key" when you create a client | Your `compose.yml` is older than 0.2.5. Update it ([Upgrade](runbooks/upgrade.md), step 4), then create the client again. Nothing was changed |
| The app says that the certificate is not trusted | Certificates are still *staging*: switch to production in **Settings** |
| The app cannot reach the issuer | Its container must be on the `marineris-apps` network. Look at the **Status dashboard** too: it shows an error when Marineris could not make the portal reachable from there. Some apps also refuse private addresses, which the portal has on that network: allow them in the app |
| The app says that the issuer is wrong | Paste it again from the instructions, exactly as shown |
| The portal says that the redirect address "does not match any of the OAuth 2.0 Client's pre-registered" ones | The app uses another Callback address: add it to the client exactly as the app sends it |
| "address mismatch" in the list of clients | A Callback address is not at the address of the route. If the app has moved, change it in the client and in the app |
| `invalid_client` | The client is off, the app has an old secret, or it sends the secret in the other way (see [options](#any-other-app)) |
| `access_denied`, or the app says that the sign-in was refused | The User is not on the client's Allow-list. Their page in **Users** lists the clients that admit them |
| "e-mail missing" in the list of clients | The app needs an e-mail address, and the Users named have none of their own. Give them one in **Users** |
| "no domain" in the list of clients | Its domain was removed: edit the client and choose another |
| The mobile app cannot sign in, the browser can | The route is not Public (see [Who may sign in](#who-may-sign-in)), or the mobile app's own Callback address is missing |
| Users are asked for their Consent every time | They did not turn on "Remember Consent", or the client has "Keep Users signed in" |

Every change to a client is in the **Audit log**, and so is every access that
Marineris ended.
