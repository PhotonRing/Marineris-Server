<script>
  // The two figures of CrowdSec on the Status dashboard. Each loads by itself:
  // the Detections may take some seconds the first time.
  import { partOf } from '../lib/part.svelte.js';
  import Part from './Part.svelte';

  const bans = partOf('/api/crowdsec/bans');
  const detections = partOf('/api/crowdsec/detections');
</script>

<div class="figures">
  <Part part={bans} what="The Bans">
    {#snippet children(list)}
      <p class="stat">
        <span class="value">{list.length}</span>
        <span class="label">{list.length === 1 ? 'Ban' : 'Bans'} in force, without the downloaded lists</span>
      </p>
    {/snippet}
  </Part>
  <Part part={detections} what="The Detections">
    {#snippet children(list)}
      <p class="stat">
        <span class="value">{list.last_day}</span>
        <span class="label">{list.last_day === 1 ? 'Detection' : 'Detections'} in the last 24 hours</span>
      </p>
    {/snippet}
  </Part>
</div>

<style>
  .figures {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 11rem), 1fr));
    gap: 0.8rem 1.5rem;
    margin-top: 0.8rem;
  }
  p {
    margin: 0;
  }
</style>
