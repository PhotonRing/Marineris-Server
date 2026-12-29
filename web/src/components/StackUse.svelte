<script>
  // One line in the header of a stack: what all its services use now. It loads by
  // itself, with its own error.
  import { bytes, percent, rate } from '../lib/figures.js';
  import { writeFigure } from '../lib/graph.js';
  import { measurementsOf } from '../lib/measurements.svelte.js';
  import { totalOf } from '../lib/serviceuse.js';

  let { stack } = $props();

  // The shortest period: only the current values are read.
  const measured = measurementsOf(() => '/api/measurements/services', '1h');
  let total = $derived(measured.data && totalOf(measured.data.services, stack));
  const say = (value, format) => writeFigure(value, format, 'not measured');
</script>

<div class="row small use" role="group" aria-label="What the stack uses now">
  {#if measured.error}
    <span class="muted">What the stack uses now cannot be read: {measured.error}</span>
  {:else if !measured.data}
    <span class="muted">Loading what the stack uses…</span>
  {:else if !total}
    <span class="muted">No container was running at the last measurement.</span>
  {:else}
    <span class="muted">Uses now:</span>
    <span title="100 % is the whole server, every processor included"><span class="muted">Processor</span> {say(total.cpu, percent)}</span>
    <span><span class="muted">Memory</span> {say(total.memory, bytes)}</span>
    {#if total.network}
      <span><span class="muted">Network in</span> {say(total.network.in, rate)}<span class="muted">, out</span> {say(total.network.out, rate)}</span>
    {:else}
      <span><span class="muted">Network</span> no figures of its own</span>
    {/if}
    {#if total.leftOut.length}
      <span class="muted">Without the traffic of {total.leftOut.join(', ')}: no network of {total.leftOut.length === 1 ? 'its' : 'their'} own</span>
    {/if}
  {/if}
</div>

<style>
  .use {
    column-gap: 1rem;
    margin-top: 0.35rem;
  }
</style>
