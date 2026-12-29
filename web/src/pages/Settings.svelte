<script>
  import { onMount } from 'svelte';
  import { get, put, describe } from '../lib/api.js';
  import { app, toast, loadMeta } from '../lib/state.svelte.js';
  import { namesOf } from '../lib/access.js';
  import { titleError } from '../lib/titles.js';
  import { link } from '../lib/router.js';
  import BrandingCard from '../components/BrandingCard.svelte';
  import TitleField from '../components/TitleField.svelte';
  import UpdateSchedule from '../components/UpdateSchedule.svelte';
  import { formError } from '../lib/formerror.svelte.js';
  import { changedSchedule, scheduleOf } from '../lib/updateschedule.js';

  const widgetList = [
    { id: 'clock', label: 'Server time' },
    { id: 'cpu', label: 'CPU' },
    { id: 'memory', label: 'Memory' },
    { id: 'disk', label: 'Disk' },
    { id: 'network', label: 'Network' },
    { id: 'uptime', label: 'Uptime' },
  ];

  function toggleWidget(id, on) {
    s.hub_widgets = on ? [...s.hub_widgets, id] : s.hub_widgets.filter((w) => w !== id);
  }

  let s = $state(null);
  let resolvers = $state('');
  let error = $state('');
  let busy = $state(false);
  let wasStaging = $state(true);
  let wasSubdomain = '';
  // The Hub open to people who are not signed in: the box, and what is in force
  // (s.hub_open_to_visitors). Only a change of the box is sent, so that saving
  // something else never undoes what another Administrator did meanwhile.
  let openHub = $state(false);
  // The daily check for Updates, in the same way.
  let schedule = $state(null);
  const refused = formError(); // the field the API names, for those that show it

  onMount(async () => {
    try {
      s = await get('/api/settings');
      openHub = s.hub_open_to_visitors;
      schedule = scheduleOf(s);
      resolvers = (s.dns_resolvers || []).join(', ');
      wasStaging = s.acme_staging;
      wasSubdomain = s.auth_subdomain;
    } catch (err) {
      error = describe(err);
    }
  });

  // Another portal subdomain changes the issuer of every OIDC client. The
  // question to ask first, or '' without a client. A list that cannot be read
  // does not block the change.
  async function subdomainQuestion() {
    if (s.auth_subdomain.trim().toLowerCase() === wasSubdomain) return '';
    let concerned;
    try {
      const clients = await get('/api/oidc-clients');
      if (!clients.length) return '';
      concerned = `OIDC clients concerned: ${namesOf(clients)}.`;
    } catch {
      concerned = 'The OIDC clients could not be listed: see their page.';
    }
    return `Change the portal subdomain? The issuer of every OIDC client changes: nobody can sign in to their apps through Marineris until you give each app its new issuer (Instructions, on the OIDC clients page).\n\n${concerned}`;
  }

  async function save(e) {
    e.preventDefault();
    if (busy) return;
    busy = true;
    const question = await subdomainQuestion();
    busy = false;
    if (question && !confirm(question)) return;
    if (wasStaging && !s.acme_staging && !confirm('Switch to Let’s Encrypt production? Make sure your routes and DNS profiles work with staging first: production has strict rate limits.')) return;
    busy = true;
    error = '';
    refused.clear();
    try {
      const body = {
        acme_email: s.acme_email,
        acme_staging: s.acme_staging,
        acme_directory: s.acme_directory,
        acme_trusted_root_file: s.acme_trusted_root_file,
        dns_resolvers: resolvers.split(',').map((x) => x.trim()).filter(Boolean),
        dns_propagation_timeout: s.dns_propagation_timeout,
        ui_host: s.ui_host,
        ui_protect_with_authelia: s.ui_protect_with_authelia,
        auth_subdomain: s.auth_subdomain,
        default_rate_limit: { events: Number(s.default_rate_limit.events) || 0, window: s.default_rate_limit.window || '' },
        login_rate_limit: { events: Number(s.login_rate_limit.events) || 0, window: s.login_rate_limit.window || '' },
        home_page: s.home_page,
        hub_title: s.hub_title,
        hub_widgets: widgetList.filter((w) => s.hub_widgets.includes(w.id)).map((w) => w.id),
        hub_background: s.hub_background,
        ...(openHub !== s.hub_open_to_visitors && { hub_open_to_visitors: openHub }),
        ...changedSchedule(schedule, s),
      };
      s = await put('/api/settings', body);
      openHub = s.hub_open_to_visitors;
      schedule = scheduleOf(s);
      wasStaging = s.acme_staging;
      wasSubdomain = s.auth_subdomain;
      app.home = s.home_page;
      await loadMeta();
      toast('Settings saved and applied');
    } catch (err) {
      error = describe(err);
      refused.set(err);
      // Caddy or Authelia refused, and the change was undone.
      if (err.code === 'apply_failed') openHub = s.hub_open_to_visitors;
    } finally {
      busy = false;
    }
  }
</script>

{#if !s}
  {#if error}<div class="alert error">{error}</div>{:else}<p class="muted">Loading…</p>{/if}
{:else}
  <form class="stack" onsubmit={save}>
    <div class="card">
      <h2>Certificates</h2>
      <div class="field">
        <label for="em">ACME e-mail</label>
        <input id="em" type="email" bind:value={s.acme_email} required />
      </div>
      <label class="check"><input type="checkbox" bind:checked={s.acme_staging} /> Use the Let’s Encrypt <strong>&nbsp;staging&nbsp;</strong> CA (untrusted certificates, generous limits — for testing)</label>
      <details class="mt">
        <summary>Advanced</summary>
        <div class="field mt">
          <label for="dir">Custom ACME directory URL</label>
          <input id="dir" bind:value={s.acme_directory} placeholder="https://… (empty = Let's Encrypt)" />
        </div>
        <div class="field">
          <label for="root">Extra trusted root for the ACME server (path inside the Caddy container)</label>
          <input id="root" bind:value={s.acme_trusted_root_file} />
        </div>
        <div class="field">
          <label for="res">DNS resolvers for propagation checks</label>
          <input id="res" bind:value={resolvers} placeholder="1.1.1.1:53, 9.9.9.9:53" />
        </div>
        <div class="field">
          <label for="pt">DNS propagation timeout</label>
          <input id="pt" bind:value={s.dns_propagation_timeout} placeholder="2m (or -1 to skip)" />
        </div>
      </details>
    </div>

    <div class="card">
      <h2>Home page</h2>
      <div class="grid">
        <div class="field">
          <label for="hp">Page shown after login</label>
          <select id="hp" bind:value={s.home_page}>
            <option value="hub">Hub — your apps and server widgets</option>
            <option value="dashboard">Status dashboard — what is wrong and the server's state</option>
          </select>
        </div>
        <TitleField id="ht" label="Hub title" bind:value={s.hub_title} check={titleError} maxlength="64" />
      </div>
      <div class="field">
        <span class="label">Hub widgets</span>
        <div class="row">
          {#each widgetList as w (w.id)}
            <label class="check"><input type="checkbox" checked={s.hub_widgets.includes(w.id)} onchange={(e) => toggleWidget(w.id, e.currentTarget.checked)} /> {w.label}</label>
          {/each}
        </div>
      </div>
      <label class="check"><input type="checkbox" bind:checked={s.hub_background} /> Show the background image behind the hub (dimmed for readability; see Branding below)</label>
      <div class="field mt">
        <label class="check"><input type="checkbox" bind:checked={openHub} aria-describedby="hov-help" /> Open the Hub to people who are not signed in</label>
        <div class="help" id="hov-help">They see the apps you show to everyone on the Routes page, and a Sign in button. The rest of Marineris still asks for a sign-in.</div>
        {#if !s.ui_host.trim()}
          <div class="alert warning mt">This has no effect until the Marineris web interface has a public hostname (below).</div>
        {/if}
      </div>
    </div>

    <div class="card">
      <h2>Marineris web interface</h2>
      <div class="field">
        <label for="ui">Public hostname</label>
        <input id="ui" bind:value={s.ui_host} placeholder="marineris.example.com (empty = SSH tunnel only)" />
      </div>
      <label class="check"><input type="checkbox" bind:checked={s.ui_protect_with_authelia} /> Require an Authelia login (2FA) in front of the public UI</label>
      <div class="field mt">
        <label for="as">Authelia portal subdomain</label>
        <input id="as" bind:value={s.auth_subdomain} />
        <div class="help">The login portal is served at https://{s.auth_subdomain}.&lt;each domain&gt;.</div>
      </div>
    </div>

    <div class="card">
      <h2>Rate limits</h2>
      <p class="muted small">Bans, and turning CrowdSec on or off, are on the <a href="/crowdsec" use:link>CrowdSec</a> page.</p>
      <div class="grid">
        <div class="field">
          <label for="dre">Default rate limit (requests per IP)</label>
          <input id="dre" type="number" min="0" bind:value={s.default_rate_limit.events} />
          <div class="help">0 disables the default limit.</div>
        </div>
        <div class="field">
          <label for="drw">Window</label>
          <input id="drw" bind:value={s.default_rate_limit.window} placeholder="1m" />
        </div>
        <div class="field">
          <label for="lre">Login endpoint limit</label>
          <input id="lre" type="number" min="0" bind:value={s.login_rate_limit.events} />
        </div>
        <div class="field">
          <label for="lrw">Window</label>
          <input id="lrw" bind:value={s.login_rate_limit.window} placeholder="1m" />
        </div>
      </div>
    </div>

    <UpdateSchedule bind:schedule saved={s} {refused} />
    <!-- Next to the button: the form is longer than the screen. The card above
         shows its own. -->
    {#if error && !['update_check_time', 'update_check_zone'].some(refused.of)}<div class="alert error" role="alert">{error}</div>{/if}
    <div class="row end">
      <button class="primary" type="submit" disabled={busy}>{busy ? 'Applying…' : 'Save & apply'}</button>
    </div>
  </form>
  <div class="mt">
    <BrandingCard />
  </div>
{/if}
