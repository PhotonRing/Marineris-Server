<script>
  // Before an update of a stack (service: ''), of one of its services, or before
  // the return of one to its Previous image: what it is about, and what does not
  // come back.
  import Modal from './Modal.svelte';
  import { concerned, sayRecreatedToo } from '../lib/stackupdate.js';
  import { describeCheck, describeLeft } from '../lib/updatecheck.js';
  import { fromNow } from '../lib/fromnow.js';

  let { open = $bindable(false), stack, services, service = '', returning = false, onconfirm } = $props();
  let about = $derived(concerned(services, service));

  function confirm() {
    open = false;
    onconfirm();
  }
</script>

<Modal bind:open title={returning ? 'Return to previous image' : `Update ${service || stack}`}>
  <p>
    {#if returning}
      This service is recreated with the image it ran before its last update:
    {:else if service}
      Marineris asks the registry for a newer image, and recreates this service only if there is one:
    {:else}
      Marineris asks the registries for newer images, and recreates only the services that have one, among:
    {/if}
  </p>
  <ul class="about">
    {#each about as s (s.name)}
      <li>
        <strong>{s.name}</strong>
        {#if returning}
          {#if s.previous_image}<span class="muted small">image replaced {fromNow(s.previous_image.replaced_at)}</span>{/if}
        {:else if s.update_check}
          <span class="badge" class:info={s.update_check.state === 'update_available'}>{describeCheck(s.update_check).label}</span>
          {#if describeLeft(s.update_check)}<span class="small">{describeLeft(s.update_check)}</span>{/if}
        {/if}
        {#if sayRecreatedToo(s)}<div class="small">{sayRecreatedToo(s)}</div>{/if}
        {#if s.crashOnly}<div class="muted small">This image has no healthcheck: only a crash at start is detected.</div>{/if}
      </li>
    {/each}
  </ul>
  <div class="alert warning">
    {#if returning}
      Only the image comes back. The data does not: if the newer version changed it, the previous one may refuse to start. Make a backup first if it matters.
    {:else}
      If a service does not start, its previous image comes back by itself. Its data does not: if the new version changed it, the previous one may refuse to start. Make a backup first if it matters.
    {/if}
  </div>
  {#snippet actions()}
    <button onclick={() => (open = false)}>Cancel</button>
    <button class="primary" onclick={confirm}>{returning ? 'Return' : 'Update'}</button>
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
  }
  .about {
    margin-bottom: 0;
    padding-left: 1.2rem;
    overflow-wrap: anywhere;
  }
  li + li {
    margin-top: 0.4rem;
  }
</style>
