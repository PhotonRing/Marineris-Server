<script>
  // The history of one service, or of a container that has none: what the API
  // gives at a path. It loads by itself, with its own error.
  import { bytes, bytesTop, limitTop, percent, percentTop } from '../lib/figures.js';
  import { measurementsOf } from '../lib/measurements.svelte.js';
  import Graph from './Graph.svelte';
  import PeriodChoice from './PeriodChoice.svelte';

  let { path } = $props();

  // The page that gives the path may work it out again and find the same one.
  const from = $derived(path);
  const service = measurementsOf(() => from);
  let limit = $derived(service.data?.memory_limit ?? null);
</script>

<PeriodChoice />
{#if service.error}
  <div class="alert error" role="alert">{service.error}</div>
{/if}
{#if service.data}
  <div class="graphs">
    <Graph title="Processor" lines={[{ series: service.data.cpu }]} max={percentTop} format={percent} note="100 % is the whole server, every processor included." />
    <Graph
      title="Memory"
      lines={[{ series: service.data.memory }]}
      max={limit === null ? bytesTop : (highest) => limitTop(highest, limit)}
      format={bytes}
      limit={limit === null ? null : { name: 'Limit', value: limit }}
    />
  </div>
{:else if !service.error}
  <p class="muted">Loading…</p>
{/if}
