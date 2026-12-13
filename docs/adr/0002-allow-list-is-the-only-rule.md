# The Allow-list is the only rule for a Restricted route

A Restricted route admits exactly the Users and Groups on its Allow-list, directly or through one of their Groups. Nobody gets in implicitly: not the Owner, not an Administrator. An Administrator who should open the app is on the Allow-list like anyone else (often through the `admins` Group).

Giving Administrators an implicit pass would be simpler to explain, but it would make "the accounting app for me alone" impossible as soon as a second Administrator exists, and an Allow-list would no longer say who can actually open the app. Administrators keep control through the settings: they can edit any Allow-list, including adding themselves, and that change is audited.

The same holds for any later feature that admits people by list (OIDC clients, a public Hub): the list is the whole answer, with no hidden role-based exception. Decided by the Owner during the 0.2.2 work (route access by Allow-list).
