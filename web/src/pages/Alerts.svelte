<script>
  // The Alerts, one tab per address: a link or a reload opens the same one.
  import AlertHistory from '../components/AlertHistory.svelte';
  import AlertSettings from '../components/AlertSettings.svelte';
  import OpenAlerts from '../components/OpenAlerts.svelte';
  import { link, path } from '../lib/router.js';

  const tabs = [
    { path: '/alerts', label: 'Open', component: OpenAlerts },
    { path: '/alerts/history', label: 'History', component: AlertHistory },
    { path: '/alerts/settings', label: 'Settings', component: AlertSettings },
  ];
  const tab = $derived(tabs.find((t) => t.path === $path) ?? tabs[0]);
</script>

<nav class="tabs" aria-label="Alerts">
  {#each tabs as t (t.path)}
    <a href={t.path} use:link class:active={tab === t} aria-current={tab === t ? 'page' : undefined}>{t.label}</a>
  {/each}
</nav>
<tab.component />
