# Visitors get a short list of paths on the Marineris web interface

When an Administrator opens the Hub to Visitors, they see it at the address of the Marineris web interface. Authelia lets a request without a sign-in through for a short, exact list only: the home page, the files it needs, and a read-only API made for Visitors. Every other path of that host still needs two factors, those added later included: a path left out of the list is closed, never open.

A `bypass` rule in Authelia still passes on the name of a User who has given only their password (checked in the source of 4.39.28), and Marineris takes that name as a complete sign-in. So what Visitors reach ignores any identity it is given, and the list never holds a path that acts on one. Opening the whole host and leaving the refusals to Marineris would have removed the second factor from the settings.

A separate address serving only this page would isolate it better, but it is one more address to set up and remember, and makes two Hubs of one. Letting Caddy skip Authelia for these paths would keep the page up while Authelia restarts, but would put access rules in two places.

Decided by the Owner while grilling the Hub for Visitors (0.2.7).
