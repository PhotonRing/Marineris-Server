# A failed Update moves the tag back

When an Update fails, or an Administrator returns a service to its Previous image, Marineris points the local tag at that image again, then recreates the service. Compose, Docker and Marineris then agree on what the tag means, and a later "Recreate" or "Apply changes" does not start the broken image again.

This needs two more operations in the socket proxy: tagging an image, and deleting one, so that replaced images do not fill the disk. Marineris could already pull any image and create or delete containers, so they add little to what it can do. They come with a new `compose.yml`.

Remembering the image in Marineris and putting it in place of the tag at each deployment would have avoided the tag permission, but the compose file, Docker and Marineris would each say something different. Writing the digest in the Stack's file would change a file its author owns, and stop its Updates.

Known limits: a tag is shared by the whole server, so another Stack that uses it takes the same image at its next recreation. Only the image returns, never the data: an app that already converted its database may refuse to start on the Previous image.

Decided by the Owner while grilling stack updates (0.2.8).
