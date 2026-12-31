# Storage of your stacks

What an app writes in its container is lost when the container is replaced. A **mount** gives
it a folder that stays, or that comes from elsewhere: a volume, a folder of the server, a
folder of your NAS, or a folder in memory. You change them on the page of a stack: choose a
service, then the **Mounts** tab.

- [Which mount for which need](#which-mount-for-which-need)
- [Host folders and disks mounted later](#host-folders-and-disks-mounted-later)
- [One folder of a volume](#one-folder-of-a-volume)
- [A folder in memory](#a-folder-in-memory)
- [Before you use your NAS](#before-you-use-your-nas)
- [An NFS share, step by step](#an-nfs-share-step-by-step)
- [An SMB share, step by step](#an-smb-share-step-by-step)
- [UID and GID: who may write](#uid-and-gid-who-may-write)
- [Where the password can be read](#where-the-password-can-be-read)
- [Changing a share](#changing-a-share)
- [Deleting a share](#deleting-a-share)
- [Messages, and what to do](#messages-and-what-to-do)
- [Limits](#limits)

## Which mount for which need

| You want | Choose | Its files |
|---|---|---|
| The data of an app: database, settings, uploads | **Volume**, then **New volume…**, "Ordinary volume, on this server" | Stay on this server until you delete the volume |
| A folder of this server that you also use yourself, or another disk | **Host folder** | Are those of the folder |
| Films, photos or documents that are on a NAS or another computer | **Volume**, then **New volume…**, "NFS share" or "SMB share": a **Network share** | Stay on the other machine |
| Temporary files, fast and never written to disk | **Memory** | Are erased when the container stops |
| Nothing to keep | **Volume**, then "Anonymous (deleted with the container)" | Belong to that container |

Keep databases in an ordinary volume, not on a Network share: many of them do not support it,
and they stop with the other machine.

**Read-only** keeps the app from writing there. Tick it wherever the app only reads.

A mount that says "Edit it in compose.yaml: this page does not know all of it." has an option
the tab does not know. It works as before, and saving the others leaves it as it is. You can
still remove it there.

## Host folders and disks mounted later

A host folder has to be in the folder of the stack (`./data`) or in one that the server allows:
`/srv`, `/mnt` and `/media`, unless you changed `MARINERIS_ALLOWED_BIND_ROOTS`
([Installation](install.md)).

When you plug in a disk that the server mounts in that folder, an app that already runs does not
see it until it starts again. Tick **Follow disks mounted later in this folder** and it does. In
`compose.yaml`, this is the propagation `rslave`: the app sees what the server mounts, and the
server sees nothing of what the app does.

## One folder of a volume

**Sub-folder** gives a service one folder of a volume or of a Network share, such as
`films/new`, instead of all of it. The folder must exist already: Docker does not create it.

## A folder in memory

**Memory** needs a size, 64 MB at first. What is stored there counts in the memory limit of the
service: raise that limit if the app has one. If an app that is not root cannot write there, look
at the permissions under **Advanced options**: when they are empty, everyone in the container may
write.

"No size limit: Linux allows at least half of the server's memory." is about a folder whose size
your file does not give. The stack works as before; type a size to be safe.

## Before you use your NAS

| | NFS | SMB |
|---|---|---|
| Found on | Linux, most NAS | Windows, every NAS |
| Who gets in | The machines whose address the NAS allows: no password | An account, with its password |
| Whose files the app sees | Those of the NAS, with their numbers | Those of the UID and GID you give |

- **Give the NAS a fixed address** on your network, and use it as the server.
- **Allow only what is needed.** With NFS, allow the address of this server and no other. With
  SMB, [make an account for this use only](#an-smb-share-step-by-step).
- **Keep both on your own network.** NFS encrypts nothing. SMB does if you add `seal` to the
  **Other options** and the NAS accepts it (SMB 3).
- The files are read as they are when the app asks: if the NAS is off, the app waits or fails.

## An NFS share, step by step

1. On the NAS, turn NFS on and share the folder with the address of this server. Allow writing if
   the app writes. Note the full path it exports, often `/volume1/films` and not `/films`.
2. On the page of the stack, choose the service, then **Mounts**, then **+ Add mount**.
3. Type **Volume**, then **New volume…**. Give it a name (`films`), and the path where the app
   looks for it (`/films`).
4. Kind: **NFS share, on another machine**. Fill in:
   - **Server**: the address of the NAS (`192.168.1.10`);
   - **Exported folder**: the full path of step 1;
   - **NFS version**: 4, or 3 for an older NAS;
   - **Read-only**, when no app of the stack has to change the files.
5. **Save & recreate**.

`compose.yaml` then holds, at its end:

```yaml
volumes:
  films:
    driver: local
    driver_opts:
      type: nfs
      device: ":/volume1/films"
      o: "addr=192.168.1.10,nfsvers=4,nosuid,nodev"
```

Marineris adds `nosuid` and `nodev`, so that a file of the share gives no right on this server,
and `nolock` with version 3, which does not work without it here.

Another service of the stack uses the same share: choose it in the list of volumes, under "This
stack".

## An SMB share, step by step

1. On the NAS or the Windows computer, **create an account for this use only**, with a password
   of its own. Give it the one folder the app needs, to read only if the app writes nothing.
   Do not use yours, nor that of an administrator:
   [this password can be read on the server](#where-the-password-can-be-read).
2. Share the folder, and note the name of the share (`films`), which is not its path.
3. On the page of the stack, choose the service, then **Mounts**, then **+ Add mount**.
4. Type **Volume**, then **New volume…**. Give it a name, and the path where the app looks for it.
5. Kind: **SMB share (Windows, NAS), on another machine**. Fill in:
   - **Server**: the address of the machine;
   - **Share**: its name, or one of its folders (`films/series`);
   - **User** and **Password**: the account of step 1;
   - **UID** and **GID of the files**: [the numbers the app runs with](#uid-and-gid-who-may-write);
   - **Read-only**, when no app of the stack has to change the files.
6. **Save & recreate**.

The password goes to the `.env` of the stack; `compose.yaml` only has the name of its variable,
such as `${FILMS_PASSWORD}`. In `.env`, a comma of the password is written twice: leave it so.

A few passwords are refused, because Docker would send another one to the NAS: those where a word
that Docker knows, such as `ro`, follows a comma. Choose one without a comma.

## UID and GID: who may write

An app runs in its container as a user, which Linux knows by a number: its UID, and that of its
group, the GID. It may write in a file only if these numbers may.

To find them, look in this order at:

1. the `user:` of the service in `compose.yaml` (`user: "1000:1000"`): the form fills them in;
2. its variables `PUID` and `PGID`, in the **Environment** tab;
3. the documentation of its image.

**With SMB**, all the files seem to belong to the UID and GID of the form. Give those of the app.
On the NAS, what counts is the account: it needs the right to write.

**With NFS**, the files keep the numbers they have on the NAS. The app writes if the folder there
belongs to its UID, or lets its GID or everyone write. Most NAS also take an app that runs as
root (UID 0) for nobody: give the service another user, or let the NAS map everyone to the owner
of the folder.

## Where the password can be read

The password of an SMB share is encrypted in the database of Marineris, and no list, Alert,
message, log or audit line shows it. The form never does either. **It stays readable in three
places**, because Docker needs it:

| Where | By whom |
|---|---|
| `.env`, on the **compose.yaml** tab of the stack | The Administrators, as every other secret of the stack |
| `docker volume inspect <volume>`, on the server | Whoever may use Docker there, and the apps you gave [access to Docker](install.md#6-access-to-docker) |
| The files of the stack in the data folder of Marineris, and those of Docker | root on the server, and your backups of these folders |

**A service with `env_file: .env` receives every value of `.env`**, the password of the share
included. To avoid it, remove that line and name only the variables it needs:

```yaml
    environment:
      DB_PASSWORD: ${DB_PASSWORD}
```

So use an account that opens this one folder and nothing else. If the password leaks, change it on
the NAS, then [in the share](#changing-a-share).

## Changing a share

The NAS has a new address, the account a new password: in the **Mounts** tab, **Edit** next to
the share, correct it, then **Save & recreate**. Leave the password empty to keep the one there
is.

Docker cannot change a volume: Marineris deletes it and makes it again, and the files stay on the
other machine. It first asks "Apply the changed share?", with the services that stop for a
moment: all those of the stack that use the share. If you cancel, "The change of the Network
share stays saved: apply it when you want.", with **Apply changes**.

- **An Update never applies such a change**, by hand or automatic. The page goes on saying "This
  change is waiting to be applied".
- **When another stack uses the share, the change is refused**, and nothing stops. The message
  names the stack: remove the share from it first.
- **An ordinary volume is never made again**, since that would delete its data. "This change is
  not applied: Docker cannot change a volume without deleting its data." To replace one by a
  Network share, add the share under another name, and copy the files yourself.

## Deleting a share

Deleting it from **Volumes & networks**, or with its stack, only removes it from this server. The
files stay on the other machine, and the page says so. The ordinary volumes of a stack are lost
when you delete it with its volumes.

## Messages, and what to do

When a share cannot be mounted, the message names it and gives the reason, with the answer of
Docker below. After "cannot be mounted:", it says:

| Message | What to do |
|---|---|
| "the machine answers, but refuses the connection." | NFS or SMB is off on that machine, or the address is that of another one. A firewall may refuse it too |
| "the machine does not answer." | Turn it on, check the address, then the firewalls between the two |
| "this server finds no machine named …" | Give its IP address: names such as `nas.local` are often unknown to a server |
| "the machine does not offer this folder to this server." (NFS) | Give the full path that the NAS exports, and allow the address of this server there. An NFS server does not say which of the two is wrong |
| "the machine has no such share, or no such folder in it." (SMB) | Give the name of the share, not its path on the NAS |
| "the machine refuses the account." (SMB) | Type the user and the password again, and check on the NAS that this account may open the share |

Other messages:

| Message | What to do |
|---|---|
| "The Network share … cannot take the files of the image." | The image has files where you mount the share, and Docker copies them to a share that is empty; the NAS refuses. In `compose.yaml`, write the mount in full, with `nocopy`: [example](#mounting-an-empty-share-as-it-is) |
| "the container … runs a command of the service …: wait until it ends, or stop it" | A command started with `docker compose run` is still running, and applying the changed share would disturb it. Nothing was stopped: let it end, then apply the change again |
| "The volume … has no folder …" | Create the sub-folder in the volume, or correct its name |
| "The folder … cannot follow the disks mounted later" | The server keeps the mounts of that disk private. Untick the option, or run `sudo mount --make-shared` on the folder between brackets in the message: that lasts until the server restarts |
| "This stack uses a Network share. If the other machine does not answer, this can take about three minutes" | Wait: Docker gives up by itself, and the message then says why. For SMB, it takes about ten seconds |
| "invalid argument", in the answer of Docker | An option the NAS or Linux does not accept: look at **Other options**. With SMB, an old NAS may need `vers=2.0` there |
| An app says "Permission denied" when it writes | [UID and GID](#uid-and-gid-who-may-write), then the rights of the account or of the folder on the NAS |

If the Alert says that a Network share could not be mounted, see
[Monitoring](monitoring.md#a-network-share-could-not-be-mounted).

### Mounting an empty share as it is

```yaml
services:
  app:
    volumes:
      - type: volume
        source: films
        target: /films
        volume: {nocopy: true}
```

The **Mounts** tab then shows this mount without editing it; the share it uses keeps its **Edit**
button.

## Limits

- **A wrong address can stop an app that worked.** Docker replaces the old container before it
  mounts the share, and Marineris cannot try the share first. The app stays stopped until you
  correct the share. Check the address and the folder before you save, and add a share when the
  app may stop.
- **When the server starts while the NAS is off**, Docker tries once and leaves the service
  stopped. Turn the NAS on, then choose **Start**. With an NFS machine that does not answer,
  Docker answers nobody for about three minutes: Marineris shows no container meanwhile.
- **Marineris does not mount disks or shares on the server itself**, nor create the folders of a
  share.
- Kerberos, Windows domains and other drivers of volumes have no field: write them in
  `compose.yaml`.
