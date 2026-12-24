<script>
  // The server's history, on the Status dashboard. It loads by itself, with its
  // own error.
  import { bytes, percent } from '../lib/figures.js';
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
      <Graph title="Processor" series={server.data.cpu} max={100} format={percent} />
      <Graph title="Memory" series={server.data.memory} max={server.data.memory_total ?? 0} format={bytes} />
    </div>
  {:else if !server.error}
    <p class="muted">Loading…</p>
  {/if}
</section>
