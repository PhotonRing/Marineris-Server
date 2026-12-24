<script>
  // What the overview tells: the Alerts, the critical first, then, more quietly,
  // the Suggestions. onchanged reads it again, once a notice is closed or hidden.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import Lightbulb from '@lucide/svelte/icons/lightbulb';
  import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { link } from '../lib/router.js';
  import { app } from '../lib/state.svelte.js';
  import AutomaticFailure from './AutomaticFailure.svelte';
  import NewVersionNotice from './NewVersionNotice.svelte';
  import OldComposeNotice from './OldComposeNotice.svelte';

  let { alerts, suggestions, onchanged } = $props();

  // The banner above tells of the Suspended Overrides.
  const suspended = $derived(!!app.session?.suspended_overrides?.length);

  const levels = {
    critical: { name: 'Critical', tone: 'error', icon: OctagonAlert },
    warning: { name: 'Warning', tone: 'warning', icon: TriangleAlert },
  };
  const key = (n) => `${n.code} ${n.stack} ${n.message}`;
</script>

{#snippet said(n)}
  {n.message}
  {#if n.link}<a href={n.link} use:link class="row tight inline">open<ArrowRight size={14} aria-hidden="true" /></a>{/if}
{/snippet}

<section aria-labelledby="alerts-title">
  <h2 id="alerts-title">Alerts</h2>
  {#if alerts.length}
    <ul class="stack">
      {#each alerts as n (key(n))}
        {@const level = levels[n.level]}
        <li class="alert {level.tone}">
          <span class="level {level.tone}"><level.icon size={18} aria-hidden="true" />{level.name}</span>
          <div class="body">
            {#if n.code === 'automatic_update_failed'}
              <AutomaticFailure stack={n.stack} update={n.update} onclosed={onchanged} linked bare />
            {:else}
              {@render said(n)}
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="alert ok fine"><CircleCheck size={18} aria-hidden="true" />{suspended ? 'Nothing else is wrong' : 'Nothing is wrong'}</p>
  {/if}
</section>

{#if suggestions.length}
  <section class="suggestions" aria-labelledby="suggestions-title">
    <h2 id="suggestions-title"><Lightbulb size={16} aria-hidden="true" />Suggestions</h2>
    <ul>
      {#each suggestions as n (key(n))}
        <li class="body">
          {#if n.code === 'new_version'}
            <NewVersionNotice news={n.new_version} onhidden={onchanged} />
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
  .stack > li {
    display: flex;
    gap: 0.3rem 1rem;
    white-space: normal;
  }
  .level {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    flex: 0 0 5.6rem;
    align-self: flex-start;
    font-weight: 600;
  }
  .level.error {
    color: var(--error);
  }
  .level.warning {
    color: var(--warn);
  }
  .body {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .fine {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin: 0;
  }
  .fine :global(svg) {
    color: var(--ok);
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
  @media (max-width: 600px) {
    .stack > li {
      flex-direction: column;
    }
    .level {
      flex-basis: auto;
    }
  }
</style>
