# Monitoring

Every 10 seconds, Marineris measures your server and every container on it, and keeps the
history for 90 days. There is nothing to install or to turn on. Only Administrators see
the measurements and the logs.

- [Where to look](#where-to-look)
- [Alerts: what opens each one, and what to do](#alerts-what-opens-each-one-and-what-to-do)
- [Choosing what opens an Alert](#choosing-what-opens-an-alert)
- [Alerts by e-mail](#alerts-by-e-mail)
- [Alerts sent to webhooks](#alerts-sent-to-webhooks) (ntfy, Gotify, Discord or your own program)
- [Reminders, and messages that do not get through](#reminders-and-messages-that-do-not-get-through)
- [Heartbeat: when the whole server is down](#heartbeat-when-the-whole-server-is-down)
- [Reading the logs of your apps](#reading-the-logs-of-your-apps): live, their limits, what Docker keeps
- [What is measured, and how to read it](#what-is-measured-and-how-to-read-it)
- [How long it is kept](#how-long-it-is-kept)
- [What it costs](#what-it-costs)
- [Following other disks](#following-other-disks)
- [Troubleshooting](#troubleshooting)

## Where to look

- **Status dashboard**: the whole server. From top to bottom:
  - the open **Alerts** (something is wrong, the critical ones first), or "Nothing is
    wrong";
  - the **Suggestions**: advice about your setup, when there is any. Nothing is broken;
  - the graphs of the processor, the memory, the network and the disks;
  - the five services that used the most processor or memory over the period you chose;
  - the certificates to look at, CrowdSec, and the counters.
- **Alerts**: the same open Alerts on a page of their own, and a **History** tab with those
  of the last 90 days that are over: when each opened and closed, and why. A stack that one of them is about
  has a mark, in the list of stacks and on its page, which leads there. The **Settings**
  tab chooses [what opens an Alert](#choosing-what-opens-an-alert).
- **The page of a stack**: what the whole stack uses now, under its name, and a **Metrics**
  tab with the graphs of each service. The [logs](#reading-the-logs-of-your-apps) are there too.
- **Containers**: a **Metrics** button on every container. For one that is in a stack, it
  opens the tab above. The others, Marineris's own included, show their graphs there. The
  **Logs** button shows the log of the container.
- **The bell**, at the top of every page: how many Alerts are open. It is red, and rings,
  when one of them is critical. It opens the **Alerts** page.

Choose **1 hour**, **24 hours**, **7 days** or **90 days** above the graphs. The choice
holds for every graph, and your browser remembers it. To read one value and its time, point
at the graph, touch it, or reach it with Tab and use the arrow keys. Times are in your own
time zone.

The bell is counted again when you open a page or change something. On a page you leave
open, it can be out of date.

The Status dashboard can be your home page: **Settings** → **Home page**.

## Alerts: what opens each one, and what to do

An Alert opens by itself, and closes by itself once the problem is over. Every Administrator
sees the same ones, and each one leads to the page where you can act. Alerts also go out
[by e-mail](#alerts-by-e-mail), once the server has a Server e-mail, and to the
[webhooks](#alerts-sent-to-webhooks) you choose.

| Alert | Opens | Level | What to do |
|---|---|---|---|
| **Service stopped** | Two minutes after a service ended by itself, with an exit code other than 0 | critical | Read [its logs](#reading-the-logs-of-your-apps), correct the cause, then start it |
| **Service stopped**, which names a Network share | Two minutes after Docker could not mount a share the service uses: at a deployment, or when the server starts while the other machine is off | critical | [Below](#a-network-share-could-not-be-mounted) |
| **Service restarting in a loop** | When a service ended three times within ten minutes without being asked to | critical | Read [its logs](#reading-the-logs-of-your-apps). Stop it while you look for the cause, if you need to |
| **Service unhealthy** | When the health check of a service has failed for two minutes | warning | Read [its logs](#reading-the-logs-of-your-apps): it runs, but says itself that it does not work |
| **Disk nearly full** | At once, from 90 % on | warning, critical from 95 % | Delete what you no longer need. **Volumes & networks** shows the volumes; `sudo docker system df` says what the images take |
| **Memory nearly full** | When the average over ten minutes is above 95 % | warning | Look on the Status dashboard for the services that use the most. Stop one, or give it a memory limit |
| **Certificate renewal late** | When less than a sixth of its lifetime is left, looked at every hour. Caddy should have renewed it long before | warning, critical in its last seven days | [Certificate problems](runbooks/certificates.md) |
| **Component down** | When Docker, Caddy, Authelia, Valkey (the sign-in sessions) or CrowdSec has not worked for two minutes | critical | [Below](#a-component-is-down) |
| **Configuration change failed**, **Override suspended**, **Not on the apps network** (Caddy) | At once | warning | Open **Proxy & SSO**, which says why. The previous configuration still runs, and Marineris tries again by itself for the apps network |
| **DNS profile test failed** | When the last test of a profile failed | warning | Correct the profile in **DNS profiles**, then choose **Test** |
| **Automatic update failed** | At once | warning | [Updates of your apps](updates.md). Close it by hand, or update the stack |
| **Sending fails** | When every message to a Destination has failed for an hour | warning | [Below](#reminders-and-messages-that-do-not-get-through) |

The three Alerts about a service have a **Logs** link, straight to its
[log](#reading-the-logs-of-your-apps): on the page of its stack, or in the **Containers** page for a container that Marineris
does not manage. There is none once the container is gone: its log went with it.

"At once" means at the next check: there is one every ten seconds. The thresholds are those of a
new installation: [you choose them](#choosing-what-opens-an-alert). In the settings, the three Alerts
about **Proxy & SSO** are one type, "Configuration not applied".

What cannot be read changes nothing. While Docker does not answer, there is one Alert, about
Docker, and those of the services stay as they are. A disk that hangs keeps its Alert, and so
does a certificate while Caddy does not answer.

**Mute** an Alert about a problem you know of. It stays on the pages, with the name of who
muted it, but the bell no longer counts it and nothing more is sent about it. **Unmute**
undoes that. Muting ends when the Alert closes: if the problem comes back, it opens a new one.

**Close** exists for a failed Automatic update only: it is about something that already
happened. Closing it closes its notice on the page of the stack too.

### The Alerts of a service

Every container is watched, those that are in no stack included. Marineris's own are not:
"Component down" is about them.

- **What somebody asked for opens nothing**: a stop, in Marineris or with `docker stop` or
  `docker kill`, a deployment, "Recreate", a rename, an Update. Nor does a task that ends with
  exit code 0.
- **A loop** counts the ends with an error. An end with exit code 0 counts only when Docker
  itself starts the container again, because of its restart policy: a task that something else
  runs every few minutes is not a loop.
- **"Out of memory"** says that the container, or one of its processes, was ended for lack of
  memory: raise its memory limit, or find out what uses so much. Docker sometimes misses it: an
  "exit code 137" alone, when nobody killed the container, often has the same cause.
- **One Alert at a time** for each service. It changes when the problem does.
- **It closes** once the service has run for five minutes without the problem, or is stopped
  on purpose or removed.

Marineris remembers what it last saw of each container. One that ran before Marineris, Docker
or the server started again, and no longer does two minutes later, is an Alert that says that
nobody saw why. A container that Marineris never saw running, such as one you stopped months
ago, opens nothing.

**A limit.** When nobody saw a container end, the exit codes 0, 130 and 143 open nothing: they
look like a stop that was asked for. Shutting the server down ends most containers this way. A
service **without a restart policy** then stays down without an Alert: give
`restart: unless-stopped` to those that have to come back.

### A Network share could not be mounted

Docker tries once to start a service whose Network share is on a machine that is off, and does
not try again, whatever the restart policy says. Marineris starts nothing by itself either: turn
the machine on, then choose **Start** on the page of the stack. If the share still fails, the page
[says why](storage.md#messages-and-what-to-do). The Alert names the volume, never the address: the
messages leave the server.

- It opens whatever the service ended with before, also when a deployment could not start it for
  the first time. It closes once the service has run for five minutes, or is removed. Choosing
  **Stop** does not close it, since nothing runs: mute it, or
  [leave the service out](#choosing-what-opens-an-alert).
- When the server starts, Docker answers nobody until it has given up on every share: about three
  minutes for an NFS machine that does not answer. "Component down" may say so meanwhile.
- A service **without a restart policy** is not started with the server: nothing tries its share,
  and no Alert names it.

### A component is down

The names of the containers are `marineris-caddy`, `marineris-authelia`, `marineris-valkey`,
`marineris-crowdsec` and, for Docker, `marineris-socket-proxy`, through which Marineris reaches
it. On the server, see how they do, read the log of the one concerned, and start again what is
stopped:

```sh
cd /opt/marineris/src/deploy
sudo docker compose ps -a
sudo docker logs --tail 50 marineris-authelia
sudo docker compose up -d
```

Without Authelia or Valkey, nobody signs in through the portal: use the
[break-glass access](runbooks/break-glass.md) to open Marineris. CrowdSec that you turned off
is not down.

## Choosing what opens an Alert

**Alerts** → **Settings**. Saving asks you to confirm your identity.

- **Each type, on or off.** Turning one off closes its open Alerts at once; the history says
  why. If the problem is still there when you turn it on again, a new Alert opens.
- **The threshold of the disks**, 90 % unless you change it, for every disk Marineris follows.
  The Alert closes 2 points lower. It is critical from 95 %, or from the threshold if you
  choose a higher one.
- **The threshold of the memory**, 95 % unless you change it. The Alert opens when the average
  over ten minutes is above it, and closes when the average over five minutes is below it: a
  short peak opens nothing. While nothing is measured, it neither opens nor closes.
- **Services left out**, such as a test app: they never open an Alert of a service. One stays
  left out when you rename its stack, and is forgotten when you delete the stack.

## Alerts by e-mail

There is nothing to set up beyond the Server e-mail (**Proxy & SSO**): Marineris then sends
its Alerts to its Administrators.

- **Who gets them**: every Administrator who has an e-mail address and is not disabled, one
  message each. Each of them can turn these e-mails off in **Account** → **Alerts**. When no
  Administrator has an address, they go to the address of the certificates.
- **Which ones**: **Alerts** → **Settings** → **Where Alerts are sent**, for the critical
  Alerts and for the warnings apart. A field left empty means the web interface only. The
  same card says whether e-mail can go out, why not, and when one last did.
- **When**: about a minute after an Alert opens or becomes critical, and after it ends. What
  happens within that minute is one message. An Alert that is already over by then gives a
  single message, "Resolved", with both times. One about a configuration, an Override or a DNS
  profile waits until it is two minutes old, and says nothing if it is corrected before.
- **What is never sent**: anything about a muted Alert, its end included, and the end of an
  Alert closed because you turned its type off or left its service out.

A message holds the name of the server, the level, what is wrong and with what, a figure such
as "92 %" or "exit code 137", the times, and a link to the Alerts page when the web interface
has a public address. It never holds logs, IP addresses, Usernames or error texts: open the
page for those. The times are in the time zone of the daily check for Updates.

When e-mails do not go out, send a test e-mail from **Proxy & SSO** to see why.

## Alerts sent to webhooks

A webhook is an address outside Marineris that it sends messages to, in the format of the app
that receives them.

1. In **Webhooks**, choose **New webhook**: its format, its address, and a token if it has one.
   Marineris asks you to confirm your identity. The address and the token are encrypted: only
   the scheme and the host are shown afterwards.
2. Choose **Send a test**. The page says how it went.
3. In **Alerts** → **Settings** → **Where Alerts are sent**, choose it for the critical Alerts,
   for the warnings, or for both. **Until then, nothing but tests is sent to it**, and it is
   marked "Not used".

The messages say the same as the e-mails, at the same times.

- An Alert goes to every Destination of its level. One that becomes critical goes to those of the
  critical Alerts, as a new one.
- One whose level goes down is not sent again, unless nobody had been told yet: it then goes to those
  of its new level.
- Its end goes where the Alert was sent, and nowhere else.
- Deleting a webhook takes it out of both levels. If it was the only Destination of a level, those
  Alerts are then on the web interface only.

### The formats

| Format | Address | Token | Priority: critical, warning, resolved |
|---|---|---|---|
| **ntfy** | That of the topic: `https://ntfy.sh/my-topic` | An access token, if the topic asks for one | 5, 3, 3 |
| **Gotify** | That of the server, without `/message`: `https://gotify.example.com` | That of an application (**Apps** in Gotify). Required | 8, 5, 2 |
| **Discord** | The webhook URL of a channel: its settings → **Integrations** → **Webhooks** | None: it is in the address | A colour: red, orange, green. Nobody is mentioned |
| **Generic JSON** | Any: that of your program | Optional, sent as `Authorization: Bearer …` | See [below](#generic-json) |

- On ntfy.sh and other open servers, **whoever knows the name of a topic can read it**: choose one
  that is hard to guess, or a topic that asks for a token.
- A message about several Alerts has the priority of the most serious one that is still open. One
  that is too long for the app is cut after a whole Alert, and says how many are left out.
- In ntfy and Gotify, choosing the message opens the Alerts page; in Discord, its title does. This
  needs a public address for the web interface.
- Any answer from 200 to 299 is a success. Redirects are not followed.

### Where a webhook may lead

| Address | How | Who adds it |
|---|---|---|
| **The internet** | HTTPS only | any Administrator |
| **A route of this server**, such as your own ntfy or Gotify | HTTPS only. The route has to be on and **Public**, each time a message goes: the app signs in by its own token. Its certificate has to be a real one, not one of the staging servers | any Administrator |
| **The local network or a VPN** | Tick **On the local network**. HTTP is accepted, but what is sent can then be read on the way, the token included | the Owner |

- **A webhook on this server cannot announce that Caddy or the server is down**, since it goes
  through them. Choose another Destination too, and set up a [Heartbeat](#heartbeat-when-the-whole-server-is-down).
- Never reached: the web interface, the sign-in portals, and the networks of Docker. To send to an
  app that runs here, give it a Public route.
- Every Administrator may test a webhook of the local network, choose it as a Destination or delete
  it.

### Generic JSON

Marineris sends a `POST` with a body like this one:

```json
{
  "version": 1,
  "server": "Mars",
  "event": "opened",
  "link": "https://marineris.example.com/alerts",
  "alerts": [
    {
      "id": "41",
      "event": "opened",
      "level": "critical",
      "type": "service_stopped",
      "title": "Service stopped",
      "subject": "jellyfin of media",
      "value": "exit code 137, out of memory",
      "opened_at": "2026-12-29T04:12:00+01:00",
      "resolved_at": null
    }
  ]
}
```

| Field | What it holds |
|---|---|
| `version` | `1` |
| `server` | The title of the Hub |
| `event` | That of the whole message: `opened` if one of its Alerts opened, else `reminder`, else `resolved`. `test` for a test, whose `alerts` is empty |
| `link` | The Alerts page; empty when the web interface has no public address |
| `alerts[].id` | The same from the opening of an Alert to its end. When the problem comes back, the new Alert has another one |
| `alerts[].event` | `opened`: it opened or became critical. `resolved`: it is over. `reminder`: it is still open |
| `alerts[].level` | `critical` or `warning` |
| `alerts[].type` | One of the types below |
| `alerts[].title`, `subject`, `value` | The words of the other formats: what is wrong, with what, and a figure. `value` is empty when there is none, and once the Alert is over |
| `alerts[].opened_at`, `resolved_at` | RFC 3339. `resolved_at` is `null` while the Alert is open |

The types: `service_stopped`, `service_looping`, `service_unhealthy`, `disk_full`, `memory_full`,
`certificate_late`, `component_down`, `configuration`, `dns_profile`, `automatic_update_failed` and
`sending_fails`.

**You can rely on this format**: within version 1, fields and types may be added, never removed nor
given another meaning. Ignore those you do not know, and decide on `type`, `level` and `event`, not on
the texts. The same message can come twice, when Marineris did not get the answer to
the first one.

## Reminders, and messages that do not get through

**Once a day**, each Destination gets one message with all of its Alerts that are still open, but
the muted ones. It comes a day after it was last told of one of them. A Destination you have just
chosen gets the Alerts that are already open this way too.

**A message that fails is sent again** 1, 3, 7, 15, 30 and 60 minutes after the first try,
whatever the refusal: you may be repairing a route or a token meanwhile. Each try says how things
are then, and a restart of Marineris loses nothing. After the last one it is dropped, and an Alert
that is still open is in the reminder of the next day.

**After an hour of failures**, the warning **Sending fails** opens. It says which Destination
fails and why, such as "it answers HTTP 403". It is sent to the other Destinations of the
warnings: choose at least two there, or the warning is on the web interface only. It closes as
soon as something gets through, a test included: once the Destination is repaired, send a test. It
also closes when no level uses the Destination any more. Having no way to send e-mail at all, such
as no Server e-mail, opens nothing: the settings say so.

## Heartbeat: when the whole server is down

Marineris cannot announce its own failure. An outside monitoring service can, such as
[Healthchecks.io](https://healthchecks.io): Marineris calls it every minute, and it warns you
when the calls stop.

1. On the service, create a check that expects a call every minute, with a few minutes of
   grace, and copy its address. On Healthchecks.io: **Period** 1 minute, **Grace Time**
   5 minutes, so that an upgrade of Marineris warns nobody. The address looks like
   `https://hc-ping.com/…`.
2. In **Alerts** → **Settings** → **Heartbeat**, paste the address and choose **Save and
   call**. Marineris asks you to confirm your identity, calls it at once and says how it went.

Marineris makes a `GET` that says nothing but that it was made. The address uses HTTPS and is
on the internet. It cannot be a route of this server, which
would stop with it. The Owner can also choose a machine of the local network, over HTTP if
needed. The address is encrypted: only its scheme and its host are shown.

The card shows the last success and the last failure. A failed call opens no Alert: the
outside service is the one that warns. The calls also stop when Marineris runs but has not
finished checking the server for two minutes. They go on while Docker is down, which has its
own Alert.

## Reading the logs of your apps

What a container writes appears by itself, as it writes it. Only Administrators read the logs,
and those of Caddy and Authelia are for the Owner and Proxy & SSO Administrators: they may quote
an Override.

### Where they are

| To read | Open |
|---|---|
| **A service** | Its stack, the service, then the **Logs** tab. If it has several containers, their lines are merged, with the name of the container in front; the list above chooses one of them |
| **A whole stack** | Its stack, then **Logs · all services** in the list on the left. The lines are merged by time, with the name of the service in front |
| **One container**, also one that Marineris did not make | **Containers** → **Logs** |
| **The cause of an Alert** | The **Logs** link of the Alert, when it is about a service |

Each of them has an address of its own: you can reload it or bookmark it.

### Reading

The word above the log says how it goes: **Live**, **Paused**, **Reconnecting** (the lines stay,
and it tries again by itself) or **Stopped** (no container runs; it goes on when one starts).

- **The last 500 lines** come first. **Load earlier lines** goes back to 2,000, then 5,000, the
  most a page keeps. Very long lines make it fewer. To go further back, download the log.
- **Scroll up** to read in peace: lines still arrive, and a button says how many are new and
  leads back to the end. **Pause** freezes the screen until **Resume**.
- **Filter** keeps the lines that hold a text, in capitals or not, among those loaded. It says
  how many, such as "12 of 500 lines". It also looks at the name in front of the lines, when
  there is one.
- **Time** shows the time of each line, in your own time zone; point at it for the date.
  **Wrap** folds the long lines. Your browser remembers both.
- **A red "!"** marks a line of the error output. Many apps write ordinary messages there too.
- **The colours of the app** are shown when they are among the 16 basic ones of a terminal.
- **A stop, a start or a replacement** leaves the lines in place and adds a mark with its time.
  The view goes on with the new container, so you can watch a deployment or an Update from there.
- **A hidden tab** stops reading, and catches up when you come back to it.

When lines are missing, the log says so where they would be: "1,200 lines skipped", or "Lines are
missing here" when nobody knows how many. For one container, it points to the download of the whole
log, which has what Docker still keeps of them. That happens:

- when the containers of a view write more than about 1,000 lines, or 640 KB, a second for more than
  a moment. The newest are shown, and the containers are never slowed down;
- after a long absence, when more than 5,000 lines were written meanwhile;
- when you stay higher up, or in Pause, while thousands of lines arrive.

A line of more than 16 KB is cut on the screen. The download of the whole log has these lines whole, and those that were skipped.

### What Docker keeps

Marineris stores no log: it shows what Docker still has.

- **The log goes with its container.** After an Update, "Recreate" or a changed Compose file, the
  container is a new one. The lines of the former one stay on your screen, and are gone once you
  leave: save them before, with **Download the lines shown here**. A restart keeps the log.
- **A log can fill the disk.** Unless told otherwise, Docker usually keeps everything a container
  writes, without a limit. Set one in the Compose file, for each service:

  ```yaml
  services:
    app:
      image: example/app
      logging:
        driver: json-file
        options:
          max-size: "10m"
          max-file: "3"
  ```

  Docker then keeps 30 MB at most, and drops the oldest. Saving the file is not enough: the
  service needs a new container, which **Apply changes** makes, and its log so far goes.
- **For every container made from now on**, whatever its Compose file, set the same in
  `/etc/docker/daemon.json` on the server, then restart Docker, which can stop your apps for a
  moment:

  ```json
  {
    "log-driver": "json-file",
    "log-opts": { "max-size": "10m", "max-file": "3" }
  }
  ```

- **With the logging driver `none`**, there is nothing to read, and the page says so.
- **The files an app writes by itself**, in its container or its volumes, are not in this log.

Marineris's own containers already have a limit: 50 MB each.

### Downloading a log

- **Download the whole log**, for one container: all that Docker keeps, whatever its size. Each
  line begins with its time in UTC, and has no colour.
- **Download the lines shown here**, for a stack, several containers or one that was replaced:
  the lines loaded in the page, those that the filter hides included.

**A log may contain secrets**, such as a password or a token that an app wrote. Marineris hides
none of them: read the file before you share it.

A download that is cut is shown as failed by your browser: start it again. It is cut when you sign
out or lose the right to read the log, within a few minutes at most, and when your browser takes
nothing for one minute: do not pause it. A very slow connection may have the same effect.

### Limits

| | At most | Past it |
|---|---|---|
| Logs open at once, for each Administrator | 10. A hidden tab does not count | The page asks you to close a tab |
| Containers whose logs are read at once, for the whole server | 100. One that two people read counts twice, and a stopped one counts too | The log is not opened: close a tab that shows one, or open one service instead of the whole stack. A container that starts later is named in the log as not shown, and comes within a minute once there is room |
| Downloads of whole logs at once, for the whole server | 3. Each one also counts as an open log of one container | The page asks you to try again once one is over |

After such a message, open the log again: it does not come back by itself.

**What 100 containers stand for.** Marineris reads the logs through a small component, the socket
proxy (`marineris-socket-proxy`), whose memory is limited on purpose. A hundred containers that
each write 400 lines a second take less than half of it. It gives way when about a hundred
containers all write **as fast as they can**, such as apps stuck in a loop of errors, and someone
has the logs of all of them open at once; it once did with 70. Docker then starts it again by itself. Your apps are not touched, but for
a moment Marineris cannot reach Docker: the logs say "Reconnecting" then go on, lines can be
missing, and the downloads under way fail. If it happens, open the log of one service instead of
the whole stack, and stop the containers that write without end.

## What is measured, and how to read it

| Figure | Of the server | Of a service or a container |
|---|---|---|
| Processor | The share of all the processors that was busy | Its share of **the whole server**, so you can add and compare services. 100 % is every processor: on a server with 4 of them, a service that keeps one busy shows 25 %, where `docker stats` shows 100 % |
| Memory | The memory in use, without what the system can take back at once | The figure of `docker stats`: the memory in use, without the inactive file cache. The **limit** is shown if the service has one |
| Network | What goes in and out of the server, per second | What goes in and out of its own networks, per second |
| Disk | The space used, and the size | Not measured |

- **A service, not a container.** The history goes on after an Update, "Recreate" or "Apply
  changes", and while the service is stopped. If a service has several containers, their
  figures are added up.
- **An empty space** in a graph is a time when nothing was measured: the service or
  Marineris was stopped, or Docker did not answer. It never means zero.
- **Average** covers only the time that was measured. A backup that runs for ten minutes
  each night can therefore be high in the list of the services using the most.
- **Highest average**: over 7 and 90 days, only averages are left (see below). A peak of
  a few seconds was higher than the figure shown.
  This figure can be above the line itself, whose points cover a longer time.
- **A network of its own.** A service that uses the network of the server, or of another
  service, has no figures of its own. The page says where to look instead.

## How long it is kept

| Period | One point every | Made from |
|---|---|---|
| 1 hour | 10 seconds | the measurements themselves, kept for 24 hours |
| 24 hours | 5 minutes | the same |
| 7 days | 30 minutes | averages of 1 minute, kept for 7 days |
| 90 days | 6 hours | averages of 15 minutes, kept for 90 days |

The history of a stack follows it when you rename it, and is deleted with it. That of
anything else, such as a service you remove from its file or a container that is in no
stack, goes once it is 90 days old.

## What it costs

Measured on a server with 24 processors that runs 33 containers doing nothing, with 90 days
of history:

| | Cost |
|---|---|
| Processor, Marineris | Less than 0.5 % of **one** processor, everything Marineris does included. A third of it is the watch for the Alerts |
| Processor, Docker answering | 1.5 to 2 % of one processor |
| Memory, Marineris | 45 MB. The Alerts add about 1 MB. More for a few minutes after Marineris checks a password: that takes 64 MB, on purpose |
| One round of measurements | less than 0.05 seconds, every 10 seconds |
| Disk, measurements | **about 60 MB for 30 services**, or 2 MB for each one. It stops growing after 90 days |
| Disk, Alerts | Next to nothing: 1 MB for 3000 Alerts, deleted 90 days after they closed |

The history of the measurements is in a file of its own, `measurements.db`, in Marineris's data folder
(`/opt/marineris/data`). It holds nothing else, and losing it is harmless: **you may leave
it out of your backups** ([how](runbooks/backup-restore.md#backup)). The Alerts, their settings and
the webhooks are in the main database, which has to be in them.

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

## Troubleshooting

| What you see | Why, and what to do |
|---|---|
| "Nothing was measured during this time" | The service did not run then, or Marineris started a moment ago: the first figures take 20 seconds. Choose a longer period |
| A gap in every graph | Marineris, or the server, was stopped |
| A gap for the containers only | Docker did not answer. The log of Marineris says so: `sudo docker logs marineris` |
| No memory for any container, but the rest is there | The system does not count the memory of containers. On a Raspberry Pi, for example, this has to be turned on in the start options of the system |
| "Only what goes through Marineris's own container" | The `compose.yml` in use does not give Marineris the network counters of the server. Install the one of your version: [Upgrade](runbooks/upgrade.md), step 4 |
| The history starts again from nothing | The file was damaged, or was made by a version of Marineris with another format, also when you go back to an older version. The former one is kept as `measurements.db.old`, one at most: you can delete it. If there is none, look at the clock (next line) |
| The history disappeared after a change of the clock | A clock set far ahead makes everything look too old, and Marineris deletes it. It cannot come back. Set the clock right: the history starts again |
| New figures are missing, on every graph | The file cannot be written, often because the disk is full. The log of Marineris says so once: `sudo docker logs marineris`. The measurements start again by themselves once there is room |
| A log stays empty | The app writes nothing there: some write to files of their own instead ([what Docker keeps](#what-docker-keeps)) |
| "Lines are missing here", "skipped", or a log that is refused | [Reading](#reading) says why lines are missing, [Limits](#limits) how many logs can be open |
| You stay signed in while the page is open | The Status dashboard asks for new figures by itself, which counts as activity, as a live log and the widgets of the Hub do. Your session does not end after its usual time without activity. Close the page, or log out, when you leave |
