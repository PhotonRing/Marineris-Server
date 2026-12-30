<script>
  // A log, live: what the API sends at a path (…/logs/live), as it comes. name says
  // whose log it is.
  import { describe, stream } from '../lib/api.js';
  import { followLog } from '../lib/followlog.js';
  import { clock, markerText, newView, received, skippedText, stateOf } from '../lib/livelog.js';

  let { path, name } = $props();

  // The page that gives the path may work it out again and find the same one.
  const from = $derived(path);
  let view = $state.raw(newView());
  let link = $state('on');
  let error = $state('');
  let word = $derived(stateOf(view, link));
  // Read out, unlike the lines.
  let hole = $derived(view.rows.findLast((row) => row.kind === 'skipped'));

  $effect(() => {
    const at = from;
    view = newView();
    link = 'on';
    error = '';
    return followLog((position, signal) => stream(at, { headers: position ? { 'Last-Event-ID': position } : {}, signal }), {
      onevent: (event) => (view = received(view, event)),
      onlink: (now, err) => {
        link = now;
        error = err ? describe(err) : '';
      },
    });
  });

  // The newest lines stay in sight, unless someone scrolled up to read.
  let log = $state();
  let atBottom = true;
  $effect(() => {
    if (view.rows.length && log && atBottom) log.scrollTop = log.scrollHeight;
  });
  const scrolled = () => (atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 8);

  const BADGE = { Live: 'ok', Reconnecting: 'warn' };
</script>

<div role="status">{#if word}<span class="badge {BADGE[word] ?? ''}">{word}</span>{/if}</div>
<div class="visually-hidden" role="status">{#key hole?.key}{#if hole}<span>{skippedText(hole)}</span>{/if}{/key}</div>
{#if error}<div class="alert error" role="alert">{error}</div>{/if}
{#if link !== 'over' || view.rows.length}
  <!-- What a container writes is hostile: only ever shown as text, never {@html}. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (the keyboard scrolls it) -->
  <div class="live-log mono" role="region" aria-label={`Log of ${name}`} tabindex="0" bind:this={log} onscroll={scrolled}>
    {#each view.rows as row (row.key)}
      {#if row.kind === 'line'}
        <div class="line"><time datetime={row.at}>{clock(row.at)}</time> {row.text}{#if row.cut}<span class="muted"> … (long line, cut here)</span>{/if}</div>
      {:else}
        <div class="mark">{row.kind === 'marker' ? markerText(row) : skippedText(row)}{#if row.at}{' '}<time datetime={row.at}>{new Date(row.at).toLocaleString()}</time>{/if}</div>
      {/if}
    {:else}
      {#if view.begun}<div class="mark">Nothing written yet: this log is empty.</div>{/if}
    {/each}
  </div>
{/if}

<style>
  .live-log {
    height: min(60vh, 40rem);
    overflow: auto;
    padding: 0.6rem 0.8rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    font-size: 0.85rem;
  }
  .line {
    /* The next lines of a long one begin a little further. */
    padding-left: 1.5rem;
    text-indent: -1.5rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  time {
    color: var(--muted);
  }
  .mark {
    margin: 0.4rem 0;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
</style>
