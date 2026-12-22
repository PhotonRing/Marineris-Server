# Caddy Overrides target named anchors, not paths in the JSON

Marineris loads Caddy's configuration as JSON through its API, and most of that JSON is arrays of routes that Marineris regenerates on every change. A Caddy Override is therefore not a patch on the JSON's shape. The generated configuration carries stable `@id` anchors (one per site, per server, and the top-level apps), and an Override is a list of operations aimed at those anchors: add handlers to a site's chain, add a route or a server for a host Marineris does not manage, merge an object into the TLS or PKI app. The payload of each operation is plain Caddy JSON.

A JSON Patch (RFC 6902) is the standard way to patch JSON, but its paths use array indices: adding or removing a route from the UI shifts them, and the patch then silently edits the wrong site. A JSON Merge Patch (RFC 7396) replaces arrays whole, so it cannot touch routes at all. Named anchors are the only form that stays correct while routes come and go. When an anchor disappears (its site was removed), the Override becomes a Suspended Override instead of hitting something else.

The Authelia Override, a YAML file with no regenerated arrays that matter, stays a deep merge. Decided by the Owner while grilling Proxy & SSO editing (0.2.3).

Handlers have a single insertion point: after the site's protections (CrowdSec, the rate limit, the sign-in or the removal of identity headers) and before its target. Earlier, they would run for requests nobody vouched for; after the target, they would never run, since proxying and serving files end the chain.

What a payload may contain is a short list of fields; everything else is refused. Caddy's JSON reaches files, environment variables, certificate keys and other containers in many places, so a list of what is forbidden would miss some, and miss those of the next version. A field that proves useful is added to the list.
