<script>
  // The Status dashboard. Each part loads by itself, with its own error; the
  // notices and the counters come from the same answer.
  import CertificatesCard from '../components/CertificatesCard.svelte';
  import Counters from '../components/Counters.svelte';
  import CrowdSecCard from '../components/CrowdSecCard.svelte';
  import MostUsed from '../components/MostUsed.svelte';
  import Notices from '../components/Notices.svelte';
  import Part from '../components/Part.svelte';
  import ServerGraphs from '../components/ServerGraphs.svelte';
  import { partOf } from '../lib/part.svelte.js';

  // An Alert opens and closes while the page is there.
  const overview = partOf('/api/overview', 60);
</script>

<div class="stack">
  <Notices {overview} />
  <ServerGraphs />
  <MostUsed />
  <div class="cards">
    <CertificatesCard />
    <CrowdSecCard />
  </div>
  <section aria-label="Counters">
    <Part part={overview} what="The counters">
      {#snippet children(data)}<Counters overview={data} />{/snippet}
    </Part>
  </section>
</div>

<style>
  .cards {
    display: grid;
    gap: 1rem;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr));
    align-items: start;
  }
</style>
