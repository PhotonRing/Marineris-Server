<script>
  // One or two lines over time, from zero up, with a break wherever nothing was
  // measured. The value and the time of a point are read with the pointer, by
  // touch or with the keyboard; the series may change meanwhile.
  //   title     what is measured
  //   lines     [{ name, series }], two at most, over the same times; a series is
  //             what the API gives. The name is needed when there are two.
  //   format    writes a value; given a second one, in the unit that suits that one
  //   max       the top of the axis: a value, or a function that gives it from
  //             the highest point drawn (null without any)
  //   limit     { name, value }: written with the figures, and drawn as a line
  //             when it is not above the axis
  //   note      a sentence under the figures
  //   instead   a sentence that takes the place of the graph, or a snippet for
  //             one with a link
  import { heightOf, highestDrawn, indexAt, indexOfTime, isAveraged, keyIndex, linePath, summary, timeOf, writeAxisTime, writeFigure, writeTime } from '../lib/graph.js';
  import { short } from '../lib/figures.js';

  let { title, lines, format, max, limit = null, note = '', instead = '' } = $props();

  // The drawing is stretched to the width of the page: only its lines are in it.
  const WIDTH = 720;
  const HEIGHT = 160;

  let series = $derived(lines[0]?.series);
  let count = $derived(series?.values.length ?? 0);
  let highest = $derived(highestDrawn(lines.map((l) => l.series)));
  let top = $derived(typeof max === 'function' ? max(highest) : max);
  let averaged = $derived(!!series && isAveraged(series));
  let sentence = $derived(instead || (highest === null ? 'Nothing was measured during this time.' : ''));
  let ends = $derived(sentence ? [] : [0, count - 1].map((i) => writeAxisTime(timeOf(series, i), series.step)));
  let limitDrawn = $derived(limit && limit.value <= top);

  // What is being read: { place } from 0 to 1 under a pointer, which stays there
  // when the series moves on; or { time } chosen with the keyboard, which is
  // followed as it moves.
  let reading = $state.raw(null);
  let plot = $state();
  let index = $derived(!reading ? null : 'time' in reading ? indexOfTime(series, reading.time) : indexAt(reading.place, count));
  let shown = $derived(index ?? count - 1);
  let across = $derived((shown / Math.max(count - 1, 1)) * 100);
  let when = $derived(sentence ? '' : writeTime(timeOf(series, shown), series.step));
  let values = $derived(lines.map((l) => ({ name: l.name, value: l.series.values[shown] ?? null })));
  let spoken = $derived(`${when}: ${values.map(({ name, value }) => `${name ? `${name} ` : ''}${writeFigure(value, format, 'not measured')}`).join(', ')}`);

  function point(e) {
    const box = plot.getBoundingClientRect();
    reading = { place: (e.clientX - box.left) / box.width };
  }
  const choose = (i) => (reading = { time: timeOf(series, i).getTime() });

  function key(e) {
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    if (e.key === 'Escape') {
      reading = null;
      return;
    }
    const next = keyIndex(e.key, shown, count);
    if (next === null) return;
    e.preventDefault();
    choose(next);
  }
</script>

<!-- A finger that is lifted leaves what it was reading: a touch elsewhere ends it. -->
<svelte:window onpointerdown={(e) => reading && !plot?.contains(e.target) && (reading = null)} />

<figure class="card graph">
  <figcaption>
    <span class="graph-title">{title}</span>
    {#if !sentence}
      {#each lines as { name, series: s }, i (i)}
        <div class="graph-figures">
          {#if name}{@render lineKey(i)}<span class="graph-name">{name}</span>{/if}
          <span class="graph-now">{writeFigure(s.current, format)}</span>
          <span class="graph-others muted small">
            <span>Average {writeFigure(s.average, format)}</span>
            <span>{averaged ? 'Highest average' : 'Highest'} {writeFigure(s.highest, format)}</span>
            {#if limit && i === 0}<span>{limit.name} {format(limit.value)}</span>{/if}
          </span>
        </div>
      {/each}
    {/if}
    {#if note}<p class="muted small no-margin">{note}</p>{/if}
  </figcaption>
  {#if sentence}
    <p class="muted no-margin">{#if typeof sentence === 'function'}{@render sentence()}{:else}{sentence}{/if}</p>
  {:else}
    <div class="graph-area">
      <div class="graph-scale muted small" aria-hidden="true">
        {#each [top, top / 2, 0] as v, i (i)}<span>{short(format(v, top))}</span>{/each}
      </div>
      <div class="graph-plot" bind:this={plot}>
        <svg
          viewBox="0 0 {WIDTH} {HEIGHT}"
          preserveAspectRatio="none"
          role="img"
          aria-label="{summary(title, `from ${ends[0]} to ${ends[1]}`, lines, format, averaged)}{limit ? ` ${limit.name}: ${format(limit.value)}.` : ''}"
        >
          {#each [0, HEIGHT / 2, HEIGHT] as y (y)}
            <line class="graph-grid" x1="0" x2={WIDTH} y1={y} y2={y} />
          {/each}
          {#if limitDrawn}
            {@const y = HEIGHT * (1 - heightOf(limit.value, top))}
            <line class="graph-limit" x1="0" x2={WIDTH} y1={y} y2={y} />
          {/if}
          {#each lines as line, i (i)}
            <path class="graph-line" class:second={i === 1} d={linePath(line.series.values, top, WIDTH, HEIGHT)} />
          {/each}
        </svg>
        {#if index !== null}
          <div class="graph-cross" style:left="{across}%"></div>
          {#each values as { value }, i (i)}
            {#if value !== null}
              <div class="graph-dot" class:second={i === 1} style:left="{across}%" style:top="{100 * (1 - heightOf(value, top))}%"></div>
            {/if}
          {/each}
          <div class="graph-readout" class:before={across > 50} style:left="{across}%" aria-hidden="true">
            <span class="muted small">{when}</span>
            {#each values as { name, value }, i (i)}
              <span class="row tight">
                {#if name}{@render lineKey(i)}{/if}
                <strong>{writeFigure(value, format)}</strong>
                {#if name}<span class="muted small">{name}</span>{/if}
              </span>
            {/each}
          </div>
        {/if}
        <div
          class="graph-reader"
          role="slider"
          tabindex="0"
          aria-label="{title}, value by value"
          aria-valuemin="0"
          aria-valuemax={count - 1}
          aria-valuenow={shown}
          aria-valuetext={spoken}
          onpointerdown={point}
          onpointermove={point}
          onpointerleave={(e) => e.pointerType === 'mouse' && reading && 'place' in reading && (reading = null)}
          onfocus={(e) => e.currentTarget.matches(':focus-visible') && choose(count - 1)}
          onblur={() => (reading = null)}
          onkeydown={key}
        ></div>
      </div>
      <div class="graph-times spread muted small" aria-hidden="true"><span>{ends[0]}</span><span>{ends[1]}</span></div>
    </div>
  {/if}
</figure>

{#snippet lineKey(i)}
  <svg class="graph-key" viewBox="0 0 20 4" aria-hidden="true"><path class="graph-line" class:second={i === 1} d="M1 2L19 2" /></svg>
{/snippet}
