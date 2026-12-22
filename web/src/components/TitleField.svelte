<script>
  // A text shown to every User: says why the server would refuse it while it
  // is typed, and keeps its form from being sent until then.
  import { sharedText } from '../lib/titles.js';

  // check: titleError or visibleTextError (lib/titles.js).
  let { id, label, value = $bindable(), check, maxlength, placeholder = '', help = '' } = $props();
  let input = $state(null);
  let error = $derived(check(sharedText(value)));
  let text = $derived(error && error[0].toUpperCase() + error.slice(1));

  $effect(() => input?.setCustomValidity(text));
</script>

<div class="field">
  <label for={id}>{label}</label>
  <input {id} bind:this={input} bind:value {maxlength} {placeholder} aria-describedby="{id}-help" aria-invalid={!!error} />
  <div id="{id}-help">
    {#if help}<div class="help">{help}</div>{/if}
    <div role="status">{#if text}<div class="field-error">{text}</div>{/if}</div>
  </div>
</div>
