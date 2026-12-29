<script>
  // Adds a webhook, or changes one. Mounted while it is open.
  import { untrack } from 'svelte';
  import { post, put } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { webhookBody } from '../lib/webhooks.js';
  import Modal from './Modal.svelte';

  // webhook: the one to change; none adds one. onsaved receives the answer, and
  // whether it is a new one.
  let { webhook = null, formats, onsaved, onclose } = $props();

  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  let form = $state(untrack(() => ({ name: webhook?.name ?? '', format: webhook?.format ?? formats[0].id, address: '', token: '', removeToken: false })));
  let kept = $derived(!!webhook?.host); // it has an address, which stays unless another is typed
  let addressChanges = $derived(!kept || !!form.address.trim());

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      const body = webhookBody($state.snapshot(form), webhook);
      const answer = webhook ? await put(`/api/webhooks/${webhook.id}`, body) : await post('/api/webhooks', body);
      await onsaved(answer, !webhook);
      open = false;
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet refusal(name)}
  <div class="field-error" id="wh-{name}-error" role="alert">{error.of(name)}</div>
{/snippet}

<Modal bind:open title={webhook ? `Edit ${webhook.name}` : 'New webhook'} {onclose}>
  <!-- novalidate: the server says what is wrong, next to the field. -->
  <form id="webhook-form" onsubmit={save} novalidate>
    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    <div class="field">
      <label for="wh-name">Name</label>
      <input id="wh-name" bind:value={form.name} maxlength="64" autocomplete="off" placeholder="My script" aria-invalid={!!error.of('name')} aria-describedby="wh-name-error" />
      {@render refusal('name')}
    </div>
    <div class="field">
      <label for="wh-format">Format</label>
      <select id="wh-format" bind:value={form.format} aria-invalid={!!error.of('format')} aria-describedby="wh-format-error">
        {#each formats as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
      </select>
      {@render refusal('format')}
    </div>
    <div class="field">
      <label for="wh-address">Address</label>
      <input id="wh-address" type="url" bind:value={form.address} autocomplete="off" spellcheck="false" placeholder={kept ? `${webhook.scheme}://${webhook.host}/…` : 'https://hooks.example.com/path'} aria-invalid={!!error.of('address')} aria-describedby="wh-address-help wh-address-error" />
      <div class="help" id="wh-address-help">{kept ? 'Leave empty to keep the current one.' : 'HTTPS, to a server on the internet.'}</div>
      {@render refusal('address')}
    </div>
    <div class="field">
      <label for="wh-token">Token (optional)</label>
      <input id="wh-token" type="password" bind:value={form.token} autocomplete="new-password" spellcheck="false" disabled={form.removeToken} aria-invalid={!!error.of('token')} aria-describedby="wh-token-help wh-token-error" />
      <div class="help" id="wh-token-help">
        {#if webhook?.token_set}{addressChanges ? 'Enter it again: the address changes.' : 'Leave empty to keep the current one. Changing the address asks for it again.'}
        {:else}Sent with each message, as “Authorization: Bearer”.{/if}
      </div>
      {@render refusal('token')}
      {#if webhook?.token_set}
        <label class="check"><input type="checkbox" bind:checked={form.removeToken} />Remove the token</label>
      {/if}
    </div>
  </form>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="webhook-form" disabled={busy}>{webhook ? 'Save' : 'Add webhook'}</button>
  {/snippet}
</Modal>
