# Threat model

## Assets

1. **Host control.** Docker access equals root on the host.
2. **DNS credentials.** They can redirect your domains or obtain certificates
   for them.
3. **Admin identity**: password hash, TOTP secret, passkeys, sessions.
4. **TLS private keys** (Caddy's volume) and the master key.
5. **Availability** of the published applications.

## Adversaries

- Anonymous internet clients (scanners, credential stuffing, exploit kits).
- A compromised application container on the apps network.
- A malicious or careless compose file (copied from the internet, later from a
  marketplace).
- A stolen browser session or a malicious website visited by the admin (CSRF,
  clickjacking).
- Not in scope: root on the host, a malicious administrator, supply-chain
  compromise of Docker/Caddy/Authelia themselves (mitigated by pinning and
  scanning only).

## Trust boundaries and mitigations

| Threat | Mitigation | Tested by |
|---|---|---|
| Instance hijacked before setup | Edge serves only health/meta until setup; setup is local-listener-only and needs a one-time token from the logs/data dir; token rotates after 10 bad guesses; setup cannot run twice | `TestEdgeServesNothingBeforeSetup`, `TestSetupFlow`, setup unit tests, e2e |
| Password guessing | argon2id (64 MiB), per-IP and per-account exponential lockout on the edge, IP-only on the loopback listener (no lock-out of the owner), Caddy rate limit on `/api/auth/*`, CrowdSec | `TestLoginThrottlingAndEnumeration`, throttle tests |
| Account enumeration | Same error and same work (dummy hash) for unknown users | `TestLoginThrottlingAndEnumeration` |
| Second factor bypass / replay | TOTP mandatory; each time step usable once (atomic DB update); MFA token single-use with 5 attempts; recovery codes single-use; passkeys require user verification | `TestLoginFlowAndReplay`, `TestMFAAttemptLimit`, `TestRecoveryCodeLoginOnce`, `TestTOTPStepConcurrentSingleUse` |
| Session theft / fixation | 256-bit tokens stored hashed; `__Host-` cookie, Secure, HttpOnly, SameSite=Strict; idle (30 min) and absolute (12 h) expiry; regenerated at login; password change revokes other sessions | `TestSessions*`, `TestSessionFixation`, `TestPasswordChangeRevokesOtherSessions`, e2e cookie test |
| CSRF / cross-origin | Origin must be the UI origin, `Sec-Fetch-Site` must be same-origin, per-session CSRF header token, SameSite=Strict | `TestAccessMatrix` (every route) |
| Clickjacking, XSS | `frame-ancestors 'none'`, strict CSP (no inline script/style), SVG branding sandboxed, Svelte escaping | `TestSecurityHeaders`, e2e CSP check, ZAP |
| Sensitive actions with a stolen session | Step-up (password+TOTP or passkey within 10 min) for settings, credentials, deletions, rollbacks, unsafe stacks | `TestAccessMatrix` (step-up routes), `TestStepUpFlow` |
| Attack surface creep | Single route table with access levels; golden file must be updated and reviewed; only seven public endpoints allowed (the seventh serves the branding images) | `TestRouteTableGolden`, `TestOnlyExpectedRoutesArePublic` |
| Config injection (Caddy JSON, Authelia YAML, compose) | Allow-list validators for every value (hostnames, paths, names, URLs, Usernames, display names, e-mail addresses, Group names); configs built as data structures, never strings | validator tests + fuzzing, `FuzzRouteFieldsCannotInjectJSON`, `TestInvalidRouteNeverReachesDBOrCaddy` |
| Identity header spoofing behind Authelia | Remote-* headers deleted before Authelia's are copied, and on every site Authelia does not protect, the UI included. Routes cannot target the containers of Marineris itself. The UI trusts `Remote-User` as the sign-in only on the edge listener and only while Authelia protects the UI; a session opened that way never counts as a recent confirmation (sensitive actions still need a step-up), and ends when Authelia vouches for nobody or for someone else | `TestForwardAuthStripsSpoofedHeaders`, `TestUnprotectedUIStripsIdentityHeaders`, `TestPublicRoutesRemoveIdentityHeaders`, `TestRoutesCannotTargetMarinerisItself`, `TestAutheliaSignIn*`, `TestRemoteUserIgnoredWithoutAuthelia`, integration test |
| Session theft or forgery through Authelia's session store | Valkey is on an internal network shared with Authelia only, never published; password from a generated secret file (never on a command line or in the environment); administrative commands disabled (`-@dangerous`: CONFIG, FLUSHALL, DEBUG…); non-root, read-only, all capabilities dropped; session contents encrypted by Authelia | `TestHardening`, integration test (`sessionSurvivesRestarts`) |
| SMTP password of the Server e-mail stolen | Sealed at rest, never returned by the API, and used again only with the host and port it was typed for (changing either asks for it again). TLS or mandatory STARTTLS with a verified certificate, before signing in; removed from the errors shown and audited. Authelia reads it from an owner-only file, emptied when the Server e-mail is removed. Authelia has outbound access (`outbound` network) to reach the SMTP server | `TestTheSMTPPasswordIsNeverShown`, `TestTheSavedPasswordStaysWithItsServer`, `TestAFailedTestEmailSaysWhy`, `TestServerEmailReachesAuthelia` |
| An Authelia Override weakens sign-in | Only the Owner and Proxy & SSO Administrators write one (step-up, audited). Refused with the key named: access rules, the users backend, sessions, the Login ban, the password policy, the notifier, secrets, anything turning off or weakening the second factor, logs that would hold tokens, extra listeners and trusted certificates. Only known top-level keys and plain lowercase keys pass (Authelia remaps old names, splits keys at dots and ignores letter case); the checks run on the decoded YAML, and Authelia is given that data written out again. `authelia validate-config`, health check and rollback follow | `TestAutheliaOverrideRefusesWhatKeepsTheServerSecure`, `TestARefusedAutheliaOverrideNamesItsKey`, `TestAnOverrideAutheliaRefusesIsNotStored`, `TestWhoMayReadAndChangeTheOverride` |
| An Override's text reaches Administrators who may not see it | Sealed at rest; they are shown the generated configuration, also in the history, and a neutral sentence instead of errors that may quote the Override (API, history, Dashboard, server log); never in the audit log. Not covered: what Authelia itself writes to its container's log | `TestOverrideTextNeverReachesOtherAdministrators`, `TestOverrideChangesAreAuditedWithoutTheirText` |
| Adding a passkey to someone's Authelia account | The page that adds Authelia passkeys (on the portal's host) needs a ticket from a step-up route: 256-bit, single user, single portal host, single passkey, 5 min, spent by the first finish attempt, sent in a header (never in a logged URL). Its requests must come from a portal host; the passkey is verified by Marineris (relying party = the portal's host, user verification required) before Authelia's own import command stores it. The page and its endpoints exist on the edge listener only | `TestAddAutheliaPasskeyFromTheUI`, `TestAutheliaPasskeyRefusals`, `TestAddAutheliaPasskey`, `TestPortalPasskeyPageRoute` |
| Taking over an Invite or a Reset link | Four Ticket endpoints without a session, `/marineris-link/api/{read,totp,passkey,finish}`, on the edge listener only, served by Caddy on the portal of the UI's domain only, and accepting requests only from that origin (`Sec-Fetch-Site` same-origin). The link's token is the credential: 256-bit, stored hashed (looked up by hash, then compared in constant time), single use, valid 72 h, sent in a header from the URL fragment (never in a logged URL). Unknown tokens are throttled per address like passwords, wrong codes per link too; unknown, expired, used and revoked links get the same "link not valid" answer. The User exists only once a password and a second factor are set | `TestInviteLinkRefusals`, `TestLinkPageIsThrottledAndOnlyForThePortal`, `TestInviteFinishRefusesWeakPasswordAndWrongCode`, `TestInvitePasskeyRefusals`, `TestPortalLinkPageRoute`, e2e stack suite |
| Signing in with the credentials a Reset link replaces | While a Reset link is pending, expired or not, the User is signed out everywhere and refused at every sign-in (Marineris and Authelia, which sees the User disabled) until the link is used or revoked; only who may act on the User creates or revokes it, never on themselves | `TestResetLinkBlocksSignInAndEndsSessions`, `TestResetLinkCreateRules`, `TestRevokingAResetLinkRestoresOldCredentials` |
| An Administrator takes over another Administrator or the Owner | Only the Owner manages Administrators, the built-in Groups and ownership (step-up); an Administrator acting on another Administrator or the Owner (editing, disabling, deleting, resetting, Group membership, renaming or deleting a Group they are in) gets `owner_only`, audited. The Owner stays an Administrator, `admins` never empties, ownership goes only to an enabled Administrator. Only the Owner and Proxy & SSO Administrators (`proxy-admins`, Administrators only) change how Authelia protects the UI or roll back; refusals are audited | `TestAdministratorIsRefusedActingOnAnotherAdministratorOrOwner`, `TestNobodyButTheOwnerActsOnTheOwner`, `TestAdministratorCannotRenameOrDeleteAGroupOfAnotherAdministrator`, `TestOnlyTheOwnerChangesBuiltinGroupsAndOwnership`, `TestOwnershipHandover`, `TestProxyAdminsHoldsOnlyAdministrators`, `TestOnlyOwnerOrProxyAdministratorChangesUIProtection` |
| SSRF through "external host" routes | Loopback, link-local (cloud metadata), multicast, unspecified addresses refused | `TestUpstreamURL`, fuzz |
| Path traversal in static routes | Folder names allow-listed, no `/` or `..`; dotfiles hidden | validator tests, fuzz |
| Docker API abuse | Raw socket never mounted in Marineris; socket proxy allow-list (no exec, build, commit, archive, attach, swarm, plugins); only Marineris may connect; bind mounts limited to allowed roots | `TestSocketProxyAllowList` (integration) |
| Malicious compose file | Policy: no privileged, host namespaces, dangerous caps, devices, unconfined profiles, docker.sock or system paths, files outside the stack dir, include/extends of other files, builds, the reserved `io.marineris.system` label; process environment never interpolated; edits from the stack page re-checked before they are saved | stack policy tests, `TestInterpolationDoesNotSeeProcessEnv`, `TestStackServices` |
| A User reaches a Restricted route they are not on the Allow-list of | For each Restricted route, Authelia allows the Allow-list's subjects (`group:<name>`, `user:<username>`, each checked by the Group name or Username validator) with two factors, then denies everyone else on the same resource; most specific resources first. An empty Allow-list leaves only the deny. No implicit access: the Owner and the Administrators are refused unless on the Allow-list (directly or through a Group), and the route is not on their Hub. Authelia refuses right after the password, before asking for a second factor. Deleting a Group or a User removes it from every Allow-list (audited); Group membership changes take effect on the next request | `TestRestrictedRules`, `TestSubjectsUseTheNameValidators`, `TestAutheliaEnforcesTheAllowList`, `TestAUserListedDirectlyOpensARestrictedRoute`, `TestRestrictedRouteIsOnlyOnTheHubOfItsGroupsMembers`, `TestDeletingAGroupRemovesItFromEveryAllowList`, `TestDeletingAUserRemovesThemFromEveryAllowList`, `TestMembershipChangesTakeEffectOnTheNextRequest`, `TestUpgradeTurnsAdminsOnlyRoutesIntoRestrictedToAdmins`, integration test, e2e stack suite |
| A User who is not an Administrator changes the server from the Marineris web interface | Every User opens the Marineris web interface (their Hub and Account) through Authelia; the API admits only Administrators to the rest | `TestNonAdministratorIsRefusedEverythingButTheirOwn`, `TestHubShowsANonAdministratorOnlyTheAppsTheyMayOpen` |
| Admin locks themselves out | System containers cannot be stopped/removed from the UI; break-glass listener; CLI recovery commands | `TestSystemContainersProtected`, [runbooks](runbooks/lockout.md) |
| Broken config takes the site down | Validation with real binaries, health checks, automatic rollback, DB revert | configmgr tests, `TestFailedApplyRevertsDatabase`, integration rollback test |
| Credential leakage | Sealed at rest, never returned by the API, redacted from config views and provider errors, `.env`/data git-ignored, gitleaks in pre-commit and CI | `TestSecretsNeverReturned`, `TestRedact*`, `TestTestFailuresCleanUpAndRedact`, gitleaks |
| Container escape impact | All containers non-root (except CrowdSec, upstream image), read-only, `cap_drop: ALL`, `no-new-privileges`, memory/PID limits, internal networks | `TestHardening` (integration) |
| Vulnerable dependencies | Pinned digests and versions, Dependabot, govulncheck, npm audit, Trivy, CodeQL | CI workflow (pull requests and weekly) |

## Known limitations

- Bind-mount checks are lexical: a symlink inside an allowed root that points
  elsewhere is followed by the Docker daemon. Only create symlinks there that
  you trust.
- The socket proxy cannot inspect `privileged` or capability flags in container
  creation requests; that check is done by Marineris' stack policy.
- CrowdSec runs as root (upstream image) with all capabilities dropped.
- Caddy persists its configuration, which contains the DNS credentials, in its
  own volume (needed to keep serving if Marineris is down).
