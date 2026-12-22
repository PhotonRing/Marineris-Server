<script>
  // Creates an OIDC client. Each part of the form is a component of its own,
  // which edits its fields of `form` and shows the refusals about them.
  // Mounted while it is open.
  import { untrack } from 'svelte';
  import { post } from '../lib/api.js';
  import { accessBody, accessForm } from '../lib/access.js';
  import { formError } from '../lib/formerror.svelte.js';
  import Modal from './Modal.svelte';
  import OidcAccessFields from './OidcAccessFields.svelte';
  import OidcCallbackFields from './OidcCallbackFields.svelte';
  import OidcIdentityFields from './OidcIdentityFields.svelte';

  // oncreated receives the answer, the only one with the Client secret.
  let { domains, groups, users, oncreated, onclose } = $props();

  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  let form = $state(untrack(() => ({ name: '', client_id: '', domain_id: domains[0].id, callback_addresses: [''], ...accessForm() })));

  const body = () => {
    const { auth, allow_list, ...rest } = form;
    return { ...rest, ...accessBody({ auth, allow_list }), callback_addresses: form.callback_addresses.filter((a) => a.trim()) };
  };

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      oncreated(await post('/api/oidc-clients', body()));
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }
</script>

<Modal bind:open title="New OIDC client" wide {onclose}>
  <!-- novalidate: the server says what is wrong, next to the field. -->
  <form id="oidc-client-form" onsubmit={save} novalidate>
    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    <OidcIdentityFields {form} {domains} {error} />
    <OidcCallbackFields {form} {error} />
    <OidcAccessFields {form} {groups} {users} {error} />
  </form>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="oidc-client-form" disabled={busy}>{busy ? 'Applying…' : 'Create client'}</button>
  {/snippet}
</Modal>
