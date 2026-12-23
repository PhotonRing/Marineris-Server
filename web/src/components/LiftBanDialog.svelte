<script>
  // Lifts the Ban of an address or range, wherever it is shown: set `address`
  // to ask, it is '' again once closed. A banned range that also covers the
  // address is named, and lifted only when asked. A downloaded list that still
  // bans it is named too: ontrust is called with the address to trust it.
  // onlifted: called after every attempt, since one that fails may have lifted
  // a part.
  import { post, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';

  let { address = $bindable(''), onlifted = () => {}, ontrust = () => {} } = $props();

  let open = $state(false);
  let covering = $state([]); // the banned ranges the address is still in
  let listed = $state(''); // the downloaded list that still bans it: 'community', 'list', 'unknown' or ''
  let error = $state('');
  let busy = $state(false);

  $effect(() => {
    open = !!address;
    covering = [];
    listed = '';
    error = '';
    busy = false;
  });

  const lifted = $derived(covering.length > 0 || !!listed); // its own Ban
  const banned = $derived(covering.length > 0 || ['community', 'list'].includes(listed));

  function trust() {
    const target = address;
    address = '';
    ontrust(target);
  }

  async function lift(target) {
    const asked = address;
    busy = true;
    error = '';
    let still;
    let list = '';
    let failed = '';
    try {
      const done = await post('/api/crowdsec/bans/lift', { address: target });
      still = done.still_covered_by;
      list = done.still_banned_by;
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
    // Lifting a range says nothing about the lists.
    if (target === asked) listed = list;
    if (lifted) return;
    if (failed) toast(failed, 'error');
    address = '';
  }
</script>

<Modal bind:open title={banned ? `${address} is still banned` : lifted ? 'Ban lifted' : 'Lift a Ban'} onclose={() => (address = '')}>
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  {#if lifted}
    <div class="stack" role="alert">
      {#if covering.length}
        <p>
          <strong class="mono">{address}</strong> has no Ban of its own any more, but it is in
          {covering.length > 1 ? 'banned ranges' : 'a banned range'}: <strong class="mono">{covering.join(', ')}</strong>.
        </p>
        <p class="small muted">Lifting a range lets every address in it back in, not only this one.</p>
      {/if}
      {#if listed === 'unknown'}
        <p>
          <strong class="mono">{address}</strong> has no Ban of its own any more, but whether the Community list or another list CrowdSec
          downloads still bans it could not be checked. Search for it in the Bans tab in a moment.
        </p>
      {:else if listed}
        <p>
          {listed === 'community' ? 'The Community list' : 'Another list CrowdSec downloads'} bans <strong class="mono">{address}</strong>{covering.length ? ' too' : ', though this server no longer does'}.
          That cannot be lifted here: to let it in, make it a Trusted address.
        </p>
      {/if}
    </div>
  {:else}
    <p>
      Lift every Ban of <strong class="mono">{address}</strong>?
      {address.includes('/') ? 'Every address in this range' : 'This address'} can reach your server again, unless another Ban covers it.
    </p>
    <p class="small muted">It can take 15 seconds. The Detections are kept.</p>
  {/if}
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>{banned ? 'Leave it banned' : lifted ? 'Close' : 'Cancel'}</button>
    {#each covering as range (range)}
      <button class="danger range" type="button" disabled={busy} onclick={() => lift(range)}>Lift {range}</button>
    {/each}
    {#if !lifted}
      <button class="primary" type="button" disabled={busy} onclick={() => lift(address)}>{busy ? 'Lifting…' : 'Lift the Ban'}</button>
    {:else if listed && listed !== 'unknown'}
      <button class="primary" type="button" disabled={busy} onclick={trust}>Trust this address</button>
    {/if}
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
