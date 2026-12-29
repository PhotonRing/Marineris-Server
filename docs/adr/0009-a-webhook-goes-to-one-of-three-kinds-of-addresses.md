# A webhook goes to one of three kinds of addresses

Marineris sends its messages to addresses that Administrators type, from a container that shares networks with Docker's proxy, Caddy, Authelia and CrowdSec. An address is therefore of one of three kinds, each reached in its own way (`internal/outbound`), and nothing else is reached:

1. **The internet**: HTTPS, to public addresses only, and to none of the networks of Docker or of Marineris's own container, which may have public addresses too (IPv6). Any Administrator.
2. **A route of this server**: HTTPS, asked straight to Caddy whatever the name resolves to, with a certificate verified for the host. The route must be on and Public, which is checked at each message; Caddy would send any other to the sign-in. Any Administrator. The hosts of the web interface and of the portals are refused.
3. **The local network**: HTTP or HTTPS, to private addresses and those of VPNs (100.64.0.0/10). Only the Owner adds or changes one, by an explicit choice. Loopback, link-local and every network of Docker or of Marineris's own container are refused. Any Administrator may test, use or delete one.

Where a name leads is judged at each connection, not when it is typed: it can change. Redirects are never followed. Docker's networks have private addresses like a home network, so only Docker can tell them apart: Marineris asks it before each message to the local network, and keeps the last list for when Docker does not answer. Without any list, nothing is sent there. For the internet, the last list known is enough, which the watch renews every minute; without any, public addresses are reached: they are seldom Docker's, and the Alert that says that Docker does not answer has to leave.

Going through the internet for a route would depend on the router, which often does not let a server reach itself by its public address, and would need the client of the internet to accept more. Asking the app's container directly would skip Caddy, but give Marineris a place on the networks of the apps. Letting every Administrator choose the local network was refused for the reason of ADR 0004: what is reserved to the Owner means little if the server's position on the network is open to others.

Known limits: a webhook on a route cannot announce a failure of Caddy or of the server, and the page says so. A Docker network that has the range of the home network itself (macvlan, ipvlan) makes that whole range refused. The server's own address on the local network is reached like any other machine: what it publishes there is already open to that network.

The Heartbeat follows rules 1 and 3. A route is refused to it: it would stop with the server it watches.

Decided by the Owner while grilling the Alerts (0.2.10).
