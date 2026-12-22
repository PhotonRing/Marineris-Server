<script>
  // Bans an address or range, from wherever one is shown: set `open`, with
  // `address` to fill it in. Every refusal is the server's. onbanned: called
  // after a Ban, and after a failure that may have left one.
  import { post, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';

  let { open = $bindable(false), address = '', onbanned = () => {} } = $props();

  const durations = [['4h', '4 hours'], ['1d', '1 day'], ['7d', '7 days'], ['30d', '30 days'], ['1y', '1 year']];
  const id = $props.id();
  const fresh = () => ({ address, duration: '4h', reason: '' });

  let form = $state(fresh());
  let error = $state({ field: '', text: '' });
  let busy = $state(false);
  let opening = 0; // an answer for a form closed since must not touch this one

  $effect(() => {
    if (!open) return;
    opening++;
    form = fresh();
    error = { field: '', text: '' };
    busy = false;
  });

  async function ban(e) {
    e.preventDefault();
    if (busy) return;
    const mine = opening;
    const shown = () => open && mine === opening;
    busy = true;
    error = { field: '', text: '' };
    try {
      const done = await post('/api/crowdsec/bans', form);
      toast(`${done.address} is banned. It can take 15 seconds.`);
      if (shown()) open = false;
      onbanned();
    } catch (err) {
      const field = err.details?.field ?? '';
      if (shown()) error = { field, text: describe(err) };
      else toast(describe(err), 'error');
      if (!field) onbanned();
    } finally {
      if (shown()) busy = false;
    }
  }
</script>

{#snippet problem(field)}
  {#if error.text && error.field === field}<div class="field-error" id="{id}-error" role="alert">{error.text}</div>{/if}
{/snippet}

<Modal bind:open title="Ban an address">
  {#if error.text && !error.field}<div class="alert error" role="alert">{error.text}</div>{/if}
  <form id="{id}-form" onsubmit={ban}>
    <div class="field">
      <label for="{id}-address">Address or range</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="{id}-address" class="mono" bind:value={form.address} required autofocus autocomplete="off" autocapitalize="off" spellcheck="false"
        aria-invalid={error.field === 'address'} aria-describedby="{id}-address-help{error.field === 'address' ? ` ${id}-error` : ''}" />
      <div class="help" id="{id}-address-help">For example 198.51.100.7, or 198.51.100.0/24 for a range: at most a /16, or a /32 for IPv6.</div>
      {@render problem('address')}
    </div>
    <div class="field">
      <label for="{id}-duration">For</label>
      <select id="{id}-duration" bind:value={form.duration} aria-invalid={error.field === 'duration'}>
        {#each durations as [value, label] (value)}<option {value}>{label}</option>{/each}
      </select>
      {@render problem('duration')}
    </div>
    <div class="field">
      <label for="{id}-reason">Reason (optional)</label>
      <input id="{id}-reason" bind:value={form.reason} maxlength="200" autocomplete="off"
        aria-invalid={error.field === 'reason'} aria-describedby="{id}-reason-help{error.field === 'reason' ? ` ${id}-error` : ''}" />
      <div class="help" id="{id}-reason-help">Shown in the list of Bans, never to the banned visitor.</div>
      {@render problem('reason')}
    </div>
  </form>
  <p class="small muted">Refused on every route, the portal and this interface included. You can lift the Ban at any time.</p>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="danger" type="submit" form="{id}-form" disabled={busy}>{busy ? 'Banning…' : 'Ban'}</button>
  {/snippet}
</Modal>

<style>
  .field-error {
    overflow-wrap: anywhere;
  }
</style>
