<script>
  // The server's history, on the Status dashboard. It loads by itself, with its
  // own error.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { bytes, percent } from '../lib/figures.js';
  import Graph from './Graph.svelte';

  let server = $state.raw(null);
  let error = $state('');

  onMount(async () => {
    try {
      server = await get('/api/measurements/server?period=1h');
    } catch (err) {
      error = describe(err);
    }
  });
</script>

<section aria-labelledby="server-graphs">
  <h2 id="server-graphs">Server, last hour</h2>
  {#if error}
    <div class="alert error">{error}</div>
  {:else if !server}
    <p class="muted">Loading…</p>
  {:else}
    <div class="graphs">
      <Graph title="Processor" series={server.cpu} max={100} format={percent} />
      <Graph title="Memory" series={server.memory} max={server.memory_total ?? 0} format={bytes} />
    </div>
  {/if}
</section>
