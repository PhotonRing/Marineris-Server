<script>
  // The apps that sign their users in through Marineris.
  import { onMount } from 'svelte';
  import { get, post, del, describe } from '../lib/api.js';
  import { APP_SESSION } from '../lib/access.js';
  import { warningValues } from '../lib/clientwarnings.js';
  import { toast } from '../lib/state.svelte.js';
  import { link, navigate, path } from '../lib/router.js';
  import OidcClientForm from '../components/OidcClientForm.svelte';
  import OidcInstructions from '../components/OidcInstructions.svelte';
  import RestrictedTo from '../components/RestrictedTo.svelte';

  let clients = $state([]);
  let domains = $state([]);
  let routes = $state([]);
  let groups = $state([]);
  let users = $state([]);
  let presets = $state([]);
  let staging = $state(false);
  let loaded = $state(false);
  let error = $state('');
  let busy = $state(false);
  let creating = $state(null); // the form of a new client: { route }, the one it starts from or null
  let editing = $state(null); // the client in the form
  let shown = $state(null); // the instructions on screen: { client, secret }

  async function load() {
    try {
      let settings;
      [clients, domains, settings, routes, groups, users, presets] = await Promise.all(
        ['oidc-clients', 'domains', 'settings', 'routes', 'groups', 'users', 'oidc-presets'].map((what) => get(`/api/${what}`)),
      );
      // Another certificate authority of one's own replaces the staging CA.
      staging = settings.acme_staging && !settings.acme_directory;
      loaded = true;
      error = '';
    } catch (err) {
      error = describe(err);
    }
  }
  // Only from there: the visitor may have left for another page meanwhile.
  const starting = () => $path.startsWith('/oidc-clients/new/');
  const forgetRoute = () => starting() && navigate('/oidc-clients', { replace: true });

  // /oidc-clients/new/<route>, from the form of a route, starts a client for it.
  onMount(async () => {
    await load();
    if (!starting()) return;
    const id = Number($path.match(/^\/oidc-clients\/new\/(\d+)$/)?.[1]);
    const route = routes.find((r) => r.id === id && !r.client);
    if (route) creating = { route };
    else if (loaded) forgetRoute();
  });

  function closeNew() {
    creating = null;
    forgetRoute();
  }

  const mismatch = (c) => warningValues(c, 'address_mismatch');
  const withoutEmail = (c) => warningValues(c, 'no_email');

  function created({ client_secret: secret, ...client }) {
    closeNew();
    shown = { client, secret };
    toast(`OIDC client ${client.name} created`);
    load();
  }

  async function act(run) {
    busy = true;
    try {
      await run();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
    }
  }

  const NOBODY = `Nobody will be able to sign in to the app through Marineris any more. ${APP_SESSION}`;

  function setEnabled(c, on) {
    if (!on && !confirm(`Turn off the OIDC client ${c.name}? ${NOBODY} You can turn it on again: its setup and its secret are kept.`)) return;
    return act(async () => {
      await post(`/api/oidc-clients/${c.id}/${on ? 'enable' : 'disable'}`);
      toast(`OIDC client ${c.name} turned ${on ? 'on' : 'off'}`);
      await load();
    });
  }

  function replaceSecret(c) {
    if (!confirm(`Replace the Client secret of ${c.name}? The present one stops working: nobody can sign in to the app through Marineris until you paste the new one into it.`)) return;
    return act(async () => {
      const { client_secret: secret, ...client } = await post(`/api/oidc-clients/${c.id}/secret`);
      shown = { client, secret };
      toast(`Client secret of ${c.name} replaced`);
    });
  }

  function remove(c) {
    if (!confirm(`Delete the OIDC client ${c.name}? ${NOBODY}`)) return;
    return act(async () => {
      await del(`/api/oidc-clients/${c.id}`);
      toast(`OIDC client ${c.name} deleted`);
      await load();
    });
  }
</script>

<div class="stack">
  <div class="spread">
    <p class="muted small intro">Apps that sign their users in through Marineris (OpenID Connect) instead of keeping their own passwords.</p>
    <button class="primary" onclick={() => (creating = { route: null })} disabled={!loaded || !domains.length || busy}>New client</button>
  </div>
  {#if error}<div class="alert error">{error}</div>{/if}
  {#if loaded && !domains.length}
    <div class="alert">Add a domain first on the <a href="/domains" use:link>Domains</a> page.</div>
  {/if}
  {#if staging}
    <div class="alert warning">
      Certificates come from the Let's Encrypt staging CA: apps refuse the portal's certificate, so signing in to them fails.
      Switch to production in the <a href="/settings" use:link>Settings</a>.
    </div>
  {/if}
  {#if loaded && !clients.length}
    <div class="card">
      <h2>No OIDC clients yet</h2>
      <p class="muted">
        Many self-hosted apps, such as Nextcloud, Immich or Grafana, can hand their sign-in to Marineris. Create a client for the
        app, from its preset if it has one, then paste the values you are given into the app's settings: its Users sign in with their Marineris password and
        second factor.
      </p>
    </div>
  {:else if loaded}
    <div class="card table-wrap">
      <table>
        <thead><tr><th>Name</th><th>Client ID</th><th>Domain</th><th>Access</th><th>State</th><th></th></tr></thead>
        <tbody>
          {#each clients as c (c.id)}
            <tr>
              <td>
                <strong>{c.name}</strong>{#if c.public}{' '}<span class="badge" title="Without a secret">Public client</span>{/if}
                {#if c.route}<div class="small muted">Route: {c.route.name}</div>{/if}
                {#if mismatch(c)}<span class="badge warn" title="Not at the address of its route: {mismatch(c).join(', ')}">address mismatch</span>{/if}
                {#if withoutEmail(c)}<span class="badge warn" title="The app needs an e-mail address, and gets none for: {withoutEmail(c).join(', ')}">e-mail missing</span>{/if}
              </td>
              <td class="mono small">{c.client_id}</td>
              <td class="mono small">{#if warningValues(c, 'no_domain')}<span class="badge warn" title="Its domain was removed: it has no issuer">no domain</span>{:else}{c.domain}{/if}</td>
              <td>
                {#if c.auth === 'restricted'}<RestrictedTo list={c.allow_list} empty={!!warningValues(c, 'empty_allow_list')} />
                {:else}<span class="badge ok" title="Any User, with two factors">Any User</span>{/if}
              </td>
              <td>{#if c.enabled}<span class="badge ok">On</span>{:else}<span class="badge" title="Nobody can sign in to the app through Marineris">Off</span>{/if}</td>
              <td>
                <div class="row nowrap end">
                  <button class="small" onclick={() => (shown = { client: c, secret: '' })}>Instructions</button>
                  <button class="small" onclick={() => (editing = c)} disabled={busy}>Edit</button>
                  <button class="small" onclick={() => setEnabled(c, !c.enabled)} disabled={busy}>{c.enabled ? 'Turn off' : 'Turn on'}</button>
                  <button class="small danger" onclick={() => remove(c)} disabled={busy}>Delete</button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if creating}<OidcClientForm {domains} {groups} {users} {routes} {presets} startFrom={creating.route} oncreated={created} onclose={closeNew} />{/if}
{#if editing}<OidcClientForm {domains} {groups} {users} {routes} {presets} client={editing} onchanged={load} onclose={() => (editing = null)} />{/if}
{#if shown}<OidcInstructions client={shown.client} preset={presets.find((p) => p.id === shown.client.preset)} secret={shown.secret} {busy} onreplace={() => replaceSecret(shown.client)} onclose={() => (shown = null)} />{/if}

<style>
  .intro {
    flex: 1 1 16rem;
  }
</style>
