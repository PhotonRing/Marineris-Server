<script>
  // The route that serves the app of an OIDC client, or none.
  import { routeAddress } from '../lib/clientroute.js';
  import OidcPortalNote from './OidcPortalNote.svelte';

  // routes: those that can be chosen; route: the one that is; onchoose receives
  // another one, or null; existing: the client is being changed.
  let { routes, route, error, onchoose, existing = false } = $props();
</script>

<div class="field">
  <label for="oc-route">Route of the app</label>
  <select id="oc-route" bind:value={() => route?.id ?? null, (id) => onchoose(routes.find((r) => r.id === id) ?? null)} aria-describedby="oc-route-help" aria-invalid={!!error.of('route_id')}>
    <option value={null}>None (an app hosted elsewhere, for example)</option>
    {#each routes as r (r.id)}<option value={r.id}>{r.name} ({routeAddress(r)})</option>{/each}
  </select>
  <div class="help" id="oc-route-help">
    {existing ? '' : 'It fills in the name, the domain, the start of the Callback address and who may sign in. '}The route itself is not changed. While the client is on, the Hub shows the app only to Users whom both admit.
  </div>
  {#if error.of('route_id')}<div class="field-error" role="alert">{error.of('route_id')}</div>{/if}
</div>
{#if route && route.auth !== 'none'}<OidcPortalNote />{/if}
