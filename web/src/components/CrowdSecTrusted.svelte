<script>
  // The Trusted addresses tab: those of Marineris, and those kept outside it.
  import { onMount } from 'svelte';
  import { get, del, describe } from '../lib/api.js';
  import { fromNow } from '../lib/fromnow.js';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { toast } from '../lib/state.svelte.js';
  import ChangeTrustedDialog from './ChangeTrustedDialog.svelte';
  import Modal from './Modal.svelte';
  import TrustAddressDialog from './TrustAddressDialog.svelte';

  let { status = null, recheck = () => {} } = $props();

  let list = $state(null); // { addresses, outside, problem }
  let error = $state('');
  let adding = $state(null);
  let changing = $state(null);
  let removing = $state(null);
  let confirmOpen = $state(false);
  let removeError = $state('');
  let busy = $state(false);

  // CrowdSec's container cannot be given any: adding one is refused.
  const old = $derived(isOldCompose(status?.problem) || isOldCompose(list?.problem));

  let gone = false;
  let timer;

  // While one waits, look again: CrowdSec applies it within seconds.
  async function load() {
    clearTimeout(timer);
    try {
      list = await get('/api/crowdsec/trusted-addresses');
      error = '';
    } catch (err) {
      list = null; // an old list could be wrong
      error = describe(err);
    }
    clearTimeout(timer);
    if (!gone && list && !list.problem && list.addresses.some((a) => !a.applied)) timer = setTimeout(load, 3000);
  }
  onMount(() => {
    load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  });

  function retry() {
    load();
    recheck();
  }

  function askRemove(a) {
    removing = a;
    removeError = '';
    confirmOpen = true;
  }

  async function remove() {
    busy = true;
    removeError = '';
    try {
      await del(`/api/crowdsec/trusted-addresses/${removing.id}`);
      toast(`${removing.address} is no longer trusted.`);
      confirmOpen = false;
    } catch (err) {
      removeError = describe(err);
    } finally {
      busy = false;
    }
    load();
  }
</script>

{#snippet end(when)}
  {#if when}{fromNow(when)} <span class="small muted">{new Date(when).toLocaleString()}</span>{:else}never{/if}
{/snippet}

<div class="card">
  <div class="spread">
    <h2>Never banned</h2>
    {#if !old}<button class="primary" type="button" onclick={() => (adding = {})}>Trust an address</button>{/if}
  </div>
  {#if error}
    <div class="alert error" role="alert">The Trusted addresses cannot be listed: {error}</div>
    <button class="mt" type="button" onclick={retry}>Try again</button>
  {:else}
    {#if old}
      <p class="small muted">An address can be trusted once compose.yml is updated.{list?.addresses.length ? ' Those below wait until then.' : ''}</p>
    {:else if list?.problem}
      <div class="alert warning notice" role="status">
        CrowdSec cannot be asked which addresses it has applied: all are shown as waiting. What you change here is saved, and
        applied when CrowdSec is back.
        <button class="small" type="button" onclick={retry}>Try again</button>
      </div>
    {/if}
    <div class="table-wrap">
      <table class="stacked trusted">
        <thead><tr><th>Address or range</th><th>Note</th><th>Ends</th><th>Added by</th><th>Status</th><th><span class="visually-hidden">Actions</span></th></tr></thead>
        <tbody>
          {#each list?.addresses ?? [] as a (a.id)}
            <tr>
              <td class="mono text">{a.address}{#if a.is_range}{' '}<span class="badge">range</span>{/if}</td>
              <td class="text">{a.note}</td>
              <td data-label="Ends">{@render end(a.ends_at)}</td>
              <td class="text" data-label="Added by">{a.created_by}</td>
              <td>
                {#if a.applied}<span class="badge ok">applied</span>{:else}<span class="badge warn" title="CrowdSec has not applied it yet">waiting</span>{/if}
              </td>
              <td class="actions">
                <button class="small" type="button" aria-label="Change {a.address}" onclick={() => (changing = a)}>Change</button>
                <button class="small" type="button" aria-label="Remove {a.address}" onclick={() => askRemove(a)}>Remove</button>
              </td>
            </tr>
          {:else}
            <tr><td colspan="6" class="muted">{list ? 'No address is trusted: CrowdSec may ban any of them.' : 'Loading…'}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if old}
  <p class="small muted">Addresses managed outside Marineris cannot be shown until then either.</p>
{:else if list?.problem}
  <p class="small muted">Addresses managed outside Marineris cannot be shown while CrowdSec cannot be asked.</p>
{:else if list?.outside.length}
  <div class="card">
    <h2>Managed outside Marineris</h2>
    <p class="small muted">Never banned either. They were set with CrowdSec's own commands: change them there.</p>
    <div class="table-wrap">
      <table class="stacked trusted">
        <thead><tr><th>Address or range</th><th>List</th><th>Ends</th></tr></thead>
        <tbody>
          {#each list.outside as a, i (i)}
            <tr>
              <td class="mono text">{a.address}{#if a.is_range}{' '}<span class="badge">range</span>{/if}</td>
              <td class="text" data-label="List">{a.list}</td>
              <td data-label="Ends">{@render end(a.ends_at)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}

<TrustAddressDialog bind:asked={adding} onsaved={load} />
<ChangeTrustedDialog bind:trusted={changing} onsaved={load} />
<Modal bind:open={confirmOpen} title="Remove a Trusted address">
  {#if removeError}<div class="alert error" role="alert">{removeError}</div>{/if}
  <p>Stop trusting <strong class="mono text">{removing?.address}</strong>? CrowdSec can ban it again, like any other address.</p>
  {#snippet actions()}
    <button type="button" onclick={() => (confirmOpen = false)}>Cancel</button>
    <button class="danger" type="button" disabled={busy} onclick={remove}>{busy ? 'Removing…' : 'Remove'}</button>
  {/snippet}
</Modal>

<style>
  .text {
    overflow-wrap: anywhere;
  }
  .notice {
    white-space: normal;
  }
  .actions {
    text-align: right;
  }
  @media (max-width: 600px) {
    .trusted td.actions {
      text-align: left;
    }
    .trusted td:first-child:not([colspan]) {
      padding-right: 0;
    }
  }
</style>
