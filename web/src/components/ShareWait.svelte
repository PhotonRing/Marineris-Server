<script>
  // While Docker starts the containers of a stack with a Network share: a machine that
  // does not answer holds it for minutes. Said after a moment, as most of them answer.
  import { hasNetworkShare } from '../lib/sharewait.js';
  import { app } from '../lib/state.svelte.js';

  let { busy, compose, shares = [] } = $props();
  // Nothing waits for Docker while the question about a changed share is open.
  let waits = $derived(!!busy && !app.shareChanges && (shares.length > 0 || hasNetworkShare(compose)));
  let shown = $state(false);

  $effect(() => {
    if (!waits) return;
    const timer = setTimeout(() => (shown = true), 1000);
    return () => {
      clearTimeout(timer);
      shown = false;
    };
  });
</script>

<div role="status">
  {#if shown}
    <div class="alert">This stack uses a Network share. If the other machine does not answer, this can take about three minutes: Marineris waits for Docker, it is not stuck.</div>
  {/if}
</div>
