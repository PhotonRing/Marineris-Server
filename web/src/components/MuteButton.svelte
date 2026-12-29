<script>
  // Mutes an open Alert, or no longer. onchanged reads the Alerts again: the button
  // stays where it is, and keeps the focus.
  import Bell from '@lucide/svelte/icons/bell';
  import BellOff from '@lucide/svelte/icons/bell-off';
  import { post, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';

  // about tells this Alert from the others.
  let { alert, about, onchanged } = $props();
  let busy = false;
  const action = $derived(alert.muted_by ? 'Unmute' : 'Mute');

  async function change() {
    if (busy) return;
    busy = true;
    const muting = !alert.muted_by;
    try {
      await post(`/api/alerts/${encodeURIComponent(alert.id)}/${muting ? 'mute' : 'unmute'}`);
      toast(muting ? 'Muted for every Administrator, until it closes' : 'No longer muted');
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
    }
    await onchanged(); // after a refusal too: it may have closed meanwhile
  }
</script>

<button class="small" type="button" onclick={change} aria-label="{action}: {about}" title={alert.muted_by ? undefined : 'The bell no longer counts it, until it closes'}>
  {#if alert.muted_by}<Bell size={14} aria-hidden="true" />{:else}<BellOff size={14} aria-hidden="true" />{/if}{action}
</button>
