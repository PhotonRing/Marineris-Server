<script>
  // Creates an OIDC client, or changes one. Each part of the form is a component
  // of its own, which edits its fields of `form` and shows the refusals about them.
  // Mounted while it is open.
  import { untrack } from 'svelte';
  import { post, put } from '../lib/api.js';
  import { APP_SESSION, accessBody, accessChange, accessForm } from '../lib/access.js';
  import { proposed, reproposed } from '../lib/clientroute.js';
  import { warningValues } from '../lib/clientwarnings.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';
  import OidcAccessFields from './OidcAccessFields.svelte';
  import OidcAddressField from './OidcAddressField.svelte';
  import OidcCallbackFields from './OidcCallbackFields.svelte';
  import OidcEmailNote from './OidcEmailNote.svelte';
  import OidcIdentityFields from './OidcIdentityFields.svelte';
  import OidcOptionFields from './OidcOptionFields.svelte';
  import OidcPresetField from './OidcPresetField.svelte';
  import OidcRouteField from './OidcRouteField.svelte';

  // client: the one to change; none creates one. oncreated receives the answer,
  // the only one with the Client secret; onchanged is called after each change.
  // startFrom: the route a new client starts from.
  let { domains, groups, users, routes, presets, client = null, startFrom = null, oncreated, onchanged, onclose } = $props();

  let open = $state(true);
  let busy = $state(false);
  const error = formError();
  const blank = () => ({
    preset: '', route_id: startFrom?.id ?? null, public: false, ...proposed({ route: startFrom }, domains),
  });
  let form = $state(
    untrack(() => {
      const from = client ? { ...$state.snapshot(client), route_id: client.route?.id ?? null, ...accessForm(client) } : blank();
      return Object.fromEntries(Object.keys(blank()).map((field) => [field, from[field]]));
    }),
  );

  // A route has at most one client.
  let free = $derived(routes.filter((r) => !r.client || r.client.id === client?.id));
  let route = $derived(routes.find((r) => r.id === form.route_id) ?? null);
  // The server judged the saved addresses against the saved route.
  let elsewhere = $derived((form.route_id === client?.route?.id && warningValues(client, 'address_mismatch')) || []);

  let preset = $derived(presets.find((p) => p.id === form.preset) ?? null);
  let address = $state(''); // of an app without a route, typed for the preset
  let withoutEmail = $derived(warningValues(client, 'no_email'));

  // Another preset, route or address fills the form in again.
  function choose(change) {
    const from = { preset, route, address };
    const to = { ...from, ...change };
    if (!client) Object.assign(form, reproposed($state.snapshot(form), from, to, domains));
    if (change.preset) form.public = false; // it has a secret
    form.preset = to.preset?.id ?? '';
    form.route_id = to.route?.id ?? null;
    address = to.address;
  }

  const addresses = () => form.callback_addresses.map((a) => a.trim()).filter(Boolean);

  async function create() {
    oncreated(await post('/api/oidc-clients', { ...general(), ...accessBody(form), client_id: form.client_id, preset: form.preset, public: form.public, callback_addresses: addresses() }));
  }

  // What the creation and the general update both send.
  const general = () => {
    const { name, domain_id, route_id, pkce, id_token_claims, refresh_tokens, secret_method } = form;
    return { name, domain_id, route_id, pkce, id_token_claims, refresh_tokens, ...(!form.public && { secret_method }) };
  };

  // The Callback addresses need a step-up, and so have a request of their own,
  // sent only when they changed. It goes first: when it is refused or the
  // step-up is given up, nothing is saved. When only the rest is refused, the
  // form says that the addresses are saved.
  let saved = untrack(() => client?.callback_addresses.join('\n'));
  let addressesSaved = $state(false);
  const opened = untrack(() => accessForm(client));
  async function change() {
    const path = `/api/oidc-clients/${client.id}`;
    if (addresses().join('\n') !== saved) {
      addressesSaved = false;
      const changed = await put(`${path}/callback-addresses`, { callback_addresses: addresses() });
      saved = changed.callback_addresses.join('\n');
      addressesSaved = true;
      onchanged();
    }
    const { name } = await put(path, { ...general(), ...accessChange($state.snapshot(form), opened) });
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
    {#if !client}<OidcPresetField {presets} {preset} {error} onchoose={(next) => choose({ preset: next })} />{/if}
    <OidcRouteField routes={free} {route} {error} onchoose={(next) => choose({ route: next })} existing={!!client} />
    {#if !client && preset && !route}<OidcAddressField {address} onchoose={(next) => choose({ address: next })} />{/if}
    <OidcIdentityFields {form} {domains} {error} existing={!!client} />
    <OidcCallbackFields {form} {error} {route} {elsewhere} />
    <OidcAccessFields {form} {groups} {users} {route} {error} />
    {#if withoutEmail}<OidcEmailNote users={withoutEmail} />{/if}
    {#if client}
      <p class="small muted">
        Someone who loses access is refused at their next sign-in. {APP_SESSION}
      </p>
    {/if}
    <OidcOptionFields {form} {error} existing={!!client} />
    <!-- Next to Save, which was just clicked. -->
    {#if addressesSaved && !busy}
      <div class="alert warning" role="alert">The new Callback addresses are already saved. The error above is about the other changes.</div>
    {/if}
  </form>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="oidc-client-form" disabled={busy}>{busy ? 'Applying…' : client ? 'Save' : 'Create client'}</button>
  {/snippet}
</Modal>
