<script>
  // On every page while an Override is suspended, for those who can fix it:
  // the API tells nobody else.
  import { app } from '../lib/state.svelte.js';
  import { link } from '../lib/router.js';

  const names = { caddy: 'Caddy', authelia: 'Authelia' };
  const list = $derived(app.session?.suspended_overrides ?? []);
</script>

{#if list.length}
  <div class="alert warning suspended" role="status" aria-label="Suspended Overrides">
    {#each list as o (o.component)}
      <p><strong>The {names[o.component]} Override is suspended</strong>: {names[o.component]} runs without it. Reason: {o.reason}</p>
    {/each}
    <a href="/proxy" use:link>Fix or delete it on the Proxy &amp; SSO page</a>
  </div>
{/if}
