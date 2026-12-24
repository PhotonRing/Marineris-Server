<script>
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import { onMount } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { link } from '../lib/router.js';
  import AutomaticFailure from '../components/AutomaticFailure.svelte';
  import NewVersionNotice from '../components/NewVersionNotice.svelte';
  import OldComposeNotice from '../components/OldComposeNotice.svelte';
  import ServerGraphs from '../components/ServerGraphs.svelte';

  let data = $state(null);
  let error = $state('');

  async function load() {
    try {
      data = await get('/api/overview');
    } catch (err) {
      error = describe(err);
    }
  }
  onMount(load);
</script>

{#snippet said(a)}
  {a.message}
  {#if a.link}<a href={a.link} use:link class="row tight inline">open<ArrowRight size={14} aria-hidden="true" /></a>{/if}
{/snippet}

{#if error}
  <div class="alert error">{error}</div>
{:else if !data}
  <p class="muted">Loading…</p>
{:else}
  <div class="stack">
    <NewVersionNotice />
    {#each data.automatic_failures as f (f.stack)}
      <AutomaticFailure stack={f.stack} update={f.update} onclosed={load} linked />
    {/each}
    {#if data.alerts.length}
      <div class="stack">
        {#each data.alerts as a}
          {#if isOldCompose(a.code)}
            <OldComposeNotice>{@render said(a)}</OldComposeNotice>
          {:else}
            <div class="alert {a.level === 'error' ? 'error' : a.level === 'warning' ? 'warning' : ''}">
              {@render said(a)}
            </div>
          {/if}
        {/each}
      </div>
    {/if}
    <ServerGraphs />
    <div class="grid">
      <a class="card stat" href="/containers" use:link>
        <span class="value">{data.containers.running}<span class="muted small"> / {data.containers.total}</span></span>
        <span class="label">containers running</span>
      </a>
      <a class="card stat" href="/stacks" use:link>
        <span class="value">{data.stacks}</span>
        <span class="label">stacks</span>
      </a>
      <a class="card stat" href="/routes" use:link>
        <span class="value">{data.routes.enabled}<span class="muted small"> / {data.routes.total}</span></span>
        <span class="label">routes enabled</span>
      </a>
      <a class="card stat" href="/domains" use:link>
        <span class="value">{data.domains}</span>
        <span class="label">domains</span>
      </a>
      <a class="card stat" href="/dns" use:link>
        <span class="value">{data.dns_profiles}</span>
        <span class="label">DNS profiles</span>
      </a>
      <div class="card stat">
        <span class="value">{data.acme_staging ? 'Staging' : 'Production'}</span>
        <span class="label">Let's Encrypt CA</span>
      </div>
    </div>
    <p class="muted small">Marineris {data.version} · Docker {data.docker_ok ? 'reachable' : 'unreachable'}</p>
  </div>
{/if}
