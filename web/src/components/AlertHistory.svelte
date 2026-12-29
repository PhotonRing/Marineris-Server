<script>
  // The History tab: the Alerts closed in the last 90 days, one page at a time.
  import BellOff from '@lucide/svelte/icons/bell-off';
  import { whyClosed } from '../lib/alerthistory.js';
  import { get, describe } from '../lib/api.js';
  import { fromNow } from '../lib/fromnow.js';
  import { link } from '../lib/router.js';

  let list = $state.raw(null);
  let error = $state('');
  let asked = 0;

  async function show(page) {
    const mine = ++asked;
    try {
      const answer = await get(`/api/alerts/history?page=${page}`);
      if (mine !== asked) return; // another page meanwhile
      list = answer;
      error = '';
    } catch (err) {
      if (mine === asked) error = describe(err);
    }
  }
  show(1);
</script>

{#snippet moment(at)}<time datetime={at}>{fromNow(at)} <span class="small muted">{new Date(at).toLocaleString()}</span></time>{/snippet}

<section class="card" aria-label="Alert history">
  <p class="small muted">An Alert stays here for 90 days after it closed.</p>
  {#if error}
    <div class="alert error" role="alert">The history cannot be read: {error}</div>
    <button class="mt" type="button" onclick={() => show(list?.page ?? 1)}>Try again</button>
  {:else if !list}
    <p class="muted">Loading…</p>
  {:else if !list.total}
    <p>No Alert has closed in the last 90 days.</p>
  {:else}
    <div class="table-wrap">
      <table class="stacked">
        <thead><tr><th>Alert</th><th>Level</th><th>Opened</th><th>Closed</th><th>Why it closed</th></tr></thead>
        <tbody>
          {#each list.alerts as a (a.id)}
            <tr>
              <td class="what">
                <strong>{a.title}</strong>
                <div>{#if a.link}<a href={a.link} use:link>{a.subject}</a>{:else}{a.subject}{/if}</div>
              </td>
              <td><span class="badge {a.level === 'critical' ? 'error' : 'warn'}">{a.level === 'critical' ? 'Critical' : 'Warning'}</span></td>
              <td data-label="Opened">{@render moment(a.opened_at)}</td>
              <td data-label="Closed">{@render moment(a.closed_at)}</td>
              <td>
                {whyClosed(a)}
                {#if a.muted_by}<div class="small muted"><BellOff size={13} aria-hidden="true" /> Muted by {a.muted_by}</div>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <div class="spread mt">
      <span class="small muted" role="status">{list.total} Alert{list.total === 1 ? '' : 's'}{list.pages > 1 ? `, page ${list.page} of ${list.pages}` : ''}</span>
      {#if list.pages > 1}
        <div class="row">
          <button class="small" type="button" disabled={list.page <= 1} onclick={() => show(list.page - 1)}>Newer</button>
          <button class="small" type="button" disabled={list.page >= list.pages} onclick={() => show(list.page + 1)}>Older</button>
        </div>
      {/if}
    </div>
  {/if}
</section>

<style>
  section > p:first-child {
    margin-top: 0;
  }
  .what {
    overflow-wrap: anywhere;
  }
  td :global(svg) {
    vertical-align: -2px;
  }
</style>
