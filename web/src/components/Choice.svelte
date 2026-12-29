<script>
  // A choice between a few short names, side by side: all are seen, one is taken.
  //   label     what is chosen, for screen readers
  //   options   [{ value, name }]
  let { label, options, value, onchoose } = $props();

  const uid = $props.id();
</script>

<div class="choice" role="radiogroup" aria-label={label}>
  {#each options as o (o.value)}
    <label>
      <input type="radio" name="{uid}-choice" value={o.value} checked={value === o.value} onchange={() => onchoose(o.value)} />
      <span>{o.name}</span>
    </label>
  {/each}
</div>

<style>
  .choice {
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
