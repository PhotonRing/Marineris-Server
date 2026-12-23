<script>
  // "Is this address banned, and why?": covers the Bans of this server, the
  // ranges around the address and the Community list. onlift asks to lift the
  // Ban of an address or range; refresh() searches again after a change, and
  // trust() opens the form to trust an address.
  import { get } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { fromNow } from '../lib/fromnow.js';
  import TrustAddressDialog from './TrustAddressDialog.svelte';

  let { status = null, onlift = () => {} } = $props();

  let typed = $state('');
  let result = $state(null);
  const failure = formError();
  let failed = $state(''); // the address whose search failed
  let busy = $state(false);
  let trusting = $state(null); // what the form to trust an address is filled with
  let trusted = $state(''); // the address trusted from here
  let last = 0; // the latest search: an older answer is dropped

  async function search(address) {
    const mine = ++last;
    busy = true;
    try {
      const answer = await get(`/api/crowdsec/bans/search?address=${encodeURIComponent(address)}`);
      if (mine !== last) return;
      result = answer;
      failure.clear();
    } catch (err) {
      if (mine !== last) return;
      result = null; // an old answer could be wrong
      failed = address;
      failure.set(err);
    }
    busy = false;
  }

  function submit(event) {
    event.preventDefault();
    search(typed.trim());
  }

  export function refresh() {
    if (result) search(result.address);
  }

  export function trust(address) {
    trusting = { address };
  }

  const by = { server: 'this server', community: 'the Community list', list: 'another list CrowdSec downloads' };
  // Nothing here can be lifted: only trusting the address lets it in.
  const onlyElsewhere = $derived(!!result?.banned && result.bans.every((b) => b.by !== 'server'));
  // Refused, though no Ban holds.
  const noBan = $derived(!!result?.banned && result.bans.every((b) => b.by === 'other'));
  const count = $derived(status?.community_count);
</script>

<div class="card">
  <h2>Is this address banned?</h2>
  <form onsubmit={submit}>
    <label for="ban-search">IP address</label>
    <div class="row nowrap">
      <input id="ban-search" class="mono" bind:value={typed} placeholder="192.0.2.7" autocomplete="off" autocapitalize="off" spellcheck="false"
        aria-invalid={!!failure.of('address')} aria-describedby="ban-search-help{failure.of('address') ? ' ban-search-error' : ''}" />
      <button class="primary" type="submit" disabled={busy || !typed.trim()}>{busy ? 'Searching…' : 'Search'}</button>
    </div>
    {#if failure.of('address')}<div class="field-error" id="ban-search-error" role="alert">{failure.of('address')}</div>{/if}
  </form>

  <div aria-live="polite">
    {#if result}
      <p class="mt answer"><strong><span class="mono">{result.address}</span> is {noBan ? 'not banned, but CrowdSec refuses it' : result.banned ? 'banned' : 'not banned'}.</strong></p>
      {#each result.bans as b (b.by + b.address)}
        <div class="found">
          <div class="what">
            <div>
              {b.by === 'other' ? 'Refused in another way than a Ban, such as a captcha' : `By ${by[b.by] ?? by.list}`}{#if b.is_range}, with the range <span class="mono">{b.address}</span>{/if}
            </div>
            {#each b.reasons as r (r.source + r.reason)}
              <div class="small">Why: {r.reason || 'No reason given'}</div>
            {/each}
            <div class="small">Ends {fromNow(b.until)} <span class="muted">{new Date(b.until).toLocaleString()}</span></div>
            {#if b.by === 'other'}
              <div class="small muted">It is not a Ban and was made outside Marineris, so it cannot be lifted here.</div>
            {:else if b.by !== 'server'}
              <div class="small muted">It was not decided here, so it cannot be lifted here.</div>
            {/if}
          </div>
          {#if b.by === 'server'}
            <button class="small" type="button" aria-label="Lift the Ban of {b.address}, found by the search" onclick={() => onlift(b.address)}>Lift</button>
          {/if}
        </div>
      {/each}
      {#if onlyElsewhere && trusted === result.address}
        <p class="small">
          It is now a Trusted address: CrowdSec lets it in once it has applied that, in a few seconds. Search again to check.
        </p>
      {:else if onlyElsewhere}
        <p class="small">
          To let it in, make it a Trusted address.
          {#if !noBan}
            Lifting this Ban alone would not last: the address would be banned again when CrowdSec next receives the list.
          {/if}
        </p>
        <button type="button" onclick={() => trust(result.address)}>Trust this address</button>
      {/if}
    {/if}
  </div>
  {#if failure.general}<div class="alert error mt" role="alert">Whether {failed} is banned is not known: {failure.general}</div>{/if}

  <p class="small muted mt" id="ban-search-help">
    The search covers the Bans of this server, banned ranges and the Community list: the addresses CrowdSec's users have reported.
    {#if count}
      That list bans {count.toLocaleString('en')} {count === 1 ? 'address' : 'addresses'} now.
    {:else if count === 0}
      That list is empty now. This is normal during the first two hours of a new server: CrowdSec sends it after that.
    {:else if status?.answering}
      How many it holds could not be read.
    {/if}
  </p>
</div>

<TrustAddressDialog bind:asked={trusting} onsaved={() => { trusted = trusting?.address ?? ''; refresh(); }} />

<style>
  .answer,
  .what {
    overflow-wrap: anywhere;
  }
  .found {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 1rem;
    border-top: 1px solid var(--border);
    padding: 0.6rem 0;
  }
  .what {
    min-width: 0;
  }
  .found button {
    flex: none;
  }
</style>
