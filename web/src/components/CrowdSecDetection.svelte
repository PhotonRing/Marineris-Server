<script>
  // An opened Detection: the requests that led to it, and what can be done
  // about its address. Whoever sent a request chose what it says: the server
  // has made it safe to show, and it is shown as text only, never as a link.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import BanDialog from './BanDialog.svelte';
  import LiftBanDialog from './LiftBanDialog.svelte';
  import TrustAddressDialog from './TrustAddressDialog.svelte';

  let { id } = $props();

  let detection = $state(null);
  let error = $state('');
  // Whether its address is banned now: 'server', 'elsewhere', 'other' (refused
  // without a Ban) or 'no'; '' when not known, and then every action is offered.
  let banned = $state('');
  let checked = $state(false);
  let unknown = $state('');
  let trusted = $state(false);
  let banning = $state(false);
  let lifting = $state('');
  let trusting = $state(null);
  let asked = 0;

  async function checkBan() {
    const mine = ++asked;
    let found = '';
    let why = '';
    try {
      const { bans } = await get(`/api/crowdsec/bans/search?address=${encodeURIComponent(detection.address)}`);
      const by = (...names) => bans.some((b) => names.includes(b.by));
      found = by('server') ? 'server' : by('community', 'list') ? 'elsewhere' : bans.length ? 'other' : 'no';
    } catch (err) {
      // The search knows addresses only, not ranges.
      if (err.code !== 'invalid') why = describe(err);
    }
    if (mine !== asked) return;
    banned = found;
    unknown = why;
    checked = true;
  }

  async function load() {
    error = '';
    try {
      detection = await get(`/api/crowdsec/detections/${id}`);
    } catch (err) {
      error = describe(err);
      return;
    }
    checkBan();
  }
  onMount(load);

  const kept = $derived(detection?.requests_kept ?? []);
  const states = { server: 'Banned now by this server.', elsewhere: 'Banned now by the Community list or another list CrowdSec downloads.', other: 'Not banned, but CrowdSec refuses it now in another way, such as a captcha.', no: 'Not banned now.' };
</script>

{#if error}
  <div class="alert error" role="alert">The Detection cannot be opened: {error}</div>
{:else if !detection}
  <p class="muted" role="status">Loading…</p>
{:else}
  <section aria-label="Detection of {detection.address}">
    <div class="spread actions">
      <div role="status">
        <strong class="mono outside">{detection.address}</strong>
        <div class="small muted">
          {#if trusted}Saved as a Trusted address: CrowdSec applies it in a few seconds.{:else if unknown}Whether it is banned now is not known: {unknown}{:else}{states[banned] ?? ''}{/if}
        </div>
      </div>
      {#if checked}
        <div class="row">
          {#if banned !== 'server'}<button class="small" type="button" onclick={() => (banning = true)}>Ban this address</button>{/if}
          {#if banned === 'server' || !banned}<button class="small" type="button" onclick={() => (lifting = detection.address)}>Lift its Ban</button>{/if}
          {#if !trusted}<button class="small" type="button" onclick={() => (trusting = { address: detection.address })}>Trust this address</button>{/if}
        </div>
      {/if}
    </div>

    {#if kept.length}
      <p class="small muted">
        {#if kept.length < detection.requests}CrowdSec kept {kept.length} of its {detection.requests} requests:{:else}Its requests:{/if}
      </p>
      <ol class="requests">
        {#each kept as r, i (i)}
          <li>
            <div class="small muted">
              {r.at ? new Date(r.at).toLocaleString() : 'Time not known'}{#if r.status}, answered <span class="outside">{r.status}</span>{/if}
            </div>
            <div class="mono"><span class="outside">{r.method}</span> <span class="outside">{r.host}</span><span class="outside">{r.path}</span></div>
            <div class="small muted">User agent: {#if r.user_agent}<span class="outside">{r.user_agent}</span>{:else}none{/if}</div>
          </li>
        {/each}
      </ol>
    {:else}
      <p class="muted">CrowdSec kept none of its requests.</p>
    {/if}
  </section>

  <BanDialog bind:open={banning} address={detection.address} onbanned={checkBan} />
  <LiftBanDialog bind:address={lifting} onlifted={checkBan} ontrust={(address) => (trusting = { address })} />
  <TrustAddressDialog bind:asked={trusting} onsaved={() => { trusted = true; checkBan(); }} />
{/if}

<style>
  .actions {
    align-items: flex-start;
    flex-wrap: wrap;
    gap: 0.6rem 1rem;
  }
  .requests {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .requests li {
    border-top: 1px solid var(--border);
    padding: 0.45rem 0;
    overflow-wrap: anywhere;
  }
</style>
