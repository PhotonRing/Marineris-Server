<script>
  // The size of a mount kept in memory (lib/memory.js).
  import { MEMORY_UNITS } from '../lib/memory.js';
  // attributes: those that tie its help and its error to the field (MountsEditor).
  let { mount = $bindable(), name, attributes, disabled = false } = $props();
</script>

<div class="row nowrap memory-size">
  <input {...attributes} bind:value={mount.amount} inputmode="numeric" autocomplete="off" required placeholder="size" aria-label={`${name} size`} {disabled} />
  <select bind:value={mount.unit} aria-label={`${name} unit of the size`} {disabled}>
    {#each Object.keys(MEMORY_UNITS) as unit (unit)}<option>{unit}</option>{/each}
  </select>
</div>
