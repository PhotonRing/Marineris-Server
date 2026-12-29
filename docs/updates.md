# Updates of your apps

Once a day, Marineris asks whether the images of your stacks have a newer version,
and shows **Update available** where there is one. You update with one button. If the
new version does not start properly, the one you had comes back by itself.

This page is about your apps. Marineris itself is upgraded by hand: see
[Upgrade](runbooks/upgrade.md).

- [Before you start](#before-you-start)
- [What is checked](#what-is-checked)
- [Updating](#updating)
- [How Marineris judges an Update](#how-marineris-judges-an-update)
- [What comes back, and what does not](#what-comes-back-and-what-does-not)
- [Returning to the previous image yourself](#returning-to-the-previous-image-yourself)
- [Automatic updates](#automatic-updates)
- [New versions of Marineris](#new-versions-of-marineris)
- [Limits](#limits)
- [Troubleshooting](#troubleshooting)

## Before you start

**Install the `compose.yml` of version 0.2.8 or later.** With an older one, you see
which apps have an Update, but Marineris refuses to make it, because it could not
bring the previous image back. The Status dashboard and the Stacks page then say what to do.
See step 4 of [Upgrade](runbooks/upgrade.md).

**Back up the data of the apps that matter to you**, before an Update and before you
turn Automatic updates on. An image can come back, data cannot.

## What is checked

An **Update** is a newer image under the **same tag**. The page of a stack says which
tag each service follows:

| In `compose.yaml` | What you are told |
|---|---|
| `image: nextcloud:32` | every new image published as `32` |
| `image: nextcloud:32.0.3` | a new image published as `32.0.3`, which is rare. **Not** that `32.0.4` or `33` exists |
| `image: nextcloud` or `nextcloud:latest` | every new image, the next major version included |
| `image: nextcloud@sha256:…`, or `pull_policy: never` | nothing: the image is **pinned** |

So "Up to date" means "the newest image of this tag", not "the newest version of the
app". To move to a higher tag, edit the image of the service, then **Apply changes**.

The check runs every day at 04:00, **in UTC until someone saves a time zone** in
**Settings → Updates**. A check missed because the server was off is made ten minutes
after Marineris starts. **Check now**, on the page of a stack, checks all stacks at
once. A check downloads no image.

Only services of stacks are checked: not containers started outside Marineris, nor
the containers of Marineris itself.

**Who is asked, and what they learn.** Marineris asks the registry of each image
(Docker Hub, GitHub, Quay...), and GitHub for its own latest version. They see the
address of your server and which images it asks about, as when Docker downloads them.
GitHub is not told which version of Marineris you run. To ask nobody anything, untick
"Check for updates every day" in the Settings: that also stops Automatic updates and
the news of Marineris's versions.

## Updating

**Update** on a service updates that one; at the top of a stack, all of them. The
button works without a badge too, and answers "Already up to date" when there is
nothing.

1. Marineris downloads the newer images. Your services run meanwhile.
2. It recreates **only the services whose image changed**. Those that share the
   network or the processes of one of them, such as an app behind a VPN container, are
   recreated with it, or they would be cut off.
3. It watches them until they have started properly, or not.

You can leave the page: the Update goes on, and the page shows where it is, or how it
ended, when you come back. Until it is over, nothing else can change that stack. One
Update runs at a time on the server; the others wait their turn. If Marineris restarts
in the middle, the Update is finished or undone when it starts again.

An Update keeps the volumes of a service, those without a name included. A service you
had stopped gets its new image and stays stopped.

**An Update never applies a `compose.yaml` you saved but did not apply.** It is refused
until you press **Apply changes**.

## How Marineris judges an Update

| The service | The Update succeeds when |
|---|---|
| has a healthcheck | it becomes healthy in the time its healthcheck allows, **5 minutes at most** |
| has none | it runs for 30 seconds without a restart |
| is a one-shot task that another service waits for | it ends without an error, within 30 minutes |
| did not work before, or was stopped | always: it cannot make the Update fail. The page says when it still does not work |

**Without a healthcheck, only a crash at start is detected.** An app that runs but shows
an error page counts as a success. The dialog tells you which services are in that case.

## What comes back, and what does not

If one service fails, **every service of that Update** returns to the image it had, so
that you do not keep versions that do not go together. The page says which one failed
and why.

- **Comes back:** the image. "Recreate" and "Apply changes" keep it, and do not start
  the one that failed again.
- **Does not come back: the data.** Many apps convert their database when a new version
  starts. The previous version may then refuse to start: only a backup made before the
  Update helps.

If the previous image does not start either, the page says so and Marineris tries
nothing else: look at the logs and the release notes of the app.

## Returning to the previous image yourself

When a problem shows later, open the service and press **Return to previous image**. It
brings back the image it had before its last Update, not the data.

- One image back only: once returned, the service has no previous image any more.
- The image you left is not installed again automatically, but you can still choose it
  with **Update**.
- `docker image prune`, run by hand on the server, can delete a previous image. The
  page then says that it is no longer there.

Marineris deletes the images that its Updates replaced, except the previous one of each
service. It never deletes an image that it did not replace, that still has a name, or
that a container uses. Images left over from before 0.2.8 stay on the disk.

## Automatic updates

**Nothing is automatic until you choose it.** Tick **Update automatically** on a service:
its Updates are then made right after the daily check. On a stack with several services,
the box at the top only shows whether all, some or none are chosen.

A good choice is an app that has a healthcheck, that you can do without for a while and
whose data is backed up. Think twice about a database, and about an app that follows
`latest`: a new major version would be installed at night.

- **When one fails**, the services updated with it get their previous images back, and a
  notice stays on the Status dashboard and the page of the stack until an Administrator closes
  it, or an Update succeeds. It also goes out
  [by e-mail](monitoring.md#alerts-by-e-mail).
- **An image that failed, or that you returned from, is not tried again.** The next one
  published under the tag is.
- **A stack can be skipped**, for example because its `compose.yaml` was saved but not
  applied. Its page says why.
- **On an [Unsafe stack](../GLOSSARY.md#stacks), only the Owner chooses.** Whoever
  publishes such an image could take control of the server. When a stack gets its first
  unsafe setting, its choices are turned off and the Owner decides again.

The audit log keeps the choices, and each Update with its result.

## New versions of Marineris

The Status dashboard says when a new version of Marineris is out, with a dot in the menu and
links to the release notes and to the upgrade runbook. **Marineris never installs it by
itself.** An Administrator can hide the notice until the next version.

## Limits

- **Private images cannot be checked** nor updated: Marineris has no way to sign in to a
  registry yet. In a stack that has one, update the other services one by one: the
  Update of the whole stack stops at that download, before it changes anything. An image
  you built on the server does the same, unless its service says `pull_policy: never`.
- **A registry on your own network cannot be checked**, because Marineris only asks
  public addresses. **Update** still works there if Docker can download the image;
  Automatic updates leave it out.
- **A mirror set up in Docker is not asked** by the check, but Docker downloads from it.
  If the mirror is late, an Update can find nothing although the badge is there.
- **An app that needs more than 5 minutes to become healthy is returned**, even if it
  would have worked in the end. See [Troubleshooting](#troubleshooting).
- **A tag is shared by the whole server.** If two stacks use `redis:8` and you update
  one, or it returns to its previous image, the other keeps running as it is and takes
  that same image the next time it is recreated, without being watched.
- Once an Update is over, the service is not watched any more.

## Troubleshooting

| What you see | What to do |
|---|---|
| "Update compose.yml to update your stacks" | Follow step 4 of the [upgrade runbook](runbooks/upgrade.md), then reload the page |
| "Cannot be checked", the registry asks for a sign-in | The image is private, or its name is wrong: registries give the same answer for both |
| "The last check failed" | The registry did not answer. What was known before is still shown, and the next check asks again |
| **Update** is off and the stack has "changes not applied" | Press **Apply changes** first |
| "it was not healthy after 5 minutes", but the app is only slow | Make a backup. Add `healthcheck:` with `disable: true` to the service and apply the changes, then update: it is judged on 30 seconds. Once the app has finished, remove these lines and apply again |
| "The last try failed" next to "Update available" | Read the release notes of the app. You can try again with **Update**, or wait for the next image |
| An Automatic update did not happen | Look at the page of the stack: is the service chosen, does it say that the stack is skipped, was the image already refused? Is the daily check on, and in your time zone? |
