<script>
  // The mark of a stack that open Alerts are about, which leads to them. alerts is
  // { level, count } from the API, absent without one.
  import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { link } from '../lib/router.js';

  let { alerts } = $props();
  const critical = $derived(alerts?.level === 'critical');
</script>

{#if alerts}
  {@const Icon = critical ? OctagonAlert : TriangleAlert}
  <a href="/alerts" use:link class="badge {critical ? 'error' : 'warn'}" title="Open the Alerts page">
    <Icon size={13} aria-hidden="true" />{alerts.count} {critical ? 'critical ' : ''}Alert{alerts.count === 1 ? '' : 's'}
  </a>
{/if}

<style>
  a {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    text-decoration: none;
  }
  a:hover {
    text-decoration: underline;
  }
</style>
