<script>
  // A log, live: what the API sends at a path (…/logs/live, without a query), as it
  // comes. name says whose log it is. who puts a name in front of each line, when
  // several containers write: 'service' or 'container'.
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import { flushSync } from 'svelte';
  import { describe, stream } from '../lib/api.js';
  import { earlierLines } from '../lib/earlierlines.js';
  import { followLog } from '../lib/followlog.js';
  import { earlierStep, earlierText, freshText, pause, prepend, readHigher, resume, toEnd } from '../lib/livelines.js';
  import { clock, markerText, newView, received, skippedText, speakerOf, stateOf } from '../lib/livelog.js';

  let { path, name, who = '' } = $props();

  // The page that gives the path may work it out again and find the same one.
  const from = $derived(path);
  let view = $state.raw(newView());
  let link = $state('on');
  let error = $state('');
  let word = $derived(stateOf(view, link));
  // Read out, unlike the lines.
  let hole = $state();
  let lastHole = $derived(view.rows.findLast((row) => row.kind === 'skipped'));
  // A talkative container has a hole several times a second: one is enough for a while.
  let saidAt = -Infinity;
  $effect(() => {
    const now = lastHole;
    const say = () => {
      if (now) saidAt = performance.now();
      hole = now;
    };
    const wait = saidAt + HOLES_EVERY - performance.now();
    if (!now || wait <= 0) return say();
    const timer = setTimeout(say, wait);
    return () => clearTimeout(timer);
  });

  let follower;
  $effect(() => {
    const at = from;
    view = newView();
    link = 'on';
    error = '';
    follower = followLog((position, signal) => stream(at, { headers: position ? { 'Last-Event-ID': position } : {}, signal }), {
      onevent: (event) => (view = received(view, event)),
      onlink: (now, err) => {
        link = now;
        error = err ? describe(err) : '';
      },
    });
    return follower;
  });

  // The newest lines stay in sight, unless someone scrolled up to read.
  let log = $state();
  $effect(() => {
    if (view.rows.length && log && !view.reading) log.scrollTop = log.scrollHeight;
  });
  // On the way down, close to the end is enough: a talkative container moves it.
  let was = 0;
  function scrolled() {
    const down = log.scrollTop > was;
    was = log.scrollTop;
    const atEnd = log.scrollHeight - was - log.clientHeight < (view.reading && down ? 60 : 8);
    if (atEnd === view.reading) view = atEnd ? toEnd(view, { scrolled: true }) : readHigher(view);
  }
  // The browser scrolls little by little, to where the end was when the key was
  // pressed, and lines that arrive meanwhile can stop it.
  function pressed(event) {
    if (event.target !== log || event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) return;
    if (event.key === 'End' && !view.paused) showNewest();
    else if (event.key === 'Home' && log.scrollHeight > log.clientHeight) {
      view = readHigher(view);
      log.scrollTop = 0;
    } else return;
    event.preventDefault();
  }

  function showNewest() {
    view = toEnd(view);
    log.focus(); // the button leaves
  }

  // Earlier lines go above the line being read, which does not move.
  let step = $derived(earlierStep(view));
  let loading = $state(false);
  let earlierError = $state('');
  let leaving;
  $effect(() => {
    from;
    leaving = new AbortController();
    loading = false;
    earlierError = '';
    return () => leaving.abort();
  });
  async function loadEarlier() {
    if (loading) return;
    const { signal } = leaving;
    const lines = step;
    loading = true;
    earlierError = '';
    try {
      const found = await follower.aside(() => earlierLines((until) => stream(`${from}?lines=${lines}`, { signal: until }), view, lines, { signal }));
      if (!found) return;
      flushSync();
      const line = log.querySelector('.line');
      const top = line?.getBoundingClientRect().top;
      const focused = log.contains(document.activeElement);
      flushSync(() => (view = prepend(view, found, lines)));
      if (line?.isConnected) log.scrollTop += line.getBoundingClientRect().top - top;
      if (focused && !log.contains(document.activeElement)) log.focus({ preventScroll: true });
    } catch (err) {
      if (!signal.aborted) earlierError = describe(err);
    } finally {
      if (!signal.aborted) loading = false;
    }
  }

  const HOLES_EVERY = 10_000; // ms
  const BADGE = { Live: 'ok', Reconnecting: 'warn' };
</script>

<div class="row tools">
  <div role="status">{#if word}<span class="badge {BADGE[word] ?? ''}">{word}</span>{/if}</div>
  {#if view.paused || (link !== 'over' && view.begun && word !== 'Not readable')}
    <button class="small" type="button" onclick={() => (view = view.paused ? resume(view) : pause(view))}>{view.paused ? 'Resume' : 'Pause'}</button>
  {/if}
  {#if view.fresh}
    <button class="small" type="button" onclick={showNewest}>{freshText(view.fresh)} <ArrowDown size={14} aria-hidden="true" /></button>
  {/if}
</div>
<div class="visually-hidden" role="status">{#key hole?.key}{#if hole}<span>{skippedText(hole)}</span>{/if}{/key}</div>
{#if error}<div class="alert error" role="alert">{error}</div>{/if}
{#if link !== 'over' || view.rows.length}
  <!-- What a container writes is hostile: only ever shown as text, never {@html}. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (the keyboard scrolls it) -->
  <div class="live-log mono" role="region" aria-label={`Log of ${name}`} tabindex="0" bind:this={log} onscroll={scrolled} onkeydown={pressed}>
    {#if step}
      <!-- Out of sight at the end of the log: the keyboard would jump up to it. -->
      <div class="earlier">
        <button class="small" type="button" tabindex={view.reading ? 0 : -1} aria-disabled={loading} onclick={loadEarlier}>{loading ? 'Loading earlier lines…' : 'Load earlier lines'}</button>
      </div>
    {:else if earlierText(view)}
      <div class="mark">{earlierText(view)}</div>
    {/if}
    {#if earlierError}<div class="alert error" role="alert">{earlierError}</div>{/if}
    {#each view.rows as row (row.key)}
      {#if row.kind === 'line'}
        <div class="line"><time datetime={row.at}>{clock(row.at)}</time>{#if who}{' '}<span class="speaker">{speakerOf(row, who)}</span>{/if} {row.text}{#if row.cut}<span class="muted"> … (long line, cut here)</span>{/if}</div>
      {:else}
        <div class="mark">{row.kind === 'marker' ? markerText(row) : skippedText(row)}{#if row.at}{' '}<time datetime={row.at}>{new Date(row.at).toLocaleString()}</time>{/if}</div>
      {/if}
    {:else}
      {#if view.begun}<div class="mark">Nothing written yet: this log is empty.</div>{/if}
    {/each}
  </div>
{/if}

<style>
  .tools {
    margin-bottom: 0.5rem;
    min-height: 1.9rem; /* the log does not move when a button comes */
  }
  .live-log {
    height: min(60vh, 40rem);
    overflow: auto;
    overflow-anchor: none; /* loadEarlier keeps the place, in every browser */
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
  .speaker {
    color: var(--accent);
    font-weight: 600;
  }
  .earlier {
    font-family: system-ui, sans-serif;
    margin-bottom: 0.6rem;
  }
  .mark {
    margin: 0.4rem 0;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
</style>
