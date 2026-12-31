<script>
  // Asks before a changed Network share is applied: the services that use it stop
  // for a moment. app.shareChanges is the question, set by onShareChanges (App).
  import { app } from '../lib/state.svelte.js';
  import Modal from './Modal.svelte';

  let open = $state(false);
  let asked = $state({ shares: [], services: [] });
  let several = $derived(asked.shares.length > 1);

  let confirmed = false;

  $effect(() => {
    if (!app.shareChanges) return;
    asked = app.shareChanges;
    confirmed = false;
    open = true;
  });

  // Answers once closed: the next question can come at once.
  function answer() {
    app.shareChanges = null;
    asked.resolve(confirmed);
  }

  function confirm() {
    confirmed = true;
    open = false;
  }
</script>

<Modal bind:open title="Apply the changed share{several ? 's' : ''}?" onclose={answer}>
  {#if asked.again}<div class="alert warning" role="alert">What this change does is no longer what you confirmed, and nothing was stopped. Read it again.</div>{/if}
  <p>
    Docker has to make {several ? 'these shares' : 'this share'} again: <strong class="names">{asked.shares.join(', ')}</strong>.
    The files stay on the other machine.
  </p>
  {#if asked.services.length}
    <p id="share-services">{asked.services.length > 1 ? 'These services stop for a moment, and are recreated:' : 'This service stops for a moment, and is recreated:'}</p>
    <ul aria-labelledby="share-services">
      {#each asked.services as service (service)}<li class="names"><strong>{service}</strong></li>{/each}
    </ul>
  {:else}
    <p>No service stops: none has a container that uses {several ? 'them' : 'it'}.</p>
  {/if}
  <p class="small muted">If you cancel, the change stays saved and you can apply it later.</p>
  {#snippet actions()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="primary" type="button" onclick={confirm}>{asked.services.length ? 'Stop and apply' : 'Apply'}</button>
  {/snippet}
</Modal>

<style>
  .names {
    overflow-wrap: anywhere;
  }
  ul {
    margin: 0;
    padding-left: 1.25rem;
  }
</style>
