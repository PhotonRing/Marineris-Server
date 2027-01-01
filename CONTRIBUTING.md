# Contributing

## Development setup

Requirements: Go (version in `go.mod`), Node.js 26, Docker with compose.

```sh
mise install                       # optional: Go, shellcheck, gitleaks and Trivy, pinned (https://mise.jdx.dev)
scripts/install-git-hooks.sh       # gitleaks + forbidden-files pre-commit hook
make ui                            # build the web UI into internal/webui/dist
make test                          # unit and security tests (race detector)
make lint                          # golangci-lint (incl. gosec)
scripts/check.sh                   # the checks to run before a push, side by side
scripts/check.sh --browser         # the same, with the browser tests of the UI and of the demo (Playwright)
node scripts/repeat-changed-tests.mjs  # the tests you changed, many times, on 4 processors
make integration                   # full stack with a test ACME CA
test/integration/run.sh --keep <part>  # some parts, on a stack that stays (--down removes it)
```

`docs/testing.md` explains the stack that stays.

Run the UI with live reload against a local server:

```sh
make dev-server    # Marineris on 127.0.0.1:8081 with a throw-away data dir
cd web && npm run dev
```

## Rules

- **No secrets in the repository.** Real configuration lives in the
  git-ignored `data/` folder; ship `.example` files. The pre-commit hook and CI
  run gitleaks on every change.
- **Every new API endpoint** goes into the route table (`internal/api/routes.go`)
  with the least access level that works. The golden file
  `internal/api/testdata/routes.golden` must be updated
  (`go test ./internal/api -run Golden -update-golden`) and the change reviewed:
  it is the attack surface.
- **Every value written into a generated configuration** must go through an
  allow-list validator in `internal/validate` (with a fuzz test), never through
  escaping. Lint bans compiling regular expressions in `internal/authelia`
  and `internal/caddy` for that reason.
- **A change to who may reach what** (route access, roles, Groups, sign-in)
  also updates `docs/threat-model.md`, `docs/testing.md` and `GLOSSARY.md`.
- **Picking several existing items** (Users, Groups, routes…) uses the
  searchable `web/src/components/MultiSelect.svelte`; a short, fixed list of
  options stays a set of checkboxes.
- **A test on the real stack** needs no list to run: a part of
  `TestStack` on its own line, or a file in `test/e2e/stack/`. Add its duration
  to `scripts/ci-durations.txt` to keep the jobs balanced.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/)
  (`feat:`, `fix:`, `test:`, `docs:`, …). Pull requests are squash-merged, so
  the PR title is the commit that lands on main: the PR title workflow checks
  it (a release PR is `chore(release): X.Y.Z`). User-visible changes get an entry
  under *Unreleased* in `CHANGELOG.md`.
- Branch names are descriptive (`phase-2-users-ui`, `fix-cert-renewal-alert`).

## Releases

Releases are automatic: see the top of [CHANGELOG.md](CHANGELOG.md). After a
release, the workflow deletes every branch whose work is already in `main`.

The release pull request:

- adds the version's section to `CHANGELOG.md`, with the upgrade steps and
  absolute links only (the section becomes the body of the GitHub release);
- bumps the version examples in `deploy/.env.example` and `docs/install.md`;
- ticks the Roadmap item it completes in the README (`✅ X.Y.Z` in the
  Roadmap table) and updates the README's status note;
- leaves the demo alone: it reads its version from `CHANGELOG.md`;
- waits for two checks of the final code on a real stack, which its CI does not
  run: `scripts/check-real-stack.sh`, every test there is, and
  `test/upgrade/run.sh`, which upgrades the last published version to it.

When a release fixes a vulnerability, its details stay private until the images
are published, so that nobody learns of it before being able to upgrade:

1. The branch, commits, pull request and `CHANGELOG.md` section stay neutral:
   they say "security release, upgrade now", the new rules and the upgrade
   steps, never what was possible before.
2. The details go into a draft
   [security advisory](https://github.com/PhotonRing/Marineris-Server/security/advisories):
   affected versions, impact, fixed version.
3. Publish the advisory once the GitHub release exists.

When a release changes what the hub looks like, regenerate the README's
picture from the demo: `npm run build:demo` in `web/`, then
`npm run screenshots` in `test/e2e/` (it writes `docs/images/hub.webp`).

By contributing you agree that your contributions are licensed under the
AGPL-3.0.
