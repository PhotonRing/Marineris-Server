<script>
  // CrowdSec on the Status dashboard: whether it protects the server, and what
  // it did. Turned off, nothing else matters.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { partOf } from '../lib/part.svelte.js';
  import { link } from '../lib/router.js';
  import CrowdSecFigures from './CrowdSecFigures.svelte';
  import Part from './Part.svelte';

  const status = partOf('/api/crowdsec/status', 60);
</script>

<section class="card" aria-labelledby="crowdsec-title">
  <div class="spread head">
    <h2 id="crowdsec-title">CrowdSec</h2>
    <a href="/crowdsec" use:link class="row tight inline" aria-label="Open CrowdSec">open<ArrowRight size={14} aria-hidden="true" /></a>
  </div>
  <Part part={status} what="The state of CrowdSec">
    {#snippet children(s)}
      {#if !s.enabled}
        <p><span class="badge warn">off</span> Bans are not enforced.</p>
      {:else if !s.answering}
        <p>
          <span class="badge error">unavailable</span>
          {isOldCompose(s.problem) ? 'Bans are enforced as before, but they cannot be seen until compose.yml is updated.' : 'Your routes still work, but Bans and Detections cannot be seen.'}
        </p>
      {:else}
        <p><span class="badge ok">on</span> Bans are enforced.</p>
        <CrowdSecFigures />
      {/if}
    {/snippet}
  </Part>
</section>

<style>
  .head {
    align-items: baseline;
  }
  p {
    margin: 0;
  }
</style>
