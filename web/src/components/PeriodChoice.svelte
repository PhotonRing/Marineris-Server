<script>
  // How far back the graphs go: one choice for all of them, on every page.
  import { choosePeriod, period } from '../lib/measurements.svelte.js';
  import { PERIODS } from '../lib/periods.js';
  import Choice from './Choice.svelte';
</script>

<Choice label="Period of the graphs" options={PERIODS} value={period.value} onchoose={choosePeriod} />
