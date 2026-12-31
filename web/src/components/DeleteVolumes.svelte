<script>
  // The box to delete a stack with its volumes, in the dialog that deletes it: it
  // tells what is lost from what stays on another machine.
  import { get } from '../lib/api.js';
  import { deletedWithStack } from '../lib/volumedeletion.js';

  let { stack, checked = $bindable(false) } = $props();
  let volumes = $state(null);
  let says = $derived(deletedWithStack(volumes));
  const uid = $props.id();

  $effect(() => {
    let current = true;
    volumes = null;
    get(`/api/stacks/${encodeURIComponent(stack)}/volumes`)
      .then((list) => current && (volumes = list))
      .catch(() => {}); // not known: the box speaks of data loss
    return () => (current = false);
  });
</script>

<div>
  <label class="check"><input type="checkbox" bind:checked aria-describedby={says.note ? `${uid}-note` : undefined} /> {says.label}</label>
  {#if says.note}<p class="small muted note" id="{uid}-note">{says.note}</p>{/if}
</div>

<style>
  .note {
    margin: 0.3rem 0 0;
    overflow-wrap: anywhere;
  }
</style>
