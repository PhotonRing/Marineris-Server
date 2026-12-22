<script>
  // Changes the note and the end of a Trusted address: set `trusted` to one of
  // the list to open it. A later end, or none, asks for a step-up, as adding
  // does. onsaved: called after every attempt.
  import { put, describe } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { dayOf, endFor, isLater } from '../lib/trustedend.js';
  import Modal from './Modal.svelte';
  import TrustedAddressFields from './TrustedAddressFields.svelte';

  let { trusted = $bindable(null), onsaved = () => {} } = $props();

  let open = $state(false);
  let note = $state('');
  let day = $state('');
  let busy = $state(false);
  const failure = formError();
  const end = $derived(trusted && endFor(day, trusted.ends_at));

  $effect(() => {
    open = !!trusted;
    note = trusted?.note ?? '';
    day = dayOf(trusted?.ends_at);
    busy = false;
    failure.clear();
  });

  async function save(e) {
    e.preventDefault();
    const form = trusted;
    busy = true;
    failure.clear();
    try {
      const path = `/api/crowdsec/trusted-addresses/${form.id}${isLater(form.ends_at, end) ? '/extend' : ''}`;
      await put(path, { note, ends_at: end });
      toast(`${form.address} is saved.`);
      if (trusted === form) trusted = null;
    } catch (err) {
      if (trusted === form) failure.set(err);
      else toast(describe(err), 'error'); // closed meanwhile
    } finally {
      if (trusted === form) busy = false;
    }
    onsaved();
  }
</script>

<Modal bind:open title="Change a Trusted address" onclose={() => (trusted = null)}>
  {#if failure.general}<div class="alert error" role="alert">{failure.general}</div>{/if}
  <p><strong class="mono address">{trusted?.address}</strong></p>
  <p class="small muted">The address cannot change: to trust another one, add it and remove this one.</p>
  <form id="change-trusted-form" onsubmit={save}>
    <TrustedAddressFields bind:note bind:day {failure} />
  </form>
  {#if trusted && isLater(trusted.ends_at, end)}
    <p class="small muted" role="status">{end ? 'A later end' : 'Removing the end'} asks you to confirm your identity.</p>
  {/if}
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="change-trusted-form" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Modal>

<style>
  .address {
    overflow-wrap: anywhere;
  }
</style>
