<script>
  // How far back the graphs go: one choice for all of them, on every page.
  import { choosePeriod, period } from '../lib/measurements.svelte.js';
  import { PERIODS } from '../lib/periods.js';

  const uid = $props.id();
</script>

<div class="periods" role="radiogroup" aria-label="Period of the graphs">
  {#each PERIODS as p (p.value)}
    <label>
      <input type="radio" name="{uid}-period" value={p.value} checked={period.value === p.value} onchange={() => choosePeriod(p.value)} />
      <span>{p.name}</span>
    </label>
  {/each}
</div>

<style>
  .periods {
    display: inline-flex;
    border: 1px solid var(--border);
    border-radius: 8px;
    overflow: hidden;
    margin-bottom: 0.75rem;
  }
  label {
    position: relative;
    margin: 0;
    font-weight: 400;
    cursor: pointer;
  }
  /* Over its label: still there for the keyboard and for screen readers. */
  input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }
  span {
    display: block;
    padding: 0.35rem 0.7rem;
    color: var(--muted);
    white-space: nowrap;
  }
  label + label span {
    border-left: 1px solid var(--border);
  }
  input:checked + span {
    background: color-mix(in srgb, var(--accent) 16%, var(--surface-2));
    box-shadow: inset 0 -2px var(--accent);
    color: var(--text);
    font-weight: 600;
  }
  input:focus-visible + span {
    outline: 2px solid var(--accent-2);
    outline-offset: -3px;
  }
</style>
