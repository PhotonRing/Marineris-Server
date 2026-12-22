<script>
  // Changes who may sign in to the app of an OIDC client. Mounted while it is
  // open.
  import { untrack } from 'svelte';
  import { put } from '../lib/api.js';
  import { accessBody, accessForm } from '../lib/access.js';
  import { formError } from '../lib/formerror.svelte.js';
  import Modal from './Modal.svelte';
  import OidcAccessFields from './OidcAccessFields.svelte';

  let { client, groups, users, onsaved, onclose } = $props();
  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  let form = $state(untrack(() => accessForm(client)));

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      onsaved(await put(`/api/oidc-clients/${client.id}`, accessBody(form)));
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }
</script>

<Modal bind:open title="Access to {client.name}" wide {onclose}>
  <form id="oidc-access-form" onsubmit={save} novalidate>
    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    <OidcAccessFields {form} {groups} {users} {error} />
  </form>
  <p class="small muted">
    Someone who loses access is refused at their next sign-in. The app itself may keep them signed in until its own session
    ends.
  </p>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="oidc-access-form" disabled={busy}>{busy ? 'Applying…' : 'Save'}</button>
  {/snippet}
</Modal>
