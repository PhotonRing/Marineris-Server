<script>
  // Alerts, in the order given: the level, what is wrong, since when, and the
  // page where one can act. onclosed: one was closed by hand here.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { fromNow } from '../lib/fromnow.js';
  import { link, path } from '../lib/router.js';
  import AutomaticFailure from './AutomaticFailure.svelte';

  // nothing is said when there is none.
  let { alerts, nothing, onclosed } = $props();

  const levels = {
    critical: { name: 'Critical', tone: 'error', icon: OctagonAlert },
    warning: { name: 'Warning', tone: 'warning', icon: TriangleAlert },
  };
  const key = (a) => a.id ?? `${a.code} ${a.stack} ${a.message}`;
</script>

{#if alerts.length}
  <ul class="stack">
    {#each alerts as a (key(a))}
      {@const level = levels[a.level]}
      <li class="alert {level.tone}">
        <span class="level {level.tone}"><level.icon size={18} aria-hidden="true" />{level.name}</span>
        <div class="body">
          {#if a.code === 'automatic_update_failed'}
            <AutomaticFailure stack={a.stack} update={a.update} {onclosed} linked bare />
          {:else}
            {a.message}
            {#if a.link && a.link !== $path}<a href={a.link} use:link class="row tight inline">open<ArrowRight size={14} aria-hidden="true" /></a>{/if}
            {#if a.opened_at}<div class="muted small">Opened <time datetime={a.opened_at} title={new Date(a.opened_at).toLocaleString()}>{fromNow(a.opened_at)}</time></div>{/if}
          {/if}
        </div>
      </li>
    {/each}
  </ul>
{:else}
  <p class="alert ok fine"><CircleCheck size={18} aria-hidden="true" />{nothing}</p>
{/if}

<style>
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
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
  @media (max-width: 600px) {
    li {
      flex-direction: column;
    }
    .level {
      flex-basis: auto;
    }
  }
</style>
