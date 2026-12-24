# Monitoring

The **Status dashboard** shows graphs of your server: processor, memory, network and
disks.

- [Following other disks](#following-other-disks)

## Following other disks

The disk that holds Marineris's data is always followed, under the name **Data**. To
follow another one, you give Marineris an empty folder of that disk, read-only. That is
enough to know the size of the disk and the space used on it: Marineris cannot see your
files.

This example follows a disk mounted on `/mnt/films`.

1. Make sure that the disk is mounted: this command must show `/mnt/films` in its last
   column.

   ```sh
   df -h /mnt/films
   ```

2. Make an empty folder on the disk, and leave it empty:

   ```sh
   sudo mkdir /mnt/films/marineris-disk
   ```

3. In the folder of Marineris's `compose.yml`, create a file named
   `compose.override.yml` with these lines, or add them to the one you have:

   ```yaml
   services:
     marineris:
       volumes:
         - /mnt/films/marineris-disk:/host/disks/films:ro
   ```

   The name after `/host/disks/` is the one the Status dashboard shows. Give each disk a
   line and a name of its own, other than `Data`.

4. Start Marineris again with this file:

   ```sh
   cd /opt/marineris/src/deploy
   sudo docker compose up -d
   ```

The graph of the disk is on the Status dashboard within seconds.

Docker Compose reads `compose.override.yml` by itself, in addition to `compose.yml`. An
upgrade that replaces `compose.yml` leaves it alone, so you write these lines only once.
If you start Marineris with `docker compose -f compose.yml`, add
`-f compose.override.yml`.

### "Not a separate disk, or not mounted"

The folder is on the same disk as Marineris's data. Either it was never on another disk,
or that disk was not mounted when Marineris's container was created: Docker then makes
the missing folder on the system disk, without an error.

Mount the disk, check that the folder of step 2 is on it, then create Marineris's
container again. Until then, the container does not see the disk:

```sh
cd /opt/marineris/src/deploy
sudo docker compose up -d --force-recreate --no-deps marineris
```

**One case cannot be noticed.** If Marineris's data are not on the system disk, a folder
that Docker made on the system disk is on another disk than the data. Its graph then
shows the size of the system disk under the name of yours. Compare the size with the one
`df -h` gives when you add a disk, and after a restart where it may not have been mounted.

### A disk that stops answering

A network disk may stop answering. Its graph then has a gap until it answers again; the
other graphs go on.

### Removing a disk

Delete its line from `compose.override.yml`, then run `sudo docker compose up -d` in the
same folder. Do this before you unplug the disk: Marineris's container keeps it in use.
The history of a disk comes back if you add it again under the same name within 90 days.
