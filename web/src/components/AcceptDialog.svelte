<script>
  // The Owner accepts the unsafe settings of the stack that the page shows, read
  // by the page and not here: one that changed since is not accepted, and the
  // page shows it again.
  import { post, describe } from '../lib/api.js';
  import Modal from './Modal.svelte';

  // deploys: the stack is deployed next, by onaccepted, which gets the stack as
  // accepted. onchanged gives this dialog the stored stack.
  let { open = $bindable(false), stack, deploys = false, onaccepted = () => {}, onchanged = async () => {}, oncancel = () => {} } = $props();

  let error = $state('');
  let busy = $state(false);
  let accepted = false; // closing is not a cancellation
  let settings = $derived(stack?.findings.filter((f) => f.level === 'unsafe') ?? []);
  let docker = $derived([...new Set(settings.filter((f) => f.docker_access).map((f) => f.service))]);

  $effect(() => {
    if (!open) return;
    error = '';
    accepted = false;
  });

  async function accept() {
    busy = true;
    error = '';
    try {
      const now = await post(`/api/stacks/${encodeURIComponent(stack.name)}/accept`, {
        version: stack.version,
        settings: settings.map(({ service = '', setting, value }) => ({ service, setting, value })),
      });
      accepted = true;
      open = false;
      onaccepted(now);
    } catch (err) {
      error = describe(err);
      if (err.code !== 'stack_changed') return;
      try {
        await onchanged();
        error = 'The file of this stack changed since it was shown, and nothing was accepted. Below is what it contains now: read it before you accept.';
      } catch (failure) {
        error = describe(failure);
      }
    } finally {
      busy = false;
    }
  }

</script>

<Modal bind:open title="Accept unsafe settings" wide onclose={() => accepted || oncancel()}>
  {#if error}<div class="alert error">{error}</div>{/if}
  {#if stack}
    <p>
      The stack <strong>{stack.name}</strong> has settings that can give its containers control of the server. Accept them only if you trust its images
      and know why it needs them. If one is added or changes later, the stack waits for you again.
    </p>
    {#if docker.length}
      <div class="alert error" role="alert">
        <strong>Access to Docker: full control of the whole server, Marineris included.</strong>
        <p>
          {#if docker.includes('')}Any container of this stack that uses the volume below{:else}The containers of <strong>{docker.join(', ')}</strong>{/if}
          will be able to read and change every file, secret and stack on the server, and to start, stop or replace any container. None of
          Marineris's rules hold them back. Accept only an app made to manage Docker, whose authors you trust as much as yourself.
        </p>
      </div>
    {/if}
    <div class="table-wrap">
      <table aria-label="Images">
        <thead><tr><th>Service</th><th>Image</th></tr></thead>
        <tbody>
          {#each stack.images ?? [] as i (i.service)}
            <tr><td>{i.service}</td><td class="mono small value">{i.image}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
    <div class="table-wrap">
      <table aria-label="Unsafe settings">
        <thead><tr><th>Service</th><th>Setting</th><th>Value</th><th>Consequence</th></tr></thead>
        <tbody>
          {#each settings as f, i (i)}
            <tr>
              <td>{f.service || 'whole stack'}</td>
              <td class="mono small">{f.setting}</td>
              <td class="mono small value">{f.value}</td>
              <td>{f.message}{#if f.accepted}{' '}<span class="badge ok">already accepted</span>{/if}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  {#snippet actions()}
    <button onclick={() => (open = false)}>Cancel</button>
    <button class="primary" disabled={busy || !settings.length} onclick={accept} title="Accept these settings, after confirming your identity">{deploys ? 'Accept and deploy' : 'Accept'}</button>
  {/snippet}
</Modal>

<style>
  .alert {
    white-space: normal;
  }
  .alert p {
    margin: 0.4rem 0 0;
  }
  .value {
    overflow-wrap: anywhere;
  }
</style>
