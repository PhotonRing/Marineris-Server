<script>
  // The mark of a stack that open Alerts are about, which leads to them. alerts is
  // { level, count } from the API, absent without one.
  import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { link } from '../lib/router.js';

  let { alerts } = $props();
  const critical = $derived(alerts?.level === 'critical');
  const said = $derived(alerts && `${alerts.count} Alert${alerts.count === 1 ? '' : 's'}`);
</script>

{#if alerts}
  {@const Icon = critical ? OctagonAlert : TriangleAlert}
  <a href="/alerts" use:link class="badge {critical ? 'error' : 'warn'}" aria-label={critical ? `${said}, critical` : said} title="Open the Alerts page">
    <Icon size={13} aria-hidden="true" /> {said}
  </a>
{/if}

<style>
  a {
    text-decoration: none;
  }
  a :global(svg) {
    vertical-align: -2px;
  }
  a:hover {
    text-decoration: underline;
  }
</style>
