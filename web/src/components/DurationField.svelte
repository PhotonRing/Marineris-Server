<script>
  // A duration entered as a number and a unit (lib/duration.js).
  import { units } from '../lib/duration.js';

  let { id, label, help, error = '', value = $bindable() } = $props();
</script>

<div class="field">
  <label for={id}>{label}</label>
  <div class="row nowrap">
    <input {id} type="number" min="0" step="any" bind:value={value.value} aria-describedby="{id}-help" aria-invalid={!!error} />
    <select aria-label="{label}: unit" bind:value={value.unit}>
      {#each units as u (u.size)}<option value={u.size}>{u.many}</option>{/each}
    </select>
  </div>
  <div class="help" id="{id}-help">{help}</div>
  {#if error}<div class="field-error" role="alert">{error}</div>{/if}
</div>
