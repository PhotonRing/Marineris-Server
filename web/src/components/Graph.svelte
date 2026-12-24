<script>
  // The line of one series over time, from zero to max, with a break wherever
  // nothing was measured.
  //   series  what the API gives: { start, step, values }
  //   max     the top of the axis
  //   format  writes a value
  import { currentValue, linePath, timeOf } from '../lib/graph.js';

  let { title, series, max, format } = $props();

  // The drawing is stretched to the width of the page: only its lines are in it.
  const WIDTH = 720;
  const HEIGHT = 160;

  const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });
  const time = (index) => clock.format(timeOf(series, index));

  let current = $derived(currentValue(series));
  let now = $derived(current === null ? 'Not measured' : format(current));
  let end = $derived(series.values.length - 1);
</script>

<figure class="card graph">
  <figcaption class="spread">
    <span class="graph-title">{title}</span>
    <span class="graph-now">{now}</span>
  </figcaption>
  <div class="graph-axis muted small">{format(max)}</div>
  <svg viewBox="0 0 {WIDTH} {HEIGHT}" preserveAspectRatio="none" role="img" aria-label="{title} from {time(0)} to {time(end)}. Now: {now}.">
    {#each [0, HEIGHT / 2, HEIGHT] as y (y)}
      <line class="graph-grid" x1="0" x2={WIDTH} y1={y} y2={y} />
    {/each}
    <path class="graph-line" d={linePath(series.values, max, WIDTH, HEIGHT)} />
  </svg>
  <div class="graph-axis spread muted small"><span>{time(0)}</span><span>{time(end)}</span></div>
</figure>
