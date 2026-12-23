<script>
  // What the check for Updates knows of a service.
  import { describeCheck, describeLeft } from '../lib/updatecheck.js';
  let { check } = $props();
  let said = $derived(describeCheck(check));
  const look = { up_to_date: 'ok', update_available: 'info', uncheckable: 'warn' };
</script>

<div class="small update-check">
  <span class="badge {look[check.state] || ''}">{said.label}</span>
  {#if describeLeft(check)}<span>{describeLeft(check)}</span>{/if}
  {#if check.tag}<span class="muted">Follows the tag <code>{check.tag}</code></span>{/if}
  {#if said.note}<span class="muted">{said.note}</span>{/if}
</div>
