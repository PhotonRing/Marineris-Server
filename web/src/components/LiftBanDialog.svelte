<script>
  // Lifts the Ban of an address or range, wherever it is shown: set `address`
  // to ask, it is '' again once closed. A banned range that also covers the
  // address is named, and lifted only when asked. onlifted: called after every
  // attempt, since one that fails may have lifted a part.
  import { post, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';

  let { address = $bindable(''), onlifted = () => {} } = $props();

  let open = $state(false);
  let covering = $state([]); // the banned ranges the address is still in
  let error = $state('');
  let busy = $state(false);

  $effect(() => {
    open = !!address;
    covering = [];
    error = '';
    busy = false;
  });

  async function lift(target) {
    const asked = address;
    busy = true;
    error = '';
    let still;
    let failed = '';
    try {
      const done = await post('/api/crowdsec/bans/lift', { address: target });
      still = done.still_covered_by;
      toast(`Ban of ${done.address} lifted. It can take 15 seconds.`);
    } catch (err) {
      failed = describe(err);
      if (err.code === 'not_banned') still = err.details?.still_covered_by ?? [];
    }
    onlifted();
    if (asked !== address) {
      // Closed meanwhile.
      if (failed) toast(failed, 'error');
      return;
    }
    busy = false;
    if (!still) {
      error = failed;
      return;
    }
    covering = [...new Set([...covering.filter((range) => range !== target), ...still])];
    if (covering.length) return;
    if (failed) toast(failed, 'error');
    address = '';
  }
</script>

<Modal bind:open title={covering.length ? `${address} is still banned` : 'Lift a Ban'} onclose={() => (address = '')}>
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  {#if covering.length}
    <p role="alert">
      <strong class="mono">{address}</strong> has no Ban of its own any more, but it is in
      {covering.length > 1 ? 'banned ranges' : 'a banned range'}: <strong class="mono">{covering.join(', ')}</strong>.
    </p>
    <p class="small muted">Lifting a range lets every address in it back in, not only this one.</p>
  {:else}
    <p>
      Lift every Ban of <strong class="mono">{address}</strong>?
      {address.includes('/') ? 'Every address in this range' : 'This address'} can reach your server again, unless another Ban covers it.
    </p>
    <p class="small muted">It can take 15 seconds. The Detections are kept.</p>
  {/if}
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>{covering.length ? 'Leave it banned' : 'Cancel'}</button>
    {#each covering as range (range)}
      <button class="danger range" type="button" disabled={busy} onclick={() => lift(range)}>Lift {range}</button>
    {:else}
      <button class="primary" type="button" disabled={busy} onclick={() => lift(address)}>{busy ? 'Lifting…' : 'Lift the Ban'}</button>
    {/each}
  {/snippet}
</Modal>

<style>
  .mono {
    overflow-wrap: anywhere;
  }
  .range {
    white-space: normal;
    overflow-wrap: anywhere;
  }
</style>
