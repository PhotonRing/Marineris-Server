<script>
  // Who may reach a route.
  import RestrictedTo from './RestrictedTo.svelte';

  let { route } = $props();
</script>

{#if route.auth === 'restricted'}<RestrictedTo list={route.allow_list} />
{:else if route.auth === 'authelia'}<span class="badge ok" title="Any User, with two factors">Signed-in</span>
{:else}<span class="badge warn" title="Anyone">Public</span>{/if}
