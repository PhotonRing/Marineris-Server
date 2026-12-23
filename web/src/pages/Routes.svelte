<script>
  import { onMount, tick } from 'svelte';
  import { get, post, put, del, describe } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { link, navigate } from '../lib/router.js';
  import { accessBody, accessForm } from '../lib/access.js';
  import { VISIBILITY_NAMES, hubForm, hubVisibility, routeSummary } from '../lib/hubvisibility.js';
  import Modal from '../components/Modal.svelte';
  import RouteAccess from '../components/RouteAccess.svelte';
  import RouteHubField from '../components/RouteHubField.svelte';
  import RouteOpenField from '../components/RouteOpenField.svelte';

  let routes = $state([]);
  let domains = $state([]);
  let containers = $state([]);
  let groups = $state([]); // every Group, for the Allow-list picker
  let users = $state([]); // every User, for the Allow-list picker
  let hubOpen = $state(false); // to people who are not signed in
  let error = $state('');
  let open = $state(false);
  let busy = $state(false);
  const refused = formError();
  let form = $state(blank());

  function blank() {
    return {
      id: 0,
      name: '',
      sub: '',
      domain: '',
      path_prefix: '',
      kind: 'container',
      container: '',
      port: '',
      upstream_tls: false,
      url: '',
      tls_insecure_skip_verify: false,
      folder: '',
      ...accessForm(),
      enabled: true,
      connect_network: true,
      custom_rate: false,
      rate_events: 100,
      rate_window: '1m',
      ...hubForm(),
      hub_title: '',
      hub_subtitle: '',
      has_icon: false,
      icon: '', // resolved icon URL (own, linked or automatic)
      icon_link: '', // "stack" or "stack/service" the icon follows
      icon_mode: 'keep', // keep | auto | stack | name | url | upload
      icon_stack: '', // "stack" or "stack/service" (icon_mode stack)
      icon_name: '',
      icon_url: '',
      icon_data: '',
      client: null, // the OIDC client linked to it: { id, name }
    };
  }

  async function load() {
    // Containers and stack icons are optional (Docker may be unreachable).
    const optional = Promise.all([get('/api/containers').catch(() => []), get('/api/stack-icons').catch(() => []), get('/api/groups').catch(() => []), get('/api/users').catch(() => [])]);
    try {
      let settings;
      [routes, domains, settings] = await Promise.all([get('/api/routes'), get('/api/domains'), get('/api/settings')]);
      hubOpen = !!settings.hub_open_to_visitors;
    } catch (err) {
      error = describe(err);
    }
    let groupList;
    [containers, stackIcons, groups, users] = await optional;
    loaded = true;
  }
  onMount(load);

  let selected = $derived(containers.find((c) => c.name === form.container));
  // Icons of stacks and their services that a route can reuse.
  let stackIcons = $state([]);
  let loaded = $state(false);
  const iconKey = (i) => (i.service ? `${i.stack}/${i.service}` : i.stack);
  // A route's icon can only follow its own stack (that of its target
  // container) or one of that stack's services; a route without a stack
  // (external, static, SPA, container outside any stack) gets no such choice.
  let ownStackIcons = $derived(form.kind === 'container' && selected?.stack ? stackIcons.filter((i) => i.stack === selected.stack) : []);
  let stackIconPreview = $derived(ownStackIcons.find((i) => iconKey(i) === form.icon_stack)?.icon || '');
  // The service of the chosen container, when it belongs to a stack.
  let service = $derived(form.kind === 'container' && selected?.stack ? `${selected.stack} › ${selected.service}` : '');
  let serviceIcon = $derived(selected?.stack ? stackIcons.find((i) => i.stack === selected.stack && i.service === selected.service)?.icon || '' : '');
  const linkText = (l) => (l.includes('/') ? l.replace('/', ' › ') : `${l} (stack)`);
  let iconSource = $derived(
    form.has_icon ? 'its own icon' : form.icon_link ? `the icon of ${linkText(form.icon_link)}` : service ? `the icon of its service, ${service}` : '',
  );

  function pickContainer(e) {
    form.container = e.currentTarget.value;
    const c = containers.find((x) => x.name === form.container);
    if (c && c.ports.length) {
      // Prefer common HTTP ports when a container exposes several.
      const preferred = [80, 8080, 3000, 8000, 5000, 8096, 9000];
      form.port = c.ports.find((p) => preferred.includes(p)) || c.ports[0];
    }
    if (!form.name) form.name = form.container;
    // Another container may belong to another stack: its icons differ.
    form.icon_stack = '';
    if (form.icon_mode === 'stack') form.icon_mode = 'keep';
    // A stack's container shows its service's icon automatically; other
    // containers get a dashboard-icons suggestion.
    if (c && !c.stack && !form.has_icon && form.icon_mode === 'keep') {
      const slug = suggestSlug(c.image);
      if (slug) {
        form.icon_mode = 'name';
        form.icon_name = slug;
      }
    }
    if (!form.sub) form.sub = form.container.replace(/[^a-z0-9-]/g, '-').replace(/^-+|-+$/g, '');
  }

  function suggestSlug(image) {
    let s = image.split('/').pop().split('@')[0].split(':')[0].toLowerCase();
    return /^[a-z0-9][a-z0-9-]{0,63}$/.test(s) ? s : '';
  }

  let iconError = $state('');
  function pickFile(e) {
    iconError = '';
    const f = e.currentTarget.files?.[0];
    if (!f) return;
    if (f.size > 512 * 1024) {
      iconError = 'Icons are limited to 512 KB.';
      return;
    }
    const reader = new FileReader();
    reader.onload = () => (form.icon_data = String(reader.result).split(',')[1] || '');
    reader.readAsDataURL(f);
  }

  async function saveIcon(id) {
    if (form.icon_mode === 'stack' && ownStackIcons.some((i) => iconKey(i) === form.icon_stack)) {
      const [stack, service = ''] = form.icon_stack.split('/');
      return put(`/api/routes/${id}/icon`, { stack, service });
    }
    if (form.icon_mode === 'name' && form.icon_name.trim()) return put(`/api/routes/${id}/icon`, { name: form.icon_name.trim() });
    if (form.icon_mode === 'url' && form.icon_url.trim()) return put(`/api/routes/${id}/icon`, { url: form.icon_url.trim() });
    if (form.icon_mode === 'upload' && form.icon_data) return put(`/api/routes/${id}/icon`, { data: form.icon_data });
    if (form.icon_mode === 'auto' && (form.has_icon || form.icon_link)) return del(`/api/routes/${id}/icon`);
  }

  function create() {
    form = blank();
    form.domain = domains[0]?.name || '';
    refused.clear();
    iconError = '';
    open = true;
  }

  function edit(r) {
    const d = domains.find((x) => r.host === x.name || r.host.endsWith('.' + x.name));
    form = {
      ...blank(),
      id: r.id,
      name: r.name,
      domain: d?.name || '',
      sub: d ? (r.host === d.name ? '' : r.host.slice(0, -(d.name.length + 1))) : r.host,
      path_prefix: r.path_prefix,
      kind: r.kind,
      container: r.target.container || '',
      port: r.target.port || '',
      upstream_tls: !!r.target.upstream_tls,
      url: r.target.url || '',
      tls_insecure_skip_verify: !!r.target.tls_insecure_skip_verify,
      folder: r.target.folder || '',
      ...accessForm(r),
      enabled: r.enabled,
      connect_network: false,
      custom_rate: !!r.rate_limit,
      rate_events: r.rate_limit?.events ?? 100,
      rate_window: r.rate_limit?.window ?? '1m',
      ...hubForm(r.hub.visibility),
      hub_title: r.hub.title,
      hub_subtitle: r.hub.subtitle,
      has_icon: r.hub.has_icon,
      icon_link: r.hub.icon_link,
      icon: r.icon,
      client: r.client,
    };
    refused.clear();
    iconError = '';
    open = true;
  }

  let host = $derived(form.sub ? `${form.sub}.${form.domain}` : form.domain);

  let summary = $derived(routeSummary({ auth: form.auth, visibility: hubVisibility(form), enabled: form.enabled }, hubOpen));

  function body() {
    const target = {};
    if (form.kind === 'container') {
      target.container = form.container;
      target.port = Number(form.port);
      if (form.upstream_tls) target.upstream_tls = true;
    } else if (form.kind === 'external') {
      target.url = form.url.trim();
      if (form.tls_insecure_skip_verify) target.tls_insecure_skip_verify = true;
    } else {
      target.folder = form.folder.trim();
    }
    return {
      name: form.name.trim(),
      host,
      path_prefix: form.path_prefix.trim(),
      kind: form.kind,
      target,
      ...accessBody(form),
      enabled: form.enabled,
      connect_network: form.kind === 'container' && form.connect_network,
      rate_limit: form.custom_rate ? { events: Number(form.rate_events), window: form.rate_window } : null,
      hub: { visibility: hubVisibility(form), title: form.hub_title.trim(), subtitle: form.hub_subtitle.trim() },
    };
  }

  // signOn: then open the form of an OIDC client for the route.
  async function save(e, signOn = false) {
    e.preventDefault();
    busy = true;
    refused.clear();
    try {
      const saved = form.id ? await put(`/api/routes/${form.id}`, body()) : await post('/api/routes', body());
      try {
        await saveIcon(saved.id);
      } catch (err) {
        toast(`Route saved, but the icon could not be set: ${describe(err)}`, 'error');
      }
      // Reload before closing, so reopening a route shows what was saved. The
      // list is already up to date then: busy keeps its buttons off, or the form
      // opened from there would be closed below.
      await load();
      toast(`Route ${form.name} saved and applied`);
      open = false;
      if (signOn) navigate(`/oidc-clients/new/${saved.id}`);
    } catch (err) {
      refused.set(err);
      // The form is long: bring the refusal in sight of Save, just clicked.
      await tick();
      document.querySelector('#route-form [role="alert"]')?.scrollIntoView({ block: 'center' });
    } finally {
      busy = false;
    }
  }

  // Not a submit button: Enter in a field must not choose it.
  function addSignOn(e) {
    if (e.currentTarget.form.reportValidity()) save(e, true);
  }

  async function remove(r) {
    const kept = r.client ? ` Its OIDC client ${r.client.name} is kept, without a route: delete it on the OIDC clients page if the app is gone.` : '';
    if (!confirm(`Delete route ${r.name} (${r.host}${r.path_prefix})?${kept}`)) return;
    try {
      const { unlinked_client: client } = await del(`/api/routes/${r.id}`);
      toast(`Route ${r.name} deleted${client ? `. Its OIDC client ${client} is kept, without a route` : ''}`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    }
  }

  function targetText(r) {
    if (r.kind === 'container') return `${r.target.container}:${r.target.port}`;
    if (r.kind === 'external') return r.target.url;
    return `${r.kind === 'spa' ? 'SPA' : 'static'} · ${r.target.folder}`;
  }
</script>

<div class="stack">
  <div class="spread">
    <p class="muted small">Every change is validated, applied to Caddy, health-checked and rolled back automatically on failure.</p>
    <button class="primary" onclick={create} disabled={!loaded || !domains.length || busy} title="Publish a container, a host of your network or a static folder">New route</button>
  </div>
  {#if !domains.length}
    <div class="alert">Add a domain first on the <a href="/domains" use:link>Domains</a> page.</div>
  {/if}
  {#if error}<div class="alert error">{error}</div>{/if}
  <div class="card table-wrap">
    <table class="stacked routes">
      <thead><tr><th>Name</th><th>Address</th><th>Target</th><th>Who can open it</th><th>On the Hub</th><th><span class="visually-hidden">Actions</span></th></tr></thead>
      <tbody>
        {#each routes as r (r.id)}
          <tr>
            <td><strong>{r.name}</strong> {#if !r.enabled}<span class="badge">disabled</span>{/if}</td>
            <td class="mono small"><a href={'https://' + r.host + r.path_prefix} target="_blank" rel="noopener noreferrer">{r.host}{r.path_prefix}</a></td>
            <td class="mono small">{targetText(r)}{#if r.rate_limit}{' '}<span class="badge" title="Rate limit">{r.rate_limit.events}/{r.rate_limit.window}</span>{/if}</td>
            <td data-label="Who can open it"><RouteAccess route={r} /></td>
            <td data-label="On the Hub">{VISIBILITY_NAMES[r.hub.visibility]}</td>
            <td class="right"><div class="row end"><button class="small" onclick={() => edit(r)} disabled={busy}>Edit</button><button class="small danger" onclick={() => remove(r)} disabled={busy}>Delete</button></div></td>
          </tr>
        {:else}
          <tr><td colspan="6" class="muted">No routes yet.</td></tr>
        {/each}
      </tbody>
    </table>
  </div>
</div>

{#snippet refusal(field)}
  {#if refused.of(field)}<div class="field-error" role="alert">{refused.of(field)}</div>{/if}
{/snippet}

<Modal bind:open title={form.id ? 'Edit route' : 'New route'} wide>
  <form id="route-form" onsubmit={save}>
    {#if refused.general}<div class="alert error" role="alert">{refused.general}</div>{/if}
    <div class="field">
      <label for="rk">Target type</label>
      <select id="rk" bind:value={form.kind}>
        <option value="container">Container</option>
        <option value="external">External host (LAN device, other server)</option>
        <option value="static">Static folder</option>
        <option value="spa">Single-page app (falls back to index.html)</option>
      </select>
    </div>

    {#if form.kind === 'container'}
      <div class="grid">
        <div class="field">
          <label for="rc">Container</label>
          <select id="rc" value={form.container} onchange={pickContainer}>
            <option value="">— choose —</option>
            {#each containers.filter((c) => !c.system) as c (c.id)}
              <option value={c.name}>{c.name} ({c.image})</option>
            {/each}
          </select>
        </div>
        <div class="field">
          <label for="rp">Port</label>
          <!-- The ports an image declares are suggestions: an app can listen on
               any port (e.g. one set by its command). -->
          <input id="rp" type="number" min="1" max="65535" list="rp-ports" bind:value={form.port} required />
          {#if selected && selected.ports.length}
            <datalist id="rp-ports">
              {#each selected.ports as p}<option value={p}></option>{/each}
            </datalist>
            <p class="small muted">Declared by the image: {selected.ports.join(', ')}</p>
          {/if}
        </div>
      </div>
      {#if selected && !selected.routable}
        <label class="check"><input type="checkbox" bind:checked={form.connect_network} /> Attach the container to the apps network so Caddy can reach it</label>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={form.upstream_tls} /> The container itself speaks HTTPS</label>
    {:else if form.kind === 'external'}
      <div class="field">
        <label for="ru">Upstream URL</label>
        <input id="ru" bind:value={form.url} placeholder="https://192.168.1.20:5001" required />
        <div class="help">Loopback and link-local addresses are refused.</div>
      </div>
      {#if form.url.startsWith('https://')}
        <label class="check"><input type="checkbox" bind:checked={form.tls_insecure_skip_verify} /> Accept the upstream's self-signed certificate</label>
      {/if}
    {:else}
      <div class="field">
        <label for="rf">Folder</label>
        <input id="rf" bind:value={form.folder} placeholder="my-site" required />
        <div class="help">A folder inside <code>data/static/</code> on the server.</div>
      </div>
    {/if}
    {@render refusal('target')}

    <div class="grid mt">
      <div class="field">
        <label for="rs">Subdomain</label>
        <input id="rs" bind:value={form.sub} placeholder="app (empty = the domain itself)" />
      </div>
      <div class="field">
        <label for="rd">Domain</label>
        <select id="rd" bind:value={form.domain}>
          {#each domains as d (d.id)}<option value={d.name}>{d.name}</option>{/each}
        </select>
      </div>
      <div class="field">
        <label for="rpp">Path prefix (optional)</label>
        <input id="rpp" bind:value={form.path_prefix} placeholder="/api" />
      </div>
    </div>
    <p class="small muted">Address: <span class="mono">https://{host}{form.path_prefix}</span></p>
    {@render refusal('host')}

    <div class="field">
      <label for="rn">Name</label>
      <input id="rn" bind:value={form.name} required aria-invalid={!!refused.of('name')} />
      {@render refusal('name')}
    </div>

    <RouteOpenField {form} {groups} {users} error={refused} />
    <RouteHubField {form} {hubOpen} error={refused}>
      <div class="field">
        <label for="hbi">Icon</label>
        <div class="row">
          {#if form.icon_mode === 'keep' && (form.icon || (!form.id && serviceIcon))}<img class="tile-icon" src={form.icon || serviceIcon} alt="Current icon" />{/if}
          {#if form.icon_mode === 'auto' && serviceIcon}<img class="tile-icon" src={serviceIcon} alt="" />{/if}
          <select id="hbi" bind:value={form.icon_mode}>
            <option value="keep">{form.id ? (iconSource ? `Keep: ${iconSource}` : 'Keep: initials (no icon)') : service ? `The icon of its service, ${service}` : 'Initials (no icon)'}</option>
            {#if form.has_icon || form.icon_link}<option value="auto">{service ? `The icon of its service, ${service}` : 'Initials (no icon of its own)'}</option>{/if}
            {#if ownStackIcons.length}<option value="stack">The icon of its stack or one of its services</option>{/if}
            <option value="name">By name (dashboard-icons)</option>
            <option value="url">From an https:// URL</option>
            <option value="upload">Upload a file</option>
          </select>
        </div>
        {#if form.icon_mode === 'stack'}
          <div class="row mt nowrap">
            <select bind:value={form.icon_stack} aria-label="Stack or service whose icon to use">
              {#each ownStackIcons as i (iconKey(i))}
                <option value={iconKey(i)}>{i.service ? `${i.stack} › ${i.service}` : `${i.stack} (stack)`}</option>
              {/each}
            </select>
            {#if stackIconPreview}<img class="tile-icon" src={stackIconPreview} alt="" />{/if}
          </div>
          <div class="help">The route follows that icon: changing it on the stack page changes it here too.</div>
        {:else if form.icon_mode === 'name'}
          <input class="mt" bind:value={form.icon_name} placeholder="jellyfin" />
          <div class="help">Name from the dashboard-icons collection (e.g. jellyfin, nextcloud, home-assistant). Marineris downloads it once and serves it itself.</div>
        {:else if form.icon_mode === 'url'}
          <input class="mt" bind:value={form.icon_url} placeholder="https://example.com/icon.png" />
        {:else if form.icon_mode === 'upload'}
          <input class="mt" type="file" accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml,image/x-icon" onchange={pickFile} />
          <div class="help">PNG, JPEG, WebP, GIF, ICO or SVG, up to 512 KB.</div>
          {#if iconError}<div class="field-error" role="alert">{iconError}</div>{/if}
        {/if}
        {#if ['name', 'url', 'upload'].includes(form.icon_mode) && service}
          <div class="help">This icon is the route's only. To change the app's icon everywhere, set it on the service (stack page → Icon).</div>
        {/if}
      </div>
    </RouteHubField>
    <p class="alert" class:warning={!form.enabled} role="status" aria-label="Summary">{summary}</p>

    <div class="field" role="group" aria-labelledby="route-sso">
      <span id="route-sso" class="label">Single sign-on</span>
      {#if form.client}
        <p class="small muted">The app signs its Users in with the OIDC client {form.client.name}, set on the <a href="/oidc-clients" use:link>OIDC clients</a> page.</p>
      {:else}
        <p class="small muted">If the app speaks OpenID Connect, its Users can sign in to it with their Marineris sign-in. This saves the route, then opens the form of its OIDC client.</p>
        <button type="button" onclick={addSignOn} disabled={busy}>Add single sign-on</button>
      {/if}
    </div>
    <label class="check"><input type="checkbox" bind:checked={form.custom_rate} /> Custom rate limit</label>
    {#if form.custom_rate}
      <div class="grid">
        <div class="field"><label for="re">Requests</label><input id="re" type="number" min="1" bind:value={form.rate_events} /></div>
        <div class="field"><label for="rw">Per window</label><input id="rw" bind:value={form.rate_window} placeholder="1m" /></div>
      </div>
    {/if}
    <label class="check"><input type="checkbox" bind:checked={form.enabled} /> Enabled</label>
  </form>
  {#snippet actions()}
    <button onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="route-form" disabled={busy}>{busy ? 'Applying…' : 'Save & apply'}</button>
  {/snippet}
</Modal>

<style>
  /* On a phone, two buttons beside the name, and the two answers told apart. */
  @media (max-width: 600px) {
    .routes td:first-child:not([colspan]) {
      padding-right: 9rem;
      min-height: 2rem;
    }
    .routes td {
      overflow-wrap: anywhere;
    }
    .routes td[data-label]::before {
      content: attr(data-label) ': ';
      color: var(--muted);
      font-size: 0.85rem;
    }
  }
</style>
