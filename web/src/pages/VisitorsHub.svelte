<script>
  // The Hub of someone who is not signed in: the apps shown to everyone. What it
  // loads must be on Authelia's list (visitorsPaths, internal/authelia/authelia.go).
  import Brand from '../components/Brand.svelte';
  import HubHead from '../components/HubHead.svelte';
  import HubTiles from '../components/HubTiles.svelte';
  import { address } from '../lib/router.js';

  let { hub } = $props();
</script>

<div class="visitors" class:hub-bg={hub.background}>
  <header class="visitors-bar">
    <Brand />
    <!-- A full page load, not use:link: Authelia sends /hub to the sign-in, then back to the full Hub. -->
    <a class="btn primary" href={address('/hub')}>Sign in</a>
  </header>
  <main class="main">
    <HubHead title={hub.title} level={1} />
    {#if hub.tiles.length}
      <HubTiles tiles={hub.tiles} noMatch="No app matches your search." />
    {:else}
      <div class="alert">No apps to show here. Sign in to see yours.</div>
    {/if}
  </main>
</div>
