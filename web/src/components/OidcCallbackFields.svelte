<script>
  // The Callback addresses of an OIDC client.
  import { routeAddress } from '../lib/clientroute.js';
  import ListEditor from './ListEditor.svelte';

  // form: { callback_addresses }; error: formError(). route: the linked one;
  // elsewhere: the saved addresses that are not at its address.
  let { form, error, route = null, elsewhere = [] } = $props();
  let why = $derived(error.of('callback_addresses'));
</script>

<div class="field" role="group" aria-labelledby="oc-callbacks" aria-describedby="oc-callbacks-help">
  <span id="oc-callbacks" class="label">Callback addresses</span>
  <p class="small muted" id="oc-callbacks-help">
    Where the app takes Users back after signing in; any other address is refused. Copy them exactly from the app's settings
    or documentation, which may call them redirect URIs. They start with <code>https://</code>, with the app's own scheme
    (<code>app.immich:///…</code>), or with <code>http://</code> for localhost only.
  </p>
  {#if route && elsewhere.length}
    <div class="alert warning elsewhere">
      Not at the address of the route, {routeAddress(route)}: {elsewhere.join(', ')}. If the app has moved, sign-ins fail until these addresses are changed here and in the app.
    </div>
  {/if}
  <ListEditor bind:items={form.callback_addresses} placeholder="https://app.example.com/callback" itemLabel="Callback address" addLabel="Add an address" />
  {#if why}<div class="field-error" role="alert">{why}</div>{/if}
</div>

<style>
  .elsewhere {
    margin-bottom: 0.75rem;
    overflow-wrap: anywhere;
  }
</style>
