# Testing strategy

Every layer is tested against the real thing whenever possible. Everything
below runs in GitHub Actions (see [When the CI runs](#when-the-ci-runs)).

| Layer | What | Where | Command |
|---|---|---|---|
| Unit | Crypto, store, auth (RFC 6238 vectors), validators, config builders, policy, apply/rollback engine | `internal/**/*_test.go` | `make test` |
| API security | Golden route table; every route × anonymous / missing CSRF / foreign origin / no Origin / cross-site / stale step-up; login, MFA, replay, throttling, fixation, enumeration; secrets never returned; failed apply reverts the DB; with the Hub open to Visitors, every endpoint and page tried against the paths Authelia lets through | `internal/api/*_test.go` | `make test` |
| Updates of stacks | With a stand-in for Docker whose containers follow a script, the real registry client against a stand-in registry over HTTPS, and a clock the tests move: each way an Update succeeds, fails and returns, what is deleted and what is not, a restart of Marineris at each step, the daily check, Automatic updates and what skips a stack, the news of a version. The daily check and Automatic updates are only tested here: the real stack covers the Updates they start | `internal/api/stack_updates*_test.go`, `automatic_updates_test.go`, `update_checks_test.go`, `daily_check_test.go`, `new_version_test.go`, `internal/registry` | `make test` |
| Fuzzing | Hostnames, paths, folders, upstream URLs, sealed values, password hashes, compose pre-scan, Caddy JSON injection, the values and texts of Overrides, the names of the Server e-mail, the titles shown to Users, the client IDs, Callback addresses and secret hashes of OIDC clients, the addresses and ranges of Bans, the names of images, the addresses and tokens of webhooks, the lines of logs, what the form of a Network share writes and reads again | `Fuzz*` | `make fuzz` (CI: seed corpus with the unit tests, 4 min each weekly, in 4 parallel jobs). A test fails when a validator of `internal/validate` has no fuzz test |
| Real binaries | Generated Caddy config through `caddy validate` (every module and field exists), then run in the real Caddy with a stand-in for CrowdSec: the page of a banned visitor on every site, those of an Override included, and every other error unchanged; generated Authelia config through `authelia validate-config` | `TestCaddyValidate`, `TestCaddyServesTheBannedPage`, `TestAutheliaValidateConfig` | CI job *real-tools* |
| Browser e2e | Setup wizard, login, wrong credentials, every page without CSP violations, **passkey registration and login** with a virtual authenticator, cookie flags, the Visitors' Hub without Authelia in front (an Invite, Sign in, log out) | `test/e2e` | `make e2e` |
| Browser e2e, whole stack | Against `deploy/demo/demo.sh up` (Caddy, Authelia, Valkey): [the list](#in-the-browser-on-the-whole-stack) | `test/e2e/stack` | `test/e2e/stack/run.sh` (CI job *e2e-stack*) |
| Integration | The real compose stack with a test ACME CA (Pebble + DNS): [the list](#in-the-integration-suite) | `test/integration` | `make integration` |
| Presets with the real apps | Grafana, Paperless-ngx, Forgejo, Gitea and Vaultwarden, set up only with what the OIDC clients page shows, then signed in to with a browser: a User admitted, one off the Allow-list, one without an e-mail, one who already has an account in the app | `test/presets` | `test/presets/run.sh`, by hand before a release that changes a preset (not in the CI) |
| Upgrade | The stack of a published version, with its own compose file, upgraded to this checkout: first the images alone, with the old compose file, then the new file. Routes, settings and an open session kept, the measurements started with the images alone, no Alert opened (a container that ended with an error before the upgrade is there), an app still served, the daily check on, nothing automatic, Updates refused while the compose file is older than 0.2.8, then made. A stack whose mounts are in the long syntax: its file is the same to the byte, and its container is not replaced, not even by "Apply changes" | `test/upgrade` | `test/upgrade/run.sh`, by hand before a release (not in the CI) |
| Static analysis | golangci-lint (gosec, errorlint, staticcheck…), svelte-check, shellcheck, hadolint, actionlint-clean workflows | `.golangci.yml` | `make lint` |
| Supply chain & secrets | gitleaks (full history), govulncheck, npm audit, Trivy (images and IaC), CodeQL (Go, JS) | `ci.yml` | CI |
| Dynamic scan | OWASP ZAP baseline on both listeners, failing on missing security headers, cookie flags, information leaks | `ci.yml`, `.zap/rules.tsv` | CI |

Coverage gates (`scripts/coverage-gate.sh`) keep security-critical packages
above their minimums (validators 90 %, setup and the listeners' guard 80 %, …).

The tests of `internal/api` and `internal/configmgr` run in parallel (lint asks
for `t.Parallel()`): each has its own server, database and folder.

The browser tests on the whole stack take `test` from `test/e2e/stack/helpers.js`:
its `goto` and `reload` try again when Chromium drops the page because a container
restarted. A click that opens a page does not.

`test/integration/run.sh <part>...` prepares the stack, then runs only these parts
(`--list` prints them): those of `TestStack`, and the other tests of the folder. A new
behaviour is a part of its own, or goes in the part of its subject. A part removes the
stacks, routes and webhooks it made, and leaves no Network share mounted, no volume of one and no
server: the suite fails when one is left.

Every part runs on the oldest Docker Marineris supports (28): in the Docker of its own
below, and on GitHub's runners weekly. The first lines of a run say which. When the runners move on to 29, the minimum in the README follows.

### A stack that stays

While working on a change, `test/integration/run.sh --keep <part>...` starts the stack
once and leaves it up; `test/integration/run.sh --down` removes it. The next `--keep`:

- builds the images again, and replaces only the containers whose image or
  configuration changed;
- always gives the tests a new Marineris container with empty data, so parts run
  several times, in any order, also after a version with a newer database;
- also replaces Caddy and CrowdSec (with empty volumes) after a run that failed or was
  killed;
- starts a new stack when the certificates of the test CA are five days old, or when the
  line of a part in `stack_test.go` ends with `// needs a new stack` (none does today).

It works from any worktree: what the containers mount is copied to `~/.marineris-it`.
One run at a time: the others wait, and say who holds the stack (a lock in `~/.cache`,
freed by the system when the run ends or dies). A stack
this script did not make is never touched. The certificates are kept, so only a new
stack proves that they are issued: the CI uses one, as does `run.sh` without `--keep`,
which removes everything at the end.

### In a Docker of its own

Outside the CI, `test/integration/run.sh`, `test/upgrade/run.sh` and
`test/presets/run.sh` run in a privileged container with a Docker of its own,
`tests-of-marineris` (`test/isolated/run.sh`): the networks and containers that come
and go there cut no connection of a browser on this computer, and take none of its
names or ports. The CI runs them directly, on a fresh machine per job.

- It gets a copy of the checkout, uncommitted changes included, so it serves every
  worktree. Logs and screenshots come back to the usual folders.
- It sees 4 processors, as on the CI's runners (`TEST_CPUS=8` for another number), so
  that what is only slow there shows here too. It keeps its images and caches between
  runs: about 10 GB.
- It has Docker 28.0.4, as the CI's runners do: some failures only show on one version.
  `TEST_DOCKER=29` before a script gives it Docker 29, with its own images.
- `TEST_BOX=2` (3, 4...) uses another one beside it, on the next 4 processors.
  `scripts/check-real-stack.sh` runs the **whole** suite that way, with the browser tests
  of the real stack, on four at the same time: run it before pushing a change to the API,
  the stacks, `deploy/` or the suites themselves. A pull request's CI does not.
- `test/isolated/run.sh --stop` stops it, `--remove` deletes it with its volumes.
- `DIRECT=1` before a script uses this computer's Docker instead. The demo
  (`deploy/demo/demo.sh`) always does.

### Network shares

The servers of the shares are containers, but the kernel of the computer that runs the
tests mounts the shares: it needs the NFS and SMB clients (modules `nfs` and `cifs`).
GitHub's `ubuntu-24.04` runners have both, in their kernel's own package
(`linux-modules-*-azure`), and load them when a share is mounted. On a kernel without
them, the part is skipped and says `NOT TESTED`: run it elsewhere before a release.
A share is unmounted before its server is removed, or processes can stay blocked until the
computer restarts: a test cleans up its stack after calling the helper that starts the
server (`test/integration/share_servers_test.go`).

## What the real stack is tested for

One line per behaviour: a new test adds its own line, next to its subject.

### In the integration suite

- Setup, certificates issued, routing.
- Authelia forward-auth and header spoofing.
- An Authelia sign-in surviving Authelia's and Valkey's restarts.
- Authelia restarted with a Server e-mail and without it.
- A stack deployed through the socket proxy.
- What a service uses, read through the socket proxy: its share of the server's
  processor, the memory `docker stats` gives, its memory limit, none for a service
  without one, and a history that goes on after "Recreate" and follows a renamed stack,
  while a new stack of the former name starts without one.
- A service that uses the network of another: no figures of its own, and the name of the
  service to look at.
- The measurements of the containers outside the stacks: every one of Marineris's own, one on
  the network of the server, and the two of an outside project's service, added up.
- A live log through Caddy, Authelia and the socket proxy: each line comes within two
  seconds, a view of more than two turns has every line once, and what a stopped container
  and one without a log say.
- The logs of Caddy and Authelia, live and by download, by name and by ID: the Owner reads
  them, an Administrator who may not see the Overrides is refused, and each refusal is in the
  audit log.
- The live log of a stack of two services, merged by time, taken up again without a line
  lost or shown twice, and read again with more lines; that of one service alone.
- The live log of a service that is recreated, then restarted: the same view goes on, with a
  marker for each stop and start, and every line of the new container once.
- A hundred containers that write without end, shown in ten live views: Marineris and the
  socket proxy stay under three quarters of their memory (and threads, for the proxy), the lines still arrive within three
  seconds, and one more view or container is refused.
- A log of 700 MB, more than the memory of Marineris, downloaded through Caddy: every line is
  there. Then as many slow browsers as there may be: Marineris and the socket proxy stay under
  three quarters of their memory, one more is refused, one of them has the whole log, and
  the others are cut within a minute once their User signs out at the portal.
- A service that crashes is an Alert, until it runs again, also when the socket proxy
  restarted before it; `docker stop`, `docker kill`, a stop from Marineris and a task that
  ends are none.
- A service that crashes while Marineris is stopped is an Alert; one stopped on request just
  before is none.
- A service that Docker restarts again and again, one whose health check fails and one that
  exhausts its memory: an Alert each, with its level and its words.
- An Unsafe stack that waits for the Owner, is accepted, then deploys.
- A file written in a volume without a name, still there after "Recreate", after
  "Apply changes", after a rename, and after "Stop" then "Deploy"; the same for a named volume,
  also when the stack is renamed while stopped.
- A folder kept in memory, added from the Mounts tab, and one of the `tmpfs:` key given a size
  there: each has the size and the permissions asked for, and is empty after a restart.
- Routes that answer again after a rename of their stack, running or stopped, and
  after "Stop" then "Deploy", for containers the Routes page attached to the apps
  network.
- A renamed stack deleted with its volumes: the ones with and without a name are gone.
- A new stack under the former name of a renamed one: refused its volume, then, sharing
  it on purpose, deleted with its volumes while the renamed one runs or is stopped. The
  volume and its file stay, and go with their own stack.
- CrowdSec's container refused by both listeners, also once Docker has given
  Marineris a new address.
- A Ban listed, found by the search through its range too, enforced at the edge
  with its page (also while Marineris is stopped) and lifted through the API.
- An address refused by a captcha decision, found by the search.
- A scan that gives a Detection with its route, which opens on its requests, also when
  CrowdSec started before Caddy's log existed, as on a new installation.
- A Ban that lets the visitor through while CrowdSec is turned off.
- What holds while CrowdSec is stopped: the status, the Alert of the Status dashboard.
- The new password of CrowdSec's account taken.
- A Ban made through the API that refuses one visitor or range and no other.
- A Trusted address applied by CrowdSec's container: its Ban lifted, no new one
  possible, added while CrowdSec is stopped, still there once the container is
  recreated, removed, an allowlist made by hand untouched.
- Sharing turned off as CrowdSec itself reports it (also on new, empty volumes,
  with only the database left to know the choice) and on again.
- ntfy and Gotify, run as stacks behind Public routes, that receive the test of a webhook
  and show it, once their certificates are trusted; a route that is no longer Public; no
  webhook of the local network that reaches a network of Docker, also while Docker does not
  answer.
- The critical Alerts sent to a real ntfy behind its Public route: Authelia stopped, which opens its
  own Alert and no other, and a service that crashes, then the end of both, each with its priority.
- The Alerts sent by e-mail to a real mail server that asks for encryption (TLS, then STARTTLS)
  and a password: a service that crashes, then its end.
- The Heartbeat, called by its timer every minute, also while Authelia is stopped.
- A rejected configuration rolled back with traffic intact.
- The portal reached from a container that is only on the apps network, again
  after Caddy's container is recreated, and still without a way out to the
  internet.
- The Hub opened to Visitors: the home page, its files and the Visitors' API
  without a sign-in, the same and nothing more after the password alone, every
  other page and endpoint sent to the portal, and all of it once closed.
- With CrowdSec on, a Hub of fifty tiles with icons reloaded twenty times from a
  public address, by a Visitor then by a signed-in User: every request
  answered, nothing detected.
- An Update of one service, and one that fails: the image it ran before comes back
  and stays after "Recreate" and "Apply changes".
- A service returned by hand to the image it ran before its Update: its route answers,
  and "Apply changes" and "Recreate" keep that image although `pull_policy: always` asks
  for the one the registry still gives.
- After two Updates of a service, the image it ran first is deleted; its Previous image
  and an unrelated image without a name are still there. After a return, the image it
  left is deleted.
- NFS shares made by the request of the Mounts tab, from a server in a container
  (NFS-Ganesha, `test/integration/nfs`): an app reads and writes with version 4 and with
  version 3, cannot write in a read-only share, and sees one folder of a share; a second
  service uses the same share.
- A changed Network share applied once confirmed: a wrong address corrected, then the app
  reads; another folder, by recreating one service, with the other one that uses it. The
  volumes without a name, an ordinary volume and the files on the server stay, and a share
  that another stack uses is refused. So is one beside a `docker compose run` of the app that
  still runs; once it ended, its container and its volume stay.
- SMB shares made the same way, from a server in a container (Samba, `test/integration/smb`):
  an app that is not root reads and writes with the UID and GID asked for, and cannot write in
  a read-only share. Passwords with spaces, quotes, `$`, `#`, `\` and commas reach the server
  as typed; one that Docker would cut is refused. A wrong one is in no error, nor in the audit log.
- The password of an SMB account changed on the server: the new one, typed in the form, is
  applied once confirmed, after one with a mistake that the server refused. The volume without a
  name stays, and neither the error, the audit log nor the volumes hold a password. The share is
  then deleted with its stack, and the server still has the files.
- Shares that differ from ordinary volumes in "Volumes & networks", with their address: one that
  the file no longer declares is deleted alone, another with its stack, and the server still has
  the files of both.
- Network shares that cannot be mounted (connection refused, no answer, unknown name, unknown
  folder, account refused), deployed, started, restarted and recreated: each error names the
  share and the reason, with Docker's text below. An empty NFS share that refuses the files of
  the image: the error points to `nocopy`, and the app starts with it. An NFS machine that does
  not answer holds Docker for three minutes: it is not in the suite, its error was recorded on
  2026-12-31 (Docker 29.10.2) and is repeated in `internal/stacks/share_errors_test.go`.
  Tried once by hand the same day, deployed through Caddy and Authelia: the sentence came after
  3 min 1 s, and the page of the stack could be read meanwhile.
- A Network share whose server is off for a deployment, then while Docker starts again: an Alert
  names the share each time, Marineris starts nothing, and the Alert closes once the service
  runs. This part restarts Docker: it runs only in the tests' own Docker, and says `NOT TESTED`
  in the CI. Run `test/integration/run.sh share-alerts` before a release.
- Services that share the network or the processes of another, when that one alone is
  recreated, changed by "Apply changes", restarted, or stopped then started: they reach
  it again, keep their image and their volume without a name, and one that was stopped
  stays so.
- An Update concluded after Marineris restarts while the service is watched: the
  container stays. One returned after Marineris is killed while Docker replaces the
  container: its name, its volume without a name and the older image are there.
- With the socket proxy of 0.2.7's `compose.yml`, an Update is refused before any
  download; with this version's, it is accepted without a restart of Marineris.
- Other disks added in a `compose.override.yml`, as `docs/monitoring.md` says: a second
  filesystem is followed, a folder that is not on one is reported.
- A disk mounted in a folder of the server once an app runs: the app sees it where its
  mount follows later disks, and only there. One folder of a volume mounted by itself.
  What Docker refuses (a disk mounted privately, a sub-folder that is missing at a
  deployment, a restart, a start) is told in plain words, with Docker's text below.
- The socket proxy's deny list, and images tagged or deleted by their full ID only.
- Runtime hardening of every container.

### In the browser, on the whole stack

- An Invite accepted with an authenticator or a passkey (virtual authenticator).
- Sign-in through Authelia.
- What a non-Administrator sees and is refused.
- A disabled User's open session refused.
- A Reset link.
- A route Restricted to a Group: a User not on its Allow-list stopped by
  Authelia right after the password; Group membership changes taking effect on
  the next request, without signing in again.
- A shorter session and an Authelia Override applied while the Owner stays
  signed in.
- The Hub opened to Visitors: the apps shown to everyone, Sign in through
  Authelia to the full Hub, `/settings` straight to the sign-in.
- The Visitors' Hub asking only for what Authelia lets through, with the default
  brand and a custom one.
- With the Hub opened to Visitors: an Invite that ends on the full Hub, logging
  out that ends on the Visitors' Hub, a sign-in through another app, a session
  that ends while a page is open.
- An OIDC sign-in to a small app that is only on the apps network and trusts
  only the stack's CA (`oidc-app/app.mjs`):
  - Consent remembered when the User asks for it, claims received, a wrong
    Callback address refused, a replaced Client secret refused;
  - as a Public client, sign-in refused without PKCE and refresh tokens that
    work;
  - Restricted to a Group, then to a User too, then to an empty Allow-list: who
    is admitted signs in, everyone else is sent back to the app with
    `access_denied`;
  - a disabled User refused, and their refresh token dead while the others'
    work;
  - nobody signed in through a client that is off, nor by a token from before
    once it is on again.

## When the CI runs

Only one of the workflows tests code:

| Workflow | Runs | Does |
|---|---|---|
| `ci.yml` | each push to a pull request; weekly; from the release | every test and scan below |
| `release.yml` | when `CHANGELOG.md` changes on `main` | if there is a new version: `ci.yml` (skipped when the pull request passed every job on the same files within a day: `scripts/tested-tree.sh`), then signed multi-arch images, tag and GitHub release |
| `housekeeping.yml` | when a pull request closes; monthly | deletes merged branches and runs older than 30 days |
| `pr-title.yml` | on pull requests | checks that the title follows Conventional Commits |
| `pages.yml` | from the release; by hand | publishes the online demo on GitHub Pages |

To keep the answer on a pull request quick:

- A pull request does **not** run the suites on the real stack, nor the race detector on
  `internal/api`, and neither does a release. They run on the computer
  (`scripts/check-real-stack.sh`, `scripts/check.sh`), at the latest on the final code of a
  release, and in the CI weekly.
- A newer push cancels the run of the older one, except on a release branch,
  where it waits for the run under way (only the newest push waits).
  Documentation-only changes (`*.md`, `docs/`) only run lint and secret
  scanning.
- The `main` ruleset requires two checks: **CI result** (the last job of
  `ci.yml`, which fails when any job failed and passes when the others
  passed or were skipped) and **Conventional Commits title**. Auto-merge
  waits for them; force pushes and deleting `main` are refused.
- Each job runs only when its inputs changed (`scripts/changed-areas.sh`): a
  web UI change does not start the integration suite, a Playwright update
  only runs the browser tests, and so on. Changes to workflows or scripts run
  everything.
- The images are built **once** per run, side by side, for amd64 (an unchanged
  Caddy is not compiled again), then shared with the integration
  suite, the Caddy configuration check and Trivy.
- The two long suites, the integration one and the browser one on the whole stack, are
  spread over parallel jobs, each with a stack of its own. `scripts/ci-split.sh` finds
  the parts and the files by itself, and balances the jobs with the durations measured
  in `scripts/ci-durations.txt`: update that file when a job lasts much longer than the
  others. A part `run.sh` cannot find fails the suite. A browser file runs whole in one
  job: split one that gets longer than the others.
- The Go tests run in two jobs, `internal/api` apart; the browser tests in five, one for
  the UI on a real binary and four for the demo. Go stops a package after 10 minutes: a
  test that simulates days of measurements costs seconds there, so keep them short.
- Multi-arch images are only built by the release. Both images cross-compile
  instead of compiling under arm64 emulation, which took over 30 minutes.
- Merges to `main` start nothing but the housekeeping (and the release when
  the changelog changes): what was merged was already tested on the pull
  request. Weekly, every job runs on `main` with 4 minutes of fuzzing per
  target, the race tests of the busiest packages repeated five times and the demo
  tests twenty times. This is
  also the code-scanning baseline.

A test of the demo that fails, outside the weekly run, runs **once more** (`RETRIES` in
`ci.yml`). On the real stack, `RETRIES=1` does the same for the parts or the browser files
that failed, on a new one (`scripts/integration-parts.sh`, `test/e2e/stack/run.sh`). One that then passes does not fail the job: the
run's page names it as unstable or flaky. It is still a defect to fix. The weekly run
retries nothing, and fails on it. The UI tests on a real binary are not retried: they
follow one another on the same data.

A high or critical CodeQL alert left open fails **CI result** (job
*codeql-alerts*): fix it, or dismiss it on GitHub with the reason.

Before pushing, `scripts/check.sh` catches most failures locally. When the change
touches `web/`, `test/e2e/` or an answer of the API, run `scripts/check.sh --browser`:
the browser tests at the same time as the rest, in little more than a minute.

The CI's runners have 4 processors: a test that depends on speed or on chance often fails
only there. `node scripts/repeat-changed-tests.mjs` repeats the tests a branch adds or
changes (Go, demo, `web/`) on 4 processors, and the Go ones on a single one too. It leaves
out the parts on the real stack: run a new or changed one five times with
`test/integration/run.sh --keep <part>`.

The tests of what Marineris deletes in Authelia's database use the tables of a
real one, `internal/authelia/testdata/database-4.39.28.sql`: when Authelia is
updated to a version with other tables, take the `.schema` of the database it
creates and rename the file.

## Online demo

The demo on GitHub Pages is the real web UI built with `VITE_DEMO=1`
(`npm run build:demo` in `web/`): its API calls are answered in the browser
by `web/src/demo/backend.js`, from sample data shaped like real responses
(`web/src/demo/data.js`). None of it is in the normal build. The browser
tests in `test/e2e/demo` (`scripts/check-browser.sh demo`)
run in the CI with the other end-to-end tests.

The demo must refuse the Overrides the server refuses, in the same words. The
Go tests record their refusals in `internal/*/testdata/*refusals.golden.json`
(rewritten with `-update-golden`), and `web/src/demo/overrides.test.js`
(`npm run test:scripts`) compares the demo's with them. The findings of the
stack policy work the same way, with `internal/stacks/testdata/policy.golden.json`
and `web/src/demo/policy.test.js`. Callback addresses too, with
`internal/validate/testdata/callback_addresses.json` (written by hand) and
`web/src/demo/oidc.test.js`, and so does telling whether they are at the address
of the client's route, with `internal/api/testdata/callback_routes.json`,
and so do addresses and ranges, with `internal/validate/testdata/address_ranges.json`
and `web/src/demo/crowdsec/addresses.test.js`, and the special ranges that cannot
be banned, with `internal/validate/testdata/special_addresses.json` and
`web/src/demo/crowdsec/special.test.js`. The addresses of webhooks have two such
files, `internal/validate/testdata/webhook_addresses.json` and
`internal/webhooks/testdata/format_addresses.json`, and the types of Alerts are recorded
in `internal/api/testdata/alert_types.golden.json`.

The presets of the OIDC clients have no copy: the demo's build reads the
server's `internal/api/oidc_presets.json`. The CI does not run the apps
themselves: try a preset that is added or changed with the real app.

## Operational checks (runbooks)

The runbooks in `docs/runbooks/` describe how to verify the behaviour on your
own server, e.g. after an upgrade:

1. `docker compose ps`: every service healthy.
2. `curl -sI https://<ui-host>` → Authelia redirect.
3. Certificates page: every host valid, not staging.
4. Audit log: no unexpected failures.
