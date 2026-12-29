<script>
  // The open Alerts, the same as on the Status dashboard.
  import AlertList from '../components/AlertList.svelte';
  import Part from '../components/Part.svelte';
  import { partOf } from '../lib/part.svelte.js';

  // An Alert opens and closes while the page is there.
  const open = partOf('/api/alerts', 60);
</script>

<section aria-label="Open Alerts">
  <Part part={open} what="The Alerts">
    {#snippet children(data)}<AlertList alerts={data.alerts} nothing="No Alert is open" onclosed={open.load} />{/snippet}
  </Part>
</section>
