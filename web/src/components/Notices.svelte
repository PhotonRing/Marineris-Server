<script>
  // What the overview tells: the Alerts, the critical first, then, more quietly,
  // the Suggestions. overview is a part of the page (lib/part.svelte.js), read again
  // once a notice is closed or hidden. That nothing is wrong is said on its answer only.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import Lightbulb from '@lucide/svelte/icons/lightbulb';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { link } from '../lib/router.js';
  import { app } from '../lib/state.svelte.js';
  import AlertList from './AlertList.svelte';
  import NewVersionNotice from './NewVersionNotice.svelte';
  import OldComposeNotice from './OldComposeNotice.svelte';
  import Part from './Part.svelte';

  let { overview } = $props();
  const suggestions = $derived(overview.data?.suggestions ?? []);

  // The banner above tells of the Suspended Overrides.
  const suspended = $derived(!!app.session?.suspended_overrides?.length);

  const key = (n) => `${n.code} ${n.message}`;
</script>

{#snippet said(n)}
  {n.message}
  {#if n.link}<a href={n.link} use:link class="row tight inline">open<ArrowRight size={14} aria-hidden="true" /></a>{/if}
{/snippet}

<section aria-labelledby="alerts-title">
  <h2 id="alerts-title">Alerts</h2>
  <Part part={overview} what="The Alerts">
    {#snippet children(data)}
      <AlertList alerts={data.alerts} nothing={suspended ? 'Nothing else is wrong' : 'Nothing is wrong'} onclosed={overview.load} />
    {/snippet}
  </Part>
</section>

{#if suggestions.length}
  <section class="suggestions" aria-labelledby="suggestions-title">
    <h2 id="suggestions-title"><Lightbulb size={16} aria-hidden="true" />Suggestions</h2>
    <ul>
      {#each suggestions as n (key(n))}
        <li class="body">
          {#if n.code === 'new_version'}
            <NewVersionNotice news={n.new_version} onhidden={overview.load} />
          {:else if isOldCompose(n.code)}
            <OldComposeNotice bare>{@render said(n)}</OldComposeNotice>
          {:else}
            {@render said(n)}
          {/if}
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  h2 {
    margin: 0 0 0.7rem;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .body {
    overflow-wrap: anywhere;
  }
  .suggestions h2 {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    margin-bottom: 0;
    font-size: 1rem;
    color: var(--muted);
  }
  .suggestions li {
    padding: 0.7rem 0;
    border-bottom: 1px solid var(--border);
    font-size: 0.92rem;
  }
</style>
