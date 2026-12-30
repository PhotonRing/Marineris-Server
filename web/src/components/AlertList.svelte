<script>
  // Alerts, in the order given: the level, what is wrong, since when, and the
  // page where one can act. onchanged: one was muted, unmuted or closed by hand here.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import BellOff from '@lucide/svelte/icons/bell-off';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { whoseLogs } from '../lib/alertlogs.js';
  import { fromNow } from '../lib/fromnow.js';
  import { link, path } from '../lib/router.js';
  import AutomaticFailure from './AutomaticFailure.svelte';
  import MuteButton from './MuteButton.svelte';

  // nothing is said when there is none.
  let { alerts, nothing, onchanged } = $props();

  const levels = {
    critical: { name: 'Critical', tone: 'error', icon: OctagonAlert },
    warning: { name: 'Warning', tone: 'warning', icon: TriangleAlert },
  };
</script>

{#snippet mute(a)}<MuteButton alert={a} about={a.message} {onchanged} />{/snippet}

{#if alerts.length}
  <ul class="stack">
    {#each alerts as a (a.id)}
      {@const level = levels[a.level]}
      <li class={['alert', a.muted_by ? 'muted-alert' : level.tone]}>
        <span class="level {level.tone}"><level.icon size={18} aria-hidden="true" />{level.name}</span>
        <div class="body">
          {#if a.muted_by}<div class="small by"><BellOff size={14} aria-hidden="true" /> Muted by {a.muted_by} <time class="muted" datetime={a.muted_at} title={new Date(a.muted_at).toLocaleString()}>{fromNow(a.muted_at)}</time></div>{/if}
          {#if a.code === 'automatic_update_failed'}
            <AutomaticFailure stack={a.stack} update={a.update} alert={a.id} onclosed={onchanged} linked bare>{@render mute(a)}</AutomaticFailure>
          {:else}
            {a.message}
            <span class="links">
              {#if a.link && a.link !== $path}<a href={a.link} use:link class="row tight inline">open<ArrowRight size={14} aria-hidden="true" /></a>{/if}
              {#if a.logs}<a href={a.logs} use:link class="row tight inline">Logs<span class="visually-hidden">of {whoseLogs(a.logs)}</span><ArrowRight size={14} aria-hidden="true" /></a>{/if}
            </span>
            {#if a.opened_at}<div class="muted small">Opened <time datetime={a.opened_at} title={new Date(a.opened_at).toLocaleString()}>{fromNow(a.opened_at)}</time></div>{/if}
            <div class="row">{@render mute(a)}</div>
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
  .muted-alert {
    border-style: dashed;
  }
  .by {
    margin-bottom: 0.2rem;
  }
  .by :global(svg) {
    vertical-align: -2px;
  }
  .row {
    margin-top: 0.5rem;
  }
  /* Side by side, also where they do not fit after the message. */
  .links {
    display: inline-flex;
    gap: 0.9rem;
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
