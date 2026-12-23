# Only the Owner accepts an Unsafe stack

Some Compose settings (privileged mode, host devices, the Docker socket) give a container control of the server, and so of Marineris, its Users and its sign-in. What is reserved to the Owner means little if another Administrator can deploy such a container. So the Owner alone accepts an Unsafe stack, setting by setting, after confirming their identity; a setting added or changed later needs a new acceptance. Other Administrators can run an accepted Stack as it is and update its images, not edit it: whoever chooses its image or its command holds what was accepted. Proxy & SSO Administrators are no exception.

Automatic updates of an Unsafe stack are the Owner's choice too (0.2.8): with them, whoever publishes the image reaches the server without anyone looking. They are turned off when a Stack becomes Unsafe. Updating by hand stays open to every Administrator.

Letting every Administrator accept, with a confirmation of identity, is more convenient when several people run a server, but it makes each of them an Owner in practice. Refusing these settings outright would be safer, but ordinary home servers need some of them (a GPU for a media server, a USB stick for home automation).

What a Stack may contain is a list of known settings, each allowed, unsafe or refused; a setting not on the list is refused, as in ADR 0003. What targets Marineris itself (its volumes, containers, networks and names) is refused for the Owner too: no app needs it. The Docker socket also has to be allowed on the server, in `.env`, because the socket proxy refuses it by default and stays a second barrier.

Known limit: folders shared between Stacks (`/srv`, `/mnt`, `/media`) can be written by any Stack that mounts them, an Unsafe one's included.
