<script>
  // The Bans tab: the search for an address, then the Bans decided on this
  // server, one line per address or range.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { fromNow } from '../lib/fromnow.js';
  import BanDialog from './BanDialog.svelte';
  import CrowdSecSearch from './CrowdSecSearch.svelte';
  import LiftBanDialog from './LiftBanDialog.svelte';

  let { status = null, recheck = () => {} } = $props();

  let bans = $state(null);
  let error = $state('');
  let banning = $state(false);
  let lifting = $state('');
  let search;

  async function load() {
    try {
      bans = await get('/api/crowdsec/bans');
      error = '';
    } catch (err) {
      bans = null; // an old list could be wrong
      error = describe(err);
    }
  }
  onMount(load);

  // After a Ban or a lift, wherever it was asked.
  function changed() {
    load();
    search.refresh();
  }

  function retry() {
    load();
    recheck();
  }

  const sources = { detection: 'after a Detection', marineris: 'by an Administrator', command_line: 'on the command line', other: 'by another tool' };
</script>

<CrowdSecSearch bind:this={search} {status} onlift={(address) => (lifting = address)} />
<div class="row end">
  <button class="primary" type="button" onclick={() => (banning = true)}>Ban an address</button>
</div>

<div class="card">
  <h2>Banned by this server</h2>
  {#if error}
    <div class="alert error" role="alert">The Bans cannot be listed: {error}</div>
    <button class="mt" type="button" onclick={retry}>Try again</button>
  {:else}
    <div class="table-wrap">
      <table class="stacked">
        <thead><tr><th>Address or range</th><th>Why</th><th>Ends</th><th><span class="visually-hidden">Actions</span></th></tr></thead>
        <tbody>
          {#each bans ?? [] as b (b.address)}
            <tr>
              <td class="mono address">{b.address}{#if b.is_range}{' '}<span class="badge">range</span>{/if}</td>
              <td>
                {#each b.reasons as r (r.source + r.reason)}
                  <div class="reason">{r.reason || 'No reason given'} <span class="small muted">{sources[r.source] ?? sources.other}</span></div>
                {/each}
              </td>
              <td data-label="Ends">{fromNow(b.until)} <span class="small muted">{new Date(b.until).toLocaleString()}</span></td>
              <td class="right"><button class="small" type="button" aria-label="Lift the Ban of {b.address}" onclick={() => (lifting = b.address)}>Lift</button></td>
            </tr>
          {:else}
            <tr><td colspan="4" class="muted">{bans ? 'No address is banned by this server.' : 'Loading…'}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<BanDialog bind:open={banning} onbanned={changed} />
<LiftBanDialog bind:address={lifting} onlifted={changed} ontrust={(address) => search.trust(address)} />

<style>
  .address,
  .reason {
    overflow-wrap: anywhere;
  }
</style>
