<script>
  // The addresses outside Marineris that it sends messages to. The API never
  // gives an address or a token back: the list shows the scheme and the host.
  import { onMount } from 'svelte';
  import { get, post, del, describe } from '../lib/api.js';
  import { fromNow } from '../lib/fromnow.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { outcome } from '../lib/webhooks.js';
  import WebhookForm from '../components/WebhookForm.svelte';

  let webhooks = $state([]);
  let formats = $state([]);
  let loaded = $state(false);
  let error = $state('');
  let editing = $state(null); // the form on screen: { webhook }, null for a new one
  let added = $state(null); // the webhook just added
  let testing = $state(0); // the ID of the one being tested
  let tested = $state({}); // by ID, how the last test went: { ok, text }

  async function load() {
    try {
      ({ webhooks, formats } = await get('/api/webhooks'));
      loaded = true;
      error = '';
    } catch (err) {
      error = describe(err);
    }
  }
  onMount(load);

  let isOwner = $derived(!!app.session?.rights?.owner);
  const lockedOut = (w) => w.place === 'local' && !isOwner;

  async function saved(webhook, isNew) {
    delete tested[webhook.id]; // it was about the former address
    if (isNew) added = webhook;
    toast(`Webhook ${webhook.name} ${isNew ? 'added' : 'saved'}`);
    await load();
  }

  async function test(w) {
    testing = w.id;
    delete tested[w.id];
    try {
      tested[w.id] = outcome(await post(`/api/webhooks/${w.id}/test`));
      await load();
    } catch (err) {
      tested[w.id] = { ok: false, text: describe(err) };
    } finally {
      testing = 0;
    }
  }

  async function remove(w) {
    if (!confirm(`Delete the webhook ${w.name}? ${w.used ? 'It is a destination of the Alerts: nothing' : 'Nothing'} will be sent to it any more.`)) return;
    try {
      await del(`/api/webhooks/${w.id}`);
      if (added?.id === w.id) added = null;
      toast(`Webhook ${w.name} deleted`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    }
  }
</script>

<div class="stack">
  <div class="spread">
    <p class="muted small intro">
      Addresses outside Marineris that it sends messages to, in the format of the app that receives them. Addresses and
      tokens are encrypted, and never shown again. Only the Owner adds or changes one on the local network.
    </p>
    <button class="primary" onclick={() => (editing = { webhook: null })} disabled={!loaded}>New webhook</button>
  </div>
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  <div role="status">
    {#if added && !added.used}
      <div class="alert">
        <strong>{added.name}</strong> is added. This webhook is not used yet: nothing is sent to it until you choose it as a destination.
      </div>
      {#if added.place === 'route'}
        <div class="alert warning">
          <strong>{added.name}</strong> is on this server: it cannot announce a failure of Caddy or of the server. Add another destination for those.
        </div>
      {/if}
    {/if}
  </div>
  {#if loaded && !webhooks.length}
    <div class="card">
      <h2>No webhooks yet</h2>
      <p class="muted">Add one to be told where you already look, then send it a test.</p>
    </div>
  {:else if loaded}
    <div class="card table-wrap">
      <table class="stacked webhooks">
        <thead><tr><th>Name</th><th>Address</th><th>Format</th><th>Last success</th><th><span class="visually-hidden">Actions</span></th></tr></thead>
        <tbody>
          {#each webhooks as w (w.id)}
            <tr>
              <td>
                <strong>{w.name}</strong>
                {#if !w.used}<span class="badge" title="Nothing is sent to it, except tests">Not used</span>{/if}
              </td>
              <td class="mono small address">
                {#if w.host}{w.scheme}://{w.host}{#if w.token_set}<div class="muted">with a token</div>{/if}
                  {#if w.place === 'route'}<div class="muted place">Route of this server: cannot announce a failure of Caddy or of the server</div>
                  {:else if w.place === 'local'}<div class="muted place">Local network{w.scheme === 'http' ? ', not encrypted' : ''}</div>{/if}
                {:else}<span class="badge error" title="Edit the webhook and enter its address again">unreadable</span>{/if}
              </td>
              <td class="small" data-label="Format:">{formats.find((f) => f.id === w.format)?.name ?? w.format}</td>
              <td class="small" data-label="Last success:">
                {#if w.last_success_at}<span title={new Date(w.last_success_at).toLocaleString()}>{fromNow(w.last_success_at)}</span>{:else}<span class="muted">never</span>{/if}
              </td>
              <td>
                <div class="row end actions">
                  <button class="small" onclick={() => test(w)} disabled={!!testing}>{testing === w.id ? 'Sending…' : 'Send a test'}</button>
                  <button class="small" onclick={() => (editing = { webhook: w })} disabled={!!testing || lockedOut(w)} title={lockedOut(w) ? 'Only the Owner changes a webhook on the local network' : undefined}>Edit</button>
                  <button class="small danger" onclick={() => remove(w)} disabled={!!testing}>Delete</button>
                </div>
                <div class="small result" class:failed={tested[w.id] && !tested[w.id].ok} role="status">{tested[w.id]?.text ?? ''}</div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if editing}<WebhookForm webhook={editing.webhook} {formats} onsaved={saved} onclose={() => (editing = null)} />{/if}

<style>
  .intro {
    flex: 1 1 16rem;
  }
  .address {
    overflow-wrap: anywhere;
  }
  .place {
    font-family: system-ui, sans-serif;
    max-width: 22rem;
  }
  .result {
    text-align: right;
    color: var(--ok);
  }
  .result:not(:empty) {
    margin-top: 0.35rem;
  }
  .result.failed {
    color: var(--error);
  }
  @media (max-width: 600px) {
    .webhooks .actions {
      justify-content: flex-start;
      margin-top: 0.35rem;
    }
    .result {
      text-align: left;
    }
  }
</style>
