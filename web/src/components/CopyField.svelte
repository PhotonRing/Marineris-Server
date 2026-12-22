<script>
  // A value to paste elsewhere, with its copy button.
  import Copy from '@lucide/svelte/icons/copy';
  import { copy } from '../lib/copy.js';

  let { label, value, help = '' } = $props();
  const id = $props.id();
</script>

<div class="field">
  <label for={id}>{label}</label>
  <div class="row nowrap">
    <input {id} class="mono" {value} readonly aria-describedby={help ? `${id}-help` : undefined} onfocus={(e) => e.currentTarget.select()} />
    <button type="button" aria-label="Copy {label}" onclick={() => copy(value, label)}><Copy size={14} aria-hidden="true" />Copy</button>
  </div>
  {#if help}<div class="help" id="{id}-help">{help}</div>{/if}
</div>

<style>
  /* The name of a variable may be longer than a phone is wide. */
  label {
    overflow-wrap: anywhere;
  }
</style>
