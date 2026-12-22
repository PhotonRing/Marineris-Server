<script>
  // CrowdSec: who is banned and why. Each tab is a component of its own that
  // reads its own data, so that one that fails leaves the others usable.
  // They get the status, null until known, and recheck, which reads it again.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { link } from '../lib/router.js';
  import CrowdSecNotices from '../components/CrowdSecNotices.svelte';
  import CrowdSecSwitch from '../components/CrowdSecSwitch.svelte';
  import CrowdSecSharing from '../components/CrowdSecSharing.svelte';
  import CrowdSecBans from '../components/CrowdSecBans.svelte';
  import CrowdSecDetections from '../components/CrowdSecDetections.svelte';
  import CrowdSecTrusted from '../components/CrowdSecTrusted.svelte';
  import CrowdSecHelp from '../components/CrowdSecHelp.svelte';

  const tabs = [
    { id: 'bans', label: 'Bans', component: CrowdSecBans },
    { id: 'detections', label: 'Detections', component: CrowdSecDetections },
    { id: 'trusted', label: 'Trusted addresses', component: CrowdSecTrusted },
  ];

  let status = $state(null);
  let error = $state('');
  let tab = $state(tabs[0]);

  async function load() {
    try {
      status = await get('/api/crowdsec/status');
      error = '';
    } catch (err) {
      error = describe(err);
    }
  }
  onMount(load);
</script>

<div class="stack">
  <p class="muted small">
    CrowdSec watches the traffic of your routes and bans the addresses that attack them. How many requests an address may
    make is a separate limit: see the rate limits in the <a href="/settings" use:link>Settings</a>.
  </p>
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  {#if status}
    <CrowdSecNotices {status} />
    <CrowdSecSwitch enabled={status.enabled} onchanged={load} />
    <CrowdSecSharing {status} />
  {/if}

  <div class="tabs" role="tablist" aria-label="CrowdSec">
    {#each tabs as t (t.id)}
      <button id="tab-{t.id}" role="tab" aria-selected={tab.id === t.id} aria-controls="panel-{t.id}" class:active={tab.id === t.id} onclick={() => (tab = t)}>{t.label}</button>
    {/each}
  </div>
  <div id="panel-{tab.id}" class="stack" role="tabpanel" aria-labelledby="tab-{tab.id}">
    <tab.component {status} recheck={load} />
  </div>

  <CrowdSecHelp />
</div>
