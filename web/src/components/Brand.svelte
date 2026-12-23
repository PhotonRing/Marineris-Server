<script>
  // The logo and name of the server, on one line: the menu and the Visitors' Hub.
  import { app } from '../lib/state.svelte.js';
  let brand = $derived(app.meta?.brand);
</script>

<div class="brand">
  <img src={brand?.logo || '/branding/icon-192.png'} alt="" />
  {#if brand?.custom_name}<span class="brand-name">{brand.name}</span>{:else}<span class="wordmark" role="img" aria-label="Marineris"></span>{/if}
</div>
