# Caddy Overrides target named anchors, not paths in the JSON

Marineris loads Caddy's configuration as JSON through its API, and most of that JSON is arrays of routes that Marineris regenerates on every change. A Caddy Override is therefore not a patch on the JSON's shape. The generated configuration carries stable `@id` anchors (one per site, per server, and the top-level apps), and an Override is a list of operations aimed at those anchors: add handlers to the start or end of a site's chain, merge an object into an app, add a server. The payload of each operation is plain Caddy JSON.

A JSON Patch (RFC 6902) is the standard way to patch JSON, but its paths use array indices: adding or removing a route from the UI shifts them, and the patch then silently edits the wrong site. A JSON Merge Patch (RFC 7396) replaces arrays whole, so it cannot touch routes at all. Named anchors are the only form that stays correct while routes come and go. When an anchor disappears (its site was removed), the Override becomes a Suspended Override instead of hitting something else.

The Authelia Override, a YAML file with no regenerated arrays that matter, stays a deep merge. Decided by the Owner while grilling Proxy & SSO editing (0.2.3).
