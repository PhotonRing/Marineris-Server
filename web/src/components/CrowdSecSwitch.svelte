<script>
  // Turns the enforcement of Bans on and off. Turning off asks first, then for
  // a step-up; turning on is one click. onchanged: called after every attempt.
  import { post, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';

  let { enabled, onchanged = () => {} } = $props();

  let asking = $state(false);
  let error = $state('');
  let busy = $state(false);

  async function turn(on) {
    if (busy) return;
    busy = true;
    error = '';
    try {
      await post(`/api/crowdsec/${on ? 'enable' : 'disable'}`);
      asking = false;
      toast(on ? 'CrowdSec is on: Bans are enforced' : 'CrowdSec is off: Bans are not enforced');
    } catch (err) {
      error = describe(err);
    }
    await onchanged();
    busy = false;
  }

  function ask() {
    error = '';
    asking = true;
  }
</script>

<div class="card">
  <div class="spread">
    <div class="text">
      <h2>CrowdSec is {enabled ? 'on' : 'off'}</h2>
      <p class="small muted">
        {enabled ? 'A banned address is refused on every route.' : 'Detections and Bans go on being recorded, but nobody is refused.'}
      </p>
    </div>
    {#if enabled}
      <button type="button" disabled={busy} onclick={ask}>Turn off</button>
    {:else}
      <button class="primary" type="button" disabled={busy} onclick={() => turn(true)}>{busy ? 'Turning on…' : 'Turn on'}</button>
    {/if}
  </div>
  {#if error && !asking}<div class="alert error mt" role="alert">{error}</div>{/if}
</div>

<Modal bind:open={asking} title="Turn CrowdSec off">
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  <p>Every banned address will reach your routes again, those of the Community list included, until you turn CrowdSec back on.</p>
  <p class="small muted">Bans and Detections stay visible here. The rate limits, the sign-in and the Login ban still apply.</p>
  {#snippet actions()}
    <button type="button" onclick={() => (asking = false)}>Cancel</button>
    <button class="danger" type="button" disabled={busy} onclick={() => turn(false)}>{busy ? 'Turning off…' : 'Turn CrowdSec off'}</button>
  {/snippet}
</Modal>

<style>
  .text {
    flex: 1 1 14rem;
  }
  h2 {
    margin-bottom: 0.2rem;
  }
  .text p {
    margin: 0;
  }
</style>
