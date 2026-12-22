<script>
  // The apps that sign their users in through Marineris.
  import { onMount } from 'svelte';
  import { get, del, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import { link } from '../lib/router.js';
  import OidcAccessDialog from '../components/OidcAccessDialog.svelte';
  import OidcClientForm from '../components/OidcClientForm.svelte';
  import OidcInstructions from '../components/OidcInstructions.svelte';
  import RestrictedTo from '../components/RestrictedTo.svelte';

  let clients = $state([]);
  let domains = $state([]);
  let groups = $state([]);
  let users = $state([]);
  let staging = $state(false);
  let loaded = $state(false);
  let error = $state('');
  let busy = $state(false);
  let creating = $state(false);
  let access = $state(null); // the client whose access is being changed
  let shown = $state(null); // the instructions on screen: { client, secret }

  async function load() {
    try {
      let settings;
      [clients, domains, settings, groups, users] = await Promise.all(
        ['oidc-clients', 'domains', 'settings', 'groups', 'users'].map((what) => get(`/api/${what}`)),
      );
      // Another certificate authority of one's own replaces the staging CA.
      staging = settings.acme_staging && !settings.acme_directory;
      loaded = true;
      error = '';
    } catch (err) {
      error = describe(err);
    }
  }
  onMount(load);

  function created({ client_secret: secret, ...client }) {
    creating = false;
    shown = { client, secret };
    toast(`OIDC client ${client.name} created`);
    load();
  }

  function accessSaved(client) {
    access = null;
    toast(`Access to ${client.name} saved`);
    load();
  }

  async function remove(c) {
    if (!confirm(`Delete the OIDC client ${c.name}? Nobody will be able to sign in to the app through Marineris any more. The app itself may keep people signed in until its own session ends.`)) return;
    busy = true;
    try {
      await del(`/api/oidc-clients/${c.id}`);
      toast(`OIDC client ${c.name} deleted`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
    }
  }
</script>

<div class="stack">
  <div class="spread">
    <p class="muted small intro">Apps that sign their users in through Marineris (OpenID Connect) instead of keeping their own passwords.</p>
    <button class="primary" onclick={() => (creating = true)} disabled={!loaded || !domains.length || busy}>New client</button>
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
        app, then paste the values you are given into the app's settings: its Users sign in with their Marineris password and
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
              <td><strong>{c.name}</strong></td>
              <td class="mono small">{c.client_id}</td>
              <td class="mono small">{#if c.domain}{c.domain}{:else}<span class="badge warn" title="Its domain was removed: it has no issuer">no domain</span>{/if}</td>
              <td>
                {#if c.auth === 'restricted'}<RestrictedTo list={c.allow_list} />
                {:else}<span class="badge ok" title="Any User, with two factors">Any User</span>{/if}
              </td>
              <td>{#if c.enabled}<span class="badge ok">On</span>{:else}<span class="badge" title="Nobody can sign in to the app through Marineris">Off</span>{/if}</td>
              <td>
                <div class="row end">
                  <button class="small" onclick={() => (shown = { client: c, secret: '' })}>Instructions</button>
                  <button class="small" onclick={() => (access = c)} disabled={busy}>Access</button>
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

{#if creating}<OidcClientForm {domains} {groups} {users} oncreated={created} onclose={() => (creating = false)} />{/if}
{#if access}<OidcAccessDialog client={access} {groups} {users} onsaved={accessSaved} onclose={() => (access = null)} />{/if}
{#if shown}<OidcInstructions client={shown.client} secret={shown.secret} onclose={() => (shown = null)} />{/if}

<style>
  .intro {
    flex: 1 1 16rem;
  }
</style>
