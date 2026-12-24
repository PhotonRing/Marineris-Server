<script>
  // On the Status dashboard: the services that used the most over the period of
  // the graphs, each with its own graphs. It loads by itself, with its own error.
  import { containerMetricsAddress } from '../lib/containeraddress.js';
  import { bytes, percent } from '../lib/figures.js';
  import { writeFigure } from '../lib/graph.js';
  import { measurementsOf } from '../lib/measurements.svelte.js';
  import { PERIODS } from '../lib/periods.js';
  import { link } from '../lib/router.js';
  import { mostUsed } from '../lib/serviceuse.js';
  import { metricsAddress } from '../lib/stackaddress.js';
  import Choice from './Choice.svelte';

  const FIGURES = [
    { value: 'cpu', name: 'Processor' },
    { value: 'memory', name: 'Memory' },
  ];
  const measured = measurementsOf(() => '/api/measurements/services');

  let figure = $state('cpu');
  let format = $derived(figure === 'cpu' ? percent : bytes);
  let services = $derived(measured.data && mostUsed(measured.data.services, figure));
  let over = $derived(PERIODS.find((p) => p.value === measured.period).last);
  // Only averages are kept that far back (lib/graph.js, isAveraged).
  let highest = $derived(['7d', '90d'].includes(measured.period) ? 'Highest average' : 'Highest');

  // Where the graphs of a service are, '' once it is gone.
  function address(s) {
    if (s.service_page) return metricsAddress(s.stack, s.name);
    return s.container && containerMetricsAddress(s.container);
  }
</script>

<section class="card" aria-labelledby="most-used">
  <div class="spread">
    <h2 id="most-used">Services using the most</h2>
    <Choice label="Sort the services by" options={FIGURES} value={figure} onchoose={(value) => (figure = value)} />
  </div>
  {#if measured.error}
    <div class="alert error" role="alert">What the services use cannot be read: {measured.error}</div>
  {/if}
  {#if services?.length}
    <p class="muted small">
      Sorted by their average over the last {over}, while they ran.{#if figure === 'cpu'}{' '}100 % is the whole server, every processor included.{/if}
    </p>
    <table class="stacked">
      <thead>
        <tr><th scope="col">Service</th><th scope="col">Average</th><th scope="col">{highest}</th><th scope="col">Now</th></tr>
      </thead>
      <tbody>
        {#each services as s (`${s.stack}/${s.name}`)}
          {@const to = address(s)}
          <tr>
            <td>
              {#if to}<a href={to} use:link aria-label="Metrics of {s.name}{s.stack && ` in ${s.stack}`}">{s.name}</a>{:else}{s.name}{/if}
              {#if s.stack}<span class="muted small">{s.stack}</span>{/if}
              {#if !to}<span class="muted small">(no longer there)</span>{/if}
            </td>
            <td data-label="Average"><strong>{format(s[figure].average)}</strong></td>
            <td data-label={highest}>{format(s[figure].highest)}</td>
            <!-- On a phone, "Now" comes before a figure only. -->
            <td data-label={s[figure].current === null ? undefined : 'Now'}>{writeFigure(s[figure].current, format, s.running ? 'Not measured' : 'Not running')}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else if services}
    <p class="muted">No service was measured during this time.</p>
  {:else if !measured.error}
    <p class="muted">Loading…</p>
  {/if}
</section>

<style>
  p {
    margin: 0 0 0.5rem;
  }
  td {
    overflow-wrap: anywhere;
  }
  h2 {
    margin-bottom: 0.75rem; /* as the buttons beside it */
  }
  .spread {
    row-gap: 0;
  }
  tbody tr:last-child,
  tbody tr:last-child td {
    border-bottom: 0;
  }
  /* Level with one another, whatever their digits. */
  td:not(:first-child) {
    font-variant-numeric: tabular-nums;
  }
</style>
