<script>
  // The history of one service, or of a container that has none: what the API
  // gives at a path. It loads by itself, with its own error. On the page of a
  // stack, stack is its name and onservice shows the graphs of another of its
  // services.
  import { containerMetricsAddress } from '../lib/containeraddress.js';
  import { bytes, bytesTop, limitTop, percent, percentTop, rate } from '../lib/figures.js';
  import { measurementsOf } from '../lib/measurements.svelte.js';
  import { link } from '../lib/router.js';
  import { metricsAddress } from '../lib/stackaddress.js';
  import Graph from './Graph.svelte';
  import PeriodChoice from './PeriodChoice.svelte';

  let { path, stack = '', onservice } = $props();

  // The page that gives the path may work it out again and find the same one.
  const from = $derived(path);
  const service = measurementsOf(() => from);
  let limit = $derived(service.data?.memory_limit ?? null);
  let network = $derived(service.data?.network);
  let elsewhere = $derived(network?.elsewhere);
</script>

{#snippet whereToLook()}
  {#if elsewhere.uses === 'server'}
    No figures of its own: it uses the server's network. Look at <a href="/dashboard" use:link>the server's graphs</a>.
  {:else if elsewhere.uses === 'none'}
    It has no network.
  {:else if elsewhere.service && elsewhere.stack === stack}
    No figures of its own: it uses the network of <button class="as-link" onclick={() => onservice(elsewhere.service)}>{elsewhere.service}</button>.
  {:else if elsewhere.service}
    No figures of its own: it uses the network of <a href={metricsAddress(elsewhere.stack, elsewhere.service)} use:link>{elsewhere.service}</a>, in the stack {elsewhere.stack}.
  {:else if elsewhere.container}
    No figures of its own: it uses the network of the container <a href={containerMetricsAddress(elsewhere.container)} use:link>{elsewhere.container}</a>.
  {:else}
    No figures of its own: it uses the network of a container that is no longer there.
  {/if}
{/snippet}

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
    <Graph
      title="Network"
      lines={[{ name: 'In', series: network.in }, { name: 'Out', series: network.out }]}
      max={bytesTop}
      format={rate}
      instead={elsewhere ? whereToLook : ''}
    />
  </div>
{:else if !service.error}
  <p class="muted">Loading…</p>
{/if}

<style>
  .as-link {
    display: inline;
    padding: 0;
    border: 0;
    background: none;
    color: var(--accent-2);
    white-space: normal;
    font: inherit;
  }
  .as-link:hover {
    text-decoration: underline;
  }
</style>
