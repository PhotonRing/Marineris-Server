<script>
  // Creates an OIDC client, or changes one. Each part of the form is a component
  // of its own, which edits its fields of `form` and shows the refusals about them.
  // Mounted while it is open.
  import { untrack } from 'svelte';
  import { post, put } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';
  import OidcCallbackFields from './OidcCallbackFields.svelte';
  import OidcIdentityFields from './OidcIdentityFields.svelte';
  import OidcOptionFields from './OidcOptionFields.svelte';

  // client: the one to change; none creates one. oncreated receives the answer,
  // the only one with the Client secret; onchanged is called after each change.
  let { domains, client = null, oncreated, onchanged, onclose } = $props();

  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  const blank = () => ({
    name: '', client_id: '', domain_id: domains[0]?.id ?? null, callback_addresses: [''],
    public: false, pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_basic',
  });
  let form = $state(
    untrack(() => {
      const from = client ? $state.snapshot(client) : blank();
      return Object.fromEntries(Object.keys(blank()).map((field) => [field, from[field]]));
    }),
  );

  const addresses = () => form.callback_addresses.map((a) => a.trim()).filter(Boolean);

  async function create() {
    oncreated(await post('/api/oidc-clients', { ...form, callback_addresses: addresses() }));
  }

  // The Callback addresses need a step-up, and so have a request of their own,
  // sent only when they changed. It goes first: when it is refused or the
  // step-up is given up, nothing is saved.
  let saved = untrack(() => client?.callback_addresses.join('\n'));
  async function change() {
    const path = `/api/oidc-clients/${client.id}`;
    if (addresses().join('\n') !== saved) {
      const changed = await put(`${path}/callback-addresses`, { callback_addresses: addresses() });
      saved = changed.callback_addresses.join('\n');
      onchanged();
    }
    const { client_id: _, callback_addresses: __, public: ___, ...general } = form;
    const { name } = await put(path, general);
    await onchanged(); // the page shows the new values before the form closes
    toast(`OIDC client ${name} saved`);
    open = false;
  }

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      await (client ? change() : create());
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }
</script>

<Modal bind:open title={client ? `Edit ${client.name}` : 'New OIDC client'} wide {onclose}>
  <!-- novalidate: the server says what is wrong, next to the field. -->
  <form id="oidc-client-form" onsubmit={save} novalidate>
    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    <OidcIdentityFields {form} {domains} {error} existing={!!client} />
    <OidcCallbackFields {form} {error} />
    <OidcOptionFields {form} {error} existing={!!client} />
  </form>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="oidc-client-form" disabled={busy}>{busy ? 'Applying…' : client ? 'Save' : 'Create client'}</button>
  {/snippet}
</Modal>
