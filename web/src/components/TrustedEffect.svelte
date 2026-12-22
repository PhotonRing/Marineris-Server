<script>
  // What trusting an address does to the Bans in place, said before saving.
  // Not knowing is said too: it is never shown as "none".
  // state: 'checking', 'known' or 'unknown' (why says why).
  let { state, address = '', lifts = [], why = '' } = $props();

  const SHOWN = 8;
  const wider = $derived(lifts.filter((b) => b.wider));
</script>

{#snippet names(bans)}
  <strong class="mono">{bans.slice(0, SHOWN).map((b) => b.address).join(', ')}</strong>{#if bans.length > SHOWN}{' '}and {bans.length - SHOWN} more{/if}
{/snippet}

<div role="status">
  {#if state === 'checking'}
    <p class="small muted">Looking for the Bans it would lift…</p>
  {:else if state === 'unknown'}
    <div class="alert warning effect">
      <strong>Marineris cannot tell which Bans this would lift</strong>: {why}. You can still save: every Ban that shares an
      address with it is lifted once CrowdSec applies it, a banned range whole.
    </div>
  {:else if state === 'known'}
    <div class="alert effect" class:warning={lifts.length}>
      {#if lifts.length}
        <p>Trusting <strong class="mono">{address}</strong> lifts {lifts.length > 1 ? `${lifts.length} Bans` : 'the Ban'} of this server: {@render names(lifts)}.</p>
        {#if wider.length}
          <p>
            {@render names(wider)}
            {wider.length > 1 ? 'are banned ranges, lifted whole' : 'is a banned range, lifted whole'}: every address in
            {wider.length > 1 ? 'them' : 'it'} can reach your server again, not only the one you trust.
          </p>
        {/if}
      {:else}
        <p>No Ban of this server covers <strong class="mono">{address}</strong>.</p>
      {/if}
      <p class="small muted">If the Community list bans it, that Ban is lifted too.</p>
    </div>
  {/if}
</div>

<style>
  .effect {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .effect p {
    margin: 0 0 0.4rem;
  }
  .effect p:last-child {
    margin-bottom: 0;
  }
</style>
