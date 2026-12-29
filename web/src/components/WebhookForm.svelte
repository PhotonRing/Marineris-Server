<script>
  // Adds a webhook, or changes one. Mounted while it is open.
  import { untrack } from 'svelte';
  import { post, put } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { app } from '../lib/state.svelte.js';
  import { hints, inClear, reach, webhookBody } from '../lib/webhooks.js';
  import Modal from './Modal.svelte';

  // webhook: the one to change; none adds one. onsaved receives the answer, and
  // whether it is a new one.
  let { webhook = null, formats, onsaved, onclose } = $props();

  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  let form = $state(untrack(() => ({ name: webhook?.name ?? '', format: webhook?.format ?? formats[0].id, address: '', token: '', removeToken: false, local: webhook?.place === 'local' })));
  let kept = $derived(!!webhook?.host); // it has an address, which stays unless another is typed
  let tokens = $derived(formats.find((f) => f.id === form.format)?.token ?? 'optional');
  let hint = $derived(hints(form.format));
  let removing = $derived(form.removeToken && tokens === 'optional');
  let isOwner = $derived(!!app.session?.rights?.owner);
  let clear = $derived(form.local && (form.address.trim() ? inClear(form.address) : webhook?.scheme === 'http'));
  let addressChanges = $derived(!kept || !!form.address.trim());

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      const body = webhookBody($state.snapshot(form), webhook, tokens);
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
      <input id="wh-name" bind:value={form.name} maxlength="64" autocomplete="off" placeholder="My phone" aria-invalid={!!error.of('name')} aria-describedby="wh-name-error" />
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
      <input id="wh-address" type="url" bind:value={form.address} autocomplete="off" spellcheck="false" placeholder={kept ? `${webhook.scheme}://${webhook.host}/…` : form.local ? 'http://192.168.1.10/…' : hint.placeholder} aria-invalid={!!error.of('address')} aria-describedby="wh-address-help wh-address-error" />
      <div class="help" id="wh-address-help">{hint.address} {reach(form.local)} {kept ? 'Leave empty to keep the current one.' : ''}</div>
      {@render refusal('address')}
      {#if isOwner}
        <label class="check"><input type="checkbox" bind:checked={form.local} />On the local network</label>
      {/if}
      <div role="status">
        {#if clear}<div class="alert warning">With HTTP, the messages and the token can be read on the network. Use HTTPS if the app has it.</div>{/if}
      </div>
    </div>
    {#if tokens !== 'none'}
      <div class="field">
        <label for="wh-token">Token{tokens === 'optional' ? ' (optional)' : ''}</label>
        <input id="wh-token" type="password" bind:value={form.token} autocomplete="new-password" spellcheck="false" disabled={removing} aria-invalid={!!error.of('token')} aria-describedby="wh-token-help wh-token-error" />
        <div class="help" id="wh-token-help">
          {hint.token}
          {#if webhook?.token_set}{addressChanges ? 'Enter it again: the address changes.' : 'Leave empty to keep the current one. Changing the address asks for it again.'}{/if}
        </div>
        {@render refusal('token')}
        {#if webhook?.token_set && tokens === 'optional'}
          <label class="check"><input type="checkbox" bind:checked={form.removeToken} />Remove the token</label>
        {/if}
      </div>
    {:else if webhook?.token_set}
      <p class="small muted">This format has no token: the current one is removed.</p>
    {/if}
  </form>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="webhook-form" disabled={busy}>{webhook ? 'Save' : 'Add webhook'}</button>
  {/snippet}
</Modal>
