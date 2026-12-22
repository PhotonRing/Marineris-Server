<script>
  // Adds a Trusted address, from wherever an address is shown: set `asked` to
  // { address, note } to open the form filled in ({} for an empty one); it is
  // null again once closed. onsaved: called once the address is saved.
  import { get, post, describe } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { dayIn, endFor } from '../lib/trustedend.js';
  import Modal from './Modal.svelte';
  import TrustedAddressFields from './TrustedAddressFields.svelte';
  import TrustedEffect from './TrustedEffect.svelte';

  let { asked = $bindable(null), onsaved = () => {} } = $props();

  const DAYS = 30; // proposed for the current address

  let open = $state(false);
  let address = $state('');
  let note = $state('');
  let day = $state('');
  let busy = $state(false);
  let current = $state(null); // { address, proposed }
  let currentError = $state('');
  let effect = $state({ state: '' });
  const failure = formError();
  const typed = $derived(address.trim());
  const usesCurrent = $derived(!!current?.proposed && typed === current.proposed);

  $effect(() => {
    open = !!asked;
    address = asked?.address ?? '';
    note = asked?.note ?? '';
    day = '';
    busy = false;
    failure.clear();
    if (asked) readCurrent();
  });

  async function readCurrent() {
    current = null;
    currentError = '';
    try {
      current = await get('/api/crowdsec/trusted-addresses/current');
    } catch (err) {
      currentError = describe(err);
    }
  }

  // The server says what trusting it would lift, soon after the last key.
  $effect(() => {
    const target = typed;
    failure.clear();
    if (!open || !target) {
      effect = { state: '' };
      return;
    }
    effect = { state: 'checking' };
    let stale = false;
    const timer = setTimeout(async () => {
      let found;
      try {
        found = { state: 'known', ...(await get(`/api/crowdsec/trusted-addresses/effect?address=${encodeURIComponent(target)}`)) };
      } catch (err) {
        if (stale) return;
        // It cannot be trusted, and the form says why.
        if (err.status === 400 || err.status === 409) {
          effect = { state: 'refused' };
          refuse(err);
          return;
        }
        found = { state: 'unknown', why: describe(err) };
      }
      if (!stale) effect = found;
    }, 400);
    return () => {
      stale = true;
      clearTimeout(timer);
    };
  });

  // already_trusted is about the address, though the API names no field.
  function refuse(err) {
    if (err.code === 'already_trusted') err.details = { field: 'address' };
    failure.set(err);
  }

  function useCurrent() {
    address = current.proposed;
    day = dayIn(DAYS);
  }

  async function save(e) {
    e.preventDefault();
    const form = asked;
    busy = true;
    failure.clear();
    try {
      const saved = await post('/api/crowdsec/trusted-addresses', { address: typed, note, ends_at: endFor(day) });
      toast(`${saved.address} is saved. Once CrowdSec has applied it, Caddy can need 15 more seconds to let it in.`);
      onsaved(saved);
      if (asked === form) asked = null;
    } catch (err) {
      if (asked === form) refuse(err);
      else toast(describe(err), 'error');
    } finally {
      if (asked === form) busy = false;
    }
  }
</script>

<Modal bind:open title="Trust an address" onclose={() => (asked = null)}>
  {#if failure.general}<div class="alert error" role="alert">{failure.general}</div>{/if}
  <p class="small muted">
    CrowdSec never bans a Trusted address. The rate limit, the sign-in and the Login ban still apply to it, and it leaves no
    Detections.
  </p>
  <form id="trust-form" onsubmit={save}>
    <div class="field">
      <label for="trusted-address">Address or range</label>
      <input id="trusted-address" class="mono" bind:value={address} required maxlength="64" autocomplete="off" spellcheck="false" autocapitalize="off" placeholder="192.0.2.7 or 192.0.2.0/24" aria-invalid={!!failure.of('address')} aria-describedby="trusted-address-error" />
      <div id="trusted-address-error" class="field-error" role="alert">{failure.of('address')}</div>
      <button class="small use" type="button" disabled={!current?.proposed} aria-describedby="trusted-current" onclick={useCurrent}>Use my current address</button>
      <div id="trusted-current" class="help">
        {#if currentError}
          Your current address cannot be read: {currentError}
        {:else if current && !current.proposed}
          Marineris sees you at {current.address}, a private address: you reach it from your own network, so it cannot tell your
          address on the internet.
        {:else if usesCurrent}
          {#if current.proposed.includes('/')}You are at {current.address}. Devices change address within their /64, so all of it is proposed.{/if}
          {DAYS} days are proposed: your provider may give this address to someone else later.
        {/if}
      </div>
    </div>
    <TrustedAddressFields bind:note bind:day {failure} />
  </form>
  <TrustedEffect {...effect} />
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="submit" form="trust-form" disabled={busy || !['known', 'unknown'].includes(effect.state)}>{busy ? 'Saving…' : 'Trust this address'}</button>
  {/snippet}
</Modal>

<style>
  .use {
    margin-top: 0.4rem;
  }
</style>
