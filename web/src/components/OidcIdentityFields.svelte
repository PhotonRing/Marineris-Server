<script>
  // What an OIDC client is called: its name, its client ID, and the domain
  // whose portal the app signs in at.
  import { untrack } from 'svelte';
  import { proposeClientID } from '../lib/clientid.js';

  // form: { name, client_id, domain_id }; error: formError(); existing: the
  // client is being changed, and keeps its ID.
  let { form, domains, error, existing = false } = $props();

  // The ID follows the name until it is typed; emptied, it follows again.
  let typed = $state(untrack(() => existing));
  // A client whose domain was removed has none to show.
  const lost = untrack(() => form.domain_id === null);

  function named() {
    if (!typed) form.client_id = proposeClientID(form.name);
  }
</script>

{#snippet refusal(field)}
  {#if error.of(field)}<div class="field-error" role="alert">{error.of(field)}</div>{/if}
{/snippet}

<div class="grid">
  <div class="field">
    <label for="oc-name">Name</label>
    <input id="oc-name" bind:value={form.name} oninput={named} placeholder="Nextcloud" autocomplete="off" aria-describedby="oc-name-help" aria-invalid={!!error.of('name')} />
    <div class="help" id="oc-name-help">Users see it when they sign in to the app</div>
    {@render refusal('name')}
  </div>
  <div class="field">
    <label for="oc-id">Client ID</label>
    <input id="oc-id" class="mono" bind:value={form.client_id} readonly={existing} oninput={() => (typed = form.client_id !== '')} autocomplete="off" spellcheck="false" aria-describedby="oc-id-help" aria-invalid={!!error.of('client_id')} />
    <div class="help" id="oc-id-help">{existing ? 'It cannot be changed.' : 'Proposed from the name. It cannot be changed afterwards.'}</div>
    {@render refusal('client_id')}
  </div>
  {#if domains.length > 1 || lost}
    <div class="field">
      <label for="oc-domain">Domain</label>
      <select id="oc-domain" bind:value={form.domain_id} aria-describedby="oc-domain-help" aria-invalid={!!error.of('domain_id')}>
        {#if lost}<option value={null}>None (its domain was removed)</option>{/if}
        {#each domains as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
      </select>
      <div class="help" id="oc-domain-help">The app signs its users in at this domain's portal</div>
    </div>
  {/if}
</div>
{@render refusal('domain_id')}
