<script>
  // "Update automatically", for a service or for a stack (lib/automatic.js).
  // choice: { checked, indeterminate, off }. onchoose saves the choice, and
  // resolves once the page shows what is stored.
  let { label, choice, disabled = false, onchoose } = $props();
  const id = $props.id();
  let saving = false;

  // It stays enabled meanwhile, or the keyboard would lose its place.
  async function change(e) {
    const box = e.currentTarget;
    saving = true;
    try {
      await onchoose(box.checked);
    } finally {
      saving = false;
      box.checked = choice.checked; // also when it was refused
    }
  }
</script>

<div class="row small automatic">
  <label class="check" title={choice.off || 'Install its updates after the daily check. If one does not start properly, the previous image comes back'}>
    <input type="checkbox" checked={choice.checked} indeterminate={!!choice.indeterminate} disabled={disabled || !!choice.off}
      aria-describedby={choice.off ? `${id}-off` : undefined} onclick={(e) => saving && e.preventDefault()} onchange={change} />
    {label}
  </label>
  {#if choice.off}<span class="muted" id="{id}-off">{choice.off}</span>{/if}
</div>

<style>
  .automatic {
    align-items: center;
  }
  .automatic input {
    margin-left: 0;
  }
</style>
