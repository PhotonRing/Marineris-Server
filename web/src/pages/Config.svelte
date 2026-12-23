<script>
  // Proxy & SSO: what Caddy (reverse proxy, certificates, shield) and
  // Authelia (single sign-on) are configured to do. Both configurations are
  // generated from the Routes, Domains and Settings pages; this page shows
  // them in plain terms, their history (with restore) and the raw files.
  import { onMount } from 'svelte';
  import { get, post, describe } from '../lib/api.js';
  import { link } from '../lib/router.js';
  import { app, toast } from '../lib/state.svelte.js';
  import AutheliaSettings from '../components/AutheliaSettings.svelte';
  import ServerEmail from '../components/ServerEmail.svelte';
  import OverrideEditor from '../components/OverrideEditor.svelte';
  import Modal from '../components/Modal.svelte';
  import Pencil from '@lucide/svelte/icons/pencil';

  let component = $state('caddy');
  let view = $state('overview');
  let summary = $state(null);
  let history = $state([]);
  let current = $state('');
  let error = $state('');
  let versionOpen = $state(false);
  let version = $state(null);
  let applying = $state(false);
  // Who may change the settings of this page (the API checks again).
  const canEdit = $derived(!!(app.session?.rights?.owner || app.session?.rights?.proxy_admin));

  // Only the newest load counts: an older one may answer last, for the other tab.
  let loads = 0;
  async function load() {
    const mine = ++loads;
    error = '';
    try {
      const answers = await Promise.all([
        get('/api/config/summary'),
        get(`/api/config/components/${component}/history`),
        get(`/api/config/components/${component}/current`).then((r) => r.content),
      ]);
      if (mine === loads) [summary, history, current] = answers;
    } catch (err) {
      if (mine === loads) error = describe(err);
    }
  }
  onMount(load);

  function pick(c) {
    component = c;
    load();
  }

  async function show(v) {
    version = null;
    versionOpen = true;
    try {
      version = await get(`/api/config/versions/${v.id}`);
    } catch (err) {
      toast(describe(err), 'error');
    }
  }

  const NAMES = { caddy: 'Caddy', authelia: 'Authelia' };
  // What restoring v does, before anyone agrees to it.
  function restoreText(v) {
    const what = `Restore ${NAMES[v.component]} version #${v.id} from ${new Date(v.created_at).toLocaleString()}?`;
    if (!v.has_inputs) {
      return `${what}\n\nIt was made before 0.2.3: its file is put back exactly as it was, and the next change replaces it. Until then, ${
        v.component === 'caddy' ? 'routes changed since and later security fixes are not in it' : 'it has the access rules and Users of that time: someone disabled or removed since could sign in again'
      }. Your settings and Override are kept.`;
    }
    return v.component === 'caddy'
      ? `${what}\n\nThe Caddy Override goes back to what it was then, or is removed if there was none. Routes, Domains, Users, Groups and other settings stay as they are now.`
      : `${what}\n\nThe Authelia settings (sessions, Login ban, passwords) and the Authelia Override go back to what they were then; the Override is removed if there was none. Routes, Users, Groups, the Server e-mail and other settings stay as they are now.`;
  }

  async function rollback(v) {
    if (!confirm(restoreText(v))) return;
    let failed = '';
    try {
      const done = await post(`/api/config/versions/${v.id}/rollback`);
      toast(`Version #${v.id} restored${done.override === 'suspended' ? '. Its Override is still suspended: save it again to use it.' : ''}`);
    } catch (err) {
      failed = `Version #${v.id} was not restored: ${describe(err)}`;
    }
    await load(); // a failed attempt may be in the history too
    if (failed) error = failed;
  }

  async function applyNow() {
    applying = true;
    try {
      await post('/api/config/apply');
      toast('Configuration re-applied');
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      applying = false;
    }
  }

  const badge = { applied: 'ok', superseded: '', failed: 'error', rolled_back: 'warn' };
  // A site's access in plain terms (GLOSSARY: Route access).
  function accessOf(s) {
    if (s.access === 'none') return ['warn', 'Public'];
    if (s.access === 'authelia') return ['ok', 'Signed-in (any User, two factors)'];
    if (s.access === 'restricted') return s.allow_list?.length ? ['ok', `Restricted to ${s.allow_list.join(', ')}`] : ['error', 'Restricted to no one (empty Allow-list)'];
    if (s.access === 'admins') return ['ok', 'admins only']; // the Marineris web interface's own protection
    return ['', s.access];
  }
  // What a Caddy Override may do on an anchor (internal/caddy/override.go).
  const actionOf = (x) => (x.protected ? '' : x.kind === 'site' ? 'add_handlers' : { 'server:edge': 'add_route', 'app:http': 'add_server', 'app:tls': 'merge' }[x.id]);
  const caddyExample = `[
  { "action": "add_handlers", "anchor": "site:app.example.com",
    "payload": [{ "handler": "headers", "response": { "set": { "X-Robots-Tag": ["noindex"] } } }] }
]`;
  const role = { ui: 'Marineris web interface', portal: 'login portal', route: 'route' };
  const policy = { two_factor: ['ok', 'two-factor login'], one_factor: ['warn', 'password only'], deny: ['error', 'deny'], bypass: ['warn', 'no login'] };
</script>

{#snippet badgeOf(c)}
  {@const o = summary?.overrides[c]}
  {#if o?.set}{' '}<span class="badge {o.suspended ? 'warn' : ''}">{o.suspended ? 'Override suspended' : 'Override'}</span>{/if}
{/snippet}

<div class="stack">
  <p class="muted small">
    What the reverse proxy (Caddy) and the single sign-on (Authelia) do. Both are generated from the
    <a href="/routes" use:link>Routes</a>, <a href="/domains" use:link>Domains</a> and <a href="/settings" use:link>Settings</a> pages: change things there.
    How people sign in (sessions, Login ban, passwords) and the Server e-mail are set here, under Authelia. Every change is validated, applied and rolled back automatically if it fails.
  </p>
  {#if app.session?.rights?.owner}
    <p class="muted small">
      To let someone else manage this page, open them in <a href="/users" use:link>Users</a> and make them an Administrator, then a Proxy &amp; SSO Administrator.
    </p>
  {/if}
  <div class="spread">
    <div class="tabs no-margin">
      <button class:active={component === 'caddy'} onclick={() => pick('caddy')}>Caddy — proxy &amp; certificates{@render badgeOf('caddy')}</button>
      <button class:active={component === 'authelia'} onclick={() => pick('authelia')}>Authelia — single sign-on{@render badgeOf('authelia')}</button>
    </div>
    <button onclick={applyNow} disabled={applying}>{applying ? 'Applying…' : 'Re-apply now'}</button>
  </div>
  <div class="tabs">
    <button class:active={view === 'overview'} onclick={() => (view = 'overview')}>Overview</button>
    <button class:active={view === 'history'} onclick={() => (view = 'history')}>History</button>
    <button class:active={view === 'raw'} onclick={() => (view = 'raw')}>Generated file</button>
  </div>
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}

  {#if view === 'overview' && summary}
    {#if component === 'caddy'}
      {@const c = summary.caddy}
      <div class="grid">
        <div class="card kv">
          <span class="label">Certificates</span><span>{c.ca}</span>
          <span class="muted small">account {c.acme_email || '—'}</span>
          <a class="small row tight inline" href="/settings" use:link><Pencil size={13} aria-hidden="true" />Settings</a>
        </div>
        <div class="card kv">
          <span class="label">Shield</span>
          <span>CrowdSec {c.crowdsec ? 'blocks banned IPs' : 'is off'}</span>
          <span class="muted small">default rate limit: {c.default_rate_limit || 'none'}</span>
          <a class="small row tight inline" href="/settings" use:link><Pencil size={13} aria-hidden="true" />Settings</a>
        </div>
      </div>
      <div class="card table-wrap">
        <h2>Sites</h2>
        <table>
          <thead><tr><th>Address</th><th>Serves</th><th>Access</th><th>Rate limit</th><th>Certificate</th><th></th></tr></thead>
          <tbody>
            {#each c.sites as s (s.role + s.address)}
              <tr class:muted={!s.enabled}>
                <td class="mono small">{s.address}{#if !s.enabled} <span class="badge">disabled</span>{/if}</td>
                <td class="small"><strong>{s.name}</strong> <span class="muted">· {role[s.role]}</span><div class="muted">{s.target}</div></td>
                <td>
                  {#each [accessOf(s)] as [cls, text] (text)}<span class="badge {cls}">{text}</span>{/each}
                  {#if s.hub_open}<div class="small">The Hub is open to people who are not signed in.</div>{/if}
                </td>
                <td class="small">{s.rate_limit || '—'}</td>
                <td class="small">{s.tls}</td>
                <td><a class="small row tight inline" href={s.link} use:link title="Edit"><Pencil size={13} aria-hidden="true" />Edit</a></td>
              </tr>
            {:else}
              <tr><td colspan="6" class="muted">Nothing is published yet.</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
      <section class="card table-wrap" aria-labelledby="anchors-title">
        <h2 id="anchors-title">Anchors</h2>
        <p class="muted small">Stable names in the generated Caddy configuration. A site keeps its anchor when other routes change; it follows the site's address. The Caddy Override aims at them.</p>
        <table>
          <thead><tr><th>Anchor</th><th>Type</th><th>Names</th><th>Override actions</th></tr></thead>
          <tbody>
            {#each c.anchors as x (x.id)}
              <tr>
                <td class="mono small">{x.id}</td>
                <td class="small">{x.kind}</td>
                <td class="small">{x.name}{#if x.address}{' '}<span class="muted">· {x.address}</span>{/if}{#if x.protected}{' '}<span class="badge">reserved for Marineris</span>{/if}</td>
                <td class="mono small">{actionOf(x) || '—'}</td>
              </tr>
            {/each}
            <tr>
              <td class="mono small">app:pki</td>
              <td class="small">app</td>
              <td class="small">Private certificate authorities <span class="muted">· only there once an Override adds one</span></td>
              <td class="mono small">merge</td>
            </tr>
          </tbody>
        </table>
      </section>
      <OverrideEditor component="caddy" name="Caddy" state={summary.overrides.caddy} {canEdit} onsaved={load} placeholder={caddyExample} accepted="Accepted. Caddy itself checks it when you apply.">
        {#snippet help()}
          <p class="small muted">
            A JSON list of operations, kept when other things change. Each has an <code>action</code>, an <code>anchor</code> from the table above and a <code>payload</code> in Caddy's own JSON:
          </p>
          <ul class="small muted">
            <li><code>add_handlers</code> on a site: handlers that run after CrowdSec, the rate limit and the sign-in, before the application.</li>
            <li><code>add_route</code> on <code>server:edge</code>: a site for a host Marineris does not manage. It has no sign-in.</li>
            <li><code>add_server</code> on <code>app:http</code>: the same on another port. Ports other than 80 must also be published in <code>compose.yml</code>.</li>
            <li><code>merge</code> on <code>app:tls</code> or <code>app:pki</code>: certificates for hosts Marineris does not manage, and private authorities.</li>
          </ul>
          <p class="small muted">Refused: Caddy's admin endpoint, the Marineris web interface, the Authelia portal, hosts already in use, identity headers, files outside the static folders.</p>
        {/snippet}
      </OverrideEditor>
    {:else}
      {@const a = summary.authelia}
      <div class="grid">
        <div class="card kv">
          <span class="label">Default</span>
          <span>Everything not listed below is <strong>denied</strong></span>
          <span class="muted small">second factors: {a.second_factors.join(', ')}</span>
        </div>
        <div class="card kv">
          <span class="label">Sessions</span>
          <span>{a.session.expiration} at most, {a.session.inactivity} idle</span>
          <span class="muted small">{a.regulation.max_retries} failed logins in {a.regulation.find_time} → banned {a.regulation.ban_time}</span>
        </div>
        <div class="card kv">
          <span class="label">Login portals</span>
          {#each a.portals as p (p.domain)}<span class="mono small">{p.url}</span>{:else}<span class="muted">none (add a domain)</span>{/each}
          <a class="small row tight inline" href="/domains" use:link><Pencil size={13} aria-hidden="true" />Domains</a>
        </div>
      </div>
      <AutheliaSettings {canEdit} onsaved={load} />
      <ServerEmail {canEdit} onsaved={load} />
      <OverrideEditor component="authelia" name="Authelia" state={summary.overrides.authelia} {canEdit} onsaved={load} placeholder={'totp:\n  issuer: My server'}>
        {#snippet help()}
          <p class="small muted">
            YAML merged into the configuration Marineris generates, and kept when other things change: sections merge, lists and values replace. For options the forms do not
            have, such as <code>totp</code>, <code>webauthn</code>, <code>theme</code> or the token lifetimes of OIDC clients (<code>identity_providers.oidc.lifespans</code>). What keeps
            the server secure is refused: access rules, sessions, the Login ban, the OIDC clients themselves, secrets, anything that weakens the second factor.
          </p>
        {/snippet}
      </OverrideEditor>
      <div class="card table-wrap">
        <h2>Access rules <span class="muted small">(the first matching rule applies)</span></h2>
        <table>
          <thead><tr><th>#</th><th>Sites</th><th>Paths</th><th>Methods</th><th>Who</th><th>Result</th></tr></thead>
          <tbody>
            {#each a.rules as r, i (i)}
              <tr>
                <td class="muted">{i + 1}</td>
                <td class="mono small">{r.domains.join(', ')}</td>
                <td class="mono small">{#each r.resources as path (path)}<div>{path}</div>{:else}all{/each}</td>
                <td class="mono small">{r.methods.join(', ') || 'all'}</td>
                <td class="small">{r.subjects.length ? r.subjects.map((x) => x.replace(/^(group|user):/, '$1 ')).join(', ') : 'anyone'}</td>
                <td><span class="badge {policy[r.policy]?.[0] ?? ''}">{policy[r.policy]?.[1] ?? r.policy}</span></td>
              </tr>
            {:else}
              <tr><td colspan="6" class="muted">No protected site yet: choose “Signed-in” or “Restricted” on a route.</td></tr>
            {/each}
          </tbody>
        </table>
        <div class="row mt"><a class="small row tight inline" href="/routes" use:link><Pencil size={13} aria-hidden="true" />Change who can open a site on the Routes page</a></div>
      </div>
      <div class="card table-wrap">
        <h2>Accounts</h2>
        <table>
          <thead><tr><th>User</th><th>Groups</th><th>State</th></tr></thead>
          <tbody>
            {#each a.users as u (u.username)}
              <tr><td>{u.username}</td><td class="small">{u.groups.join(', ') || '—'}</td><td>{#if u.disabled}<span class="badge">disabled</span>{:else}<span class="badge ok">active</span>{/if}</td></tr>
            {/each}
          </tbody>
        </table>
        <p class="muted small mt">Add and change them on the <a href="/users" use:link>Users</a> and <a href="/groups" use:link>Groups</a> pages.</p>
      </div>
    {/if}
  {:else if view === 'history'}
    <div class="card">
      <p class="small muted">Every attempt is recorded (encrypted). Failed changes never replace the running configuration.
        Restoring a version brings back {component === 'caddy' ? 'the Caddy Override' : 'the Authelia settings and Override'} it was made with, not the Routes, Users or Groups of that time.</p>
      <div class="table-wrap">
        <table>
          <thead><tr><th>#</th><th>When</th><th>By</th><th>Reason</th><th>Status</th><th></th></tr></thead>
          <tbody>
            {#each history as v (v.id)}
              <tr>
                <td>{v.id}</td>
                <td class="small">{new Date(v.created_at).toLocaleString()}</td>
                <td>{v.actor}</td>
                <td class="small">{v.reason}</td>
                <td>
                  <span class="badge {badge[v.status] ?? ''}">{v.status.replace('_', ' ')}</span>
                  {#if v.error}<div class="small muted">{v.error}</div>{/if}
                </td>
                <td>
                  <div class="row end">
                    <button class="small" onclick={() => show(v)}>View</button>
                    {#if canEdit && v.status === 'superseded'}<button class="small" onclick={() => rollback(v)}>Restore</button>{/if}
                  </div>
                </td>
              </tr>
            {:else}
              <tr><td colspan="6" class="muted">Nothing applied yet.</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {:else if view === 'raw'}
    <div class="card">
      <h2>Current generated file <span class="muted small">(secrets redacted)</span></h2>
      <p class="muted small">
        Read-only: Marineris writes this file again after each change.
        {#if summary?.overrides[component].suspended}
          The Override is suspended: this file does not include it.
        {:else if summary?.overrides[component].set}
          {canEdit ? `It includes the ${component === 'caddy' ? 'Caddy' : 'Authelia'} Override.` : 'An Override is set; it is not shown here.'}
        {:else if component === 'caddy'}
          What the other pages do not offer goes in the Caddy Override, on the Overview.
        {:else}
          Options the forms do not have go in the Authelia Override, on the Overview.
        {/if}
      </p>
      <pre>{current}</pre>
    </div>
  {/if}
</div>

<Modal bind:open={versionOpen} title={version ? `${version.version.component} #${version.version.id}` : 'Configuration'} wide>
  {#if version}<pre>{version.content}</pre>{:else}<p class="muted">Loading…</p>{/if}
</Modal>
