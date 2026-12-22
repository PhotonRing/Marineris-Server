# Apps reach the sign-in portal through aliases of Caddy on the apps network

An app that is an OIDC client must itself call the portal (`https://auth.<domain>`) to finish a sign-in. The apps network is internal: a container that is only on it has neither DNS for public names nor a way out. While at least one OIDC client is enabled, Marineris therefore gives Caddy, on the apps network, one network alias per portal host; without one, it leaves Caddy's network alone. The name then resolves to Caddy, the request goes through the same site and certificate as from outside, and the app keeps no access to the internet.

Two alternatives were rejected. Giving each app a network with internet access undoes the isolation of the apps network for a single hostname, and still depends on the server reaching its own public address. Letting apps call Authelia directly would put them on its network, without TLS, at an address that does not match the issuer.

Docker sets aliases only when a container joins a network. Caddy therefore leaves and rejoins the apps network when the portal hosts change (a domain added or removed, another portal subdomain) or the first client is enabled, which interrupts the apps for a moment; Marineris also puts the aliases back when Caddy's container has been recreated without them.

Decided by the Owner while grilling OIDC clients (0.2.5).
