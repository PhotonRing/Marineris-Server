<script>
  // The server's history, on the Status dashboard. It loads by itself, with its
  // own error.
  import { bytes, bytesTop, percent, rate } from '../lib/figures.js';
  import { measurementsOf } from '../lib/measurements.svelte.js';
  import Graph from './Graph.svelte';
  import PeriodChoice from './PeriodChoice.svelte';

  const server = measurementsOf(() => '/api/measurements/server');
</script>

<section aria-labelledby="server-graphs">
  <div class="spread">
    <h2 id="server-graphs">Server</h2>
    <PeriodChoice />
  </div>
  {#if server.error}
    <div class="alert error" role="alert">{server.error}</div>
  {/if}
  {#if server.data}
    <div class="graphs">
      <Graph title="Processor" lines={[{ series: server.data.cpu }]} max={100} format={percent} />
      <Graph title="Memory" lines={[{ series: server.data.memory }]} max={server.data.memory_total ?? bytesTop} format={bytes} />
      <Graph
        title="Network"
        lines={[{ name: 'In', series: server.data.network.in }, { name: 'Out', series: server.data.network.out }]}
        max={bytesTop}
        format={rate}
        note={server.data.network.container_only ? "Only what goes through Marineris's own container: the server's counters are not mounted in it." : ''}
      />
      <!-- Without a key: another disk may be called "Data" too. -->
      {#each server.data.disks as disk}
        <Graph
          title="Disk: {disk.name}"
          lines={[{ series: disk.used }]}
          max={disk.total ?? bytesTop}
          format={bytes}
          instead={disk.with_data ? "Not a separate disk, or not mounted: its folder is on the same disk as Marineris's data." : ''}
        />
      {/each}
    </div>
  {:else if !server.error}
    <p class="muted">Loading…</p>
  {/if}
</section>
