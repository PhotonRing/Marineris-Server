<script>
  // The server's history, on the Status dashboard. It loads by itself, with its
  // own error.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { bytes, bytesTop, percent, rate } from '../lib/figures.js';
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
      <Graph title="Processor" lines={[{ series: server.cpu }]} max={100} format={percent} />
      <Graph title="Memory" lines={[{ series: server.memory }]} max={server.memory_total ?? bytesTop} format={bytes} />
      <Graph
        title="Network"
        lines={[{ name: 'In', series: server.network.in }, { name: 'Out', series: server.network.out }]}
        max={bytesTop}
        format={rate}
        note={server.network.container_only ? "Only what goes through Marineris's own container: the server's counters are not mounted in it." : ''}
      />
      {#each server.disks as disk (disk.name)}
        <Graph title="Disk: {disk.name}" lines={[{ series: disk.used }]} max={disk.total ?? bytesTop} format={bytes} />
      {/each}
    </div>
  {/if}
</section>
