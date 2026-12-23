# Trusted addresses go through a file

Marineris writes the Trusted addresses to a file, and the CrowdSec container applies it to CrowdSec's own allowlist with `cscli`. Bans and Detections use CrowdSec's local API. The page's two other controls do not: sharing detected attacks goes through a file too, read when the container restarts, and turning CrowdSec on or off changes Caddy's configuration.

That API only reads allowlists; `cscli`, inside the container, is the one way to change them. Running it from Marineris would mean opening Docker's `exec` through the socket proxy, which would let Marineris run commands in every container. Exempting the addresses in Caddy instead would stop the refusals only: CrowdSec would still ban them and report them to its community.

The cost is a small addition to the container's start command, and a change that takes effect when the container reads the file, not at the moment it is saved.
