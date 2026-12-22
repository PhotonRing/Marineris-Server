<script>
  // The Detections tab: what CrowdSec noticed, one page at a time; opening one
  // shows its requests under it. Hosts,
  // networks and names come from outside: the server has made them safe to
  // show, and they are shown as text only, never as a link.
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { fromNow } from '../lib/fromnow.js';
  import CrowdSecDetection from './CrowdSecDetection.svelte';

  let { recheck = () => {} } = $props();

  let list = $state(null);
  let routes = $state([]);
  let error = $state('');
  let refused = $state(''); // the address typed
  let typed = $state('');
  let address = $state(''); // the filters in use
  let route = $state('');
  let opened = $state(0); // the ID of the one that is open
  let page = 1;
  let asked = 0;

  async function load() {
    const mine = ++asked;
    const query = new URLSearchParams({ page: String(page) });
    if (address) query.set('address', address);
    if (route) query.set('route', route);
    try {
      const answer = await get(`/api/crowdsec/detections?${query}`);
      if (mine !== asked) return; // another filter meanwhile
      list = answer;
      page = answer.page;
      error = refused = '';
    } catch (err) {
      if (mine !== asked) return;
      list = null;
      error = refused = '';
      if (err.details?.field === 'address') refused = describe(err);
      else error = describe(err);
    }
  }
  onMount(() => {
    load();
    // Without them, the filter by route is missing, not the list.
    get('/api/routes').then((all) => (routes = all), () => {});
  });

  function show(p) {
    opened = 0;
    page = p;
    load();
  }
  function filter(e) {
    e?.preventDefault();
    address = typed.trim();
    show(1);
  }
  function showAll() {
    typed = route = '';
    filter();
  }
  function retry() {
    load();
    recheck();
  }

  const countries = new Intl.DisplayNames(['en'], { type: 'region' });
  function country(code) {
    try {
      return countries.of(code);
    } catch {
      return code;
    }
  }
</script>

<div class="card">
  <h2>Noticed by CrowdSec</h2>
  <p class="small muted">Detections go back 7 days at most: CrowdSec keeps no older ones.</p>

  <form class="filters" onsubmit={filter}>
    <div>
      <label for="detections-address">Address or range</label>
      <div class="row nowrap">
        <input id="detections-address" bind:value={typed} autocomplete="off" spellcheck="false" placeholder="192.0.2.7" aria-invalid={!!refused} aria-describedby="detections-refused" />
        <button type="submit">Filter</button>
      </div>
    </div>
    <div>
      <label for="detections-route">Route</label>
      <select id="detections-route" bind:value={route} onchange={() => filter()}>
        <option value="">All routes</option>
        {#each routes as r (r.id)}<option value={String(r.id)}>{r.name} ({r.host}{r.path_prefix})</option>{/each}
      </select>
    </div>
  </form>
  <div id="detections-refused" class="field-error" role="alert">{refused}</div>

  {#if error}
    <div class="alert error" role="alert">The Detections cannot be listed: {error}</div>
    <button class="mt" type="button" onclick={retry}>Try again</button>
  {:else if !refused}
    <div class="table-wrap">
      <table class="stacked detections">
        <thead><tr><th>When</th><th>Address</th><th>What it did</th><th>Route</th><th>Ban</th><th><span class="visually-hidden">Actions</span></th></tr></thead>
        <tbody>
          {#each list?.detections ?? [] as d (d.id)}
            <tr>
              <td>{fromNow(d.at)} <span class="small muted">{new Date(d.at).toLocaleString()}</span></td>
              <td>
                <span class="mono outside">{d.address}</span>
                {#if d.country || d.network}
                  <div class="small muted">
                    {d.country ? country(d.country) : ''}{d.country && d.network ? ', ' : ''}<span class="outside">{d.network}</span>
                  </div>
                {/if}
              </td>
              <td><span class="outside">{d.behaviour}</span></td>
              <td>
                {#each d.targets as t (`${t.route_id ?? ''} ${t.host}`)}
                  <div class="target">
                    {#if t.route_id}{t.name} <span class="small muted outside">{t.host}</span>{:else}<span class="outside">{t.host}</span> <span class="small muted">no route</span>{/if}
                  </div>
                {:else}
                  <span class="muted">No route</span>
                {/each}
                {#if d.target_count > d.targets.length}<div class="small muted">and {d.target_count - d.targets.length} more</div>{/if}
              </td>
              <td>{#if d.ban_followed}<span class="badge warn">Ban followed</span>{:else}<span class="small muted">No Ban</span>{/if}</td>
              <td class="right">
                <button class="small" type="button" aria-expanded={opened === d.id} aria-label="{opened === d.id ? 'Close' : 'Open'} the Detection of {d.address}, {fromNow(d.at)}"
                  onclick={() => (opened = opened === d.id ? 0 : d.id)}>{opened === d.id ? 'Close' : 'Open'}</button>
              </td>
            </tr>
            {#if opened === d.id}
              <tr class="opened"><td colspan="6"><CrowdSecDetection id={d.id} /></td></tr>
            {/if}
          {:else}
            <tr>
              <td colspan="6" class="muted">
                {#if !list}Loading…{:else if address || route}No Detection of the last 7 days matches.{:else}CrowdSec noticed nothing in the last 7 days.{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if list}
      <div class="spread mt">
        <span class="small muted" role="status">
          {list.total} Detection{list.total === 1 ? '' : 's'}{list.pages > 1 ? `, page ${list.page} of ${list.pages}` : ''}
        </span>
        <div class="row">
          {#if address || route}<button class="small" type="button" onclick={showAll}>Show all</button>{/if}
          {#if list.pages > 1}
            <button class="small" type="button" disabled={list.page <= 1} onclick={() => show(list.page - 1)}>Newer</button>
            <button class="small" type="button" disabled={list.page >= list.pages} onclick={() => show(list.page + 1)}>Older</button>
          {/if}
        </div>
      </div>
    {/if}
  {/if}
</div>

<style>
  .filters {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(16rem, 100%), 1fr));
    gap: 0.6rem 1rem;
    margin-bottom: 0.6rem;
  }
  .target {
    overflow-wrap: anywhere;
  }
  /* Whatever letters it holds, it does not change the order of what is around. */
  .outside {
    unicode-bidi: isolate;
    direction: ltr;
    overflow-wrap: anywhere;
  }
</style>
