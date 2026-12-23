<script>
  // The title of the Hub, with the date and the clock of whoever reads it.
  // offsetMs corrects their clock by the server's, when it is known; children
  // go beside the date.
  import { onDestroy } from 'svelte';

  let { title, level = 2, clock = true, offsetMs = 0, clockTitle = 'Your local time', children } = $props();

  let now = $state(Date.now());
  const timer = setInterval(() => (now = Date.now()), 1000);
  onDestroy(() => clearInterval(timer));

  let local = $derived.by(() => {
    const d = new Date(now + offsetMs);
    return {
      time: d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }),
      date: d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' }),
    };
  });
</script>

<div class="spread hub-head">
  <div>
    <svelte:element this={`h${level}`} class="hub-title">{title || 'Marineris'}</svelte:element>
    {#if clock}
      <div class="muted hub-date">
        <span>{local.date}</span>
        {@render children?.()}
      </div>
    {/if}
  </div>
  {#if clock}
    <div class="hub-clock" title={clockTitle}>{local.time}</div>
  {/if}
</div>
