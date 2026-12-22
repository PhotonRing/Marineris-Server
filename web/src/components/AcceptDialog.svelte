<script>
  // The Owner reads and accepts the unsafe settings of a stored stack. What is
  // sent back is what is shown: a stack changed meanwhile is shown again.
  import { get, post, describe } from '../lib/api.js';
  import Modal from './Modal.svelte';

  // deploys: the stack is deployed next, by onaccepted.
  let { open = $bindable(false), name, deploys = false, onaccepted = () => {}, oncancel = () => {} } = $props();

  let stack = $state(null);
  let error = $state('');
  let busy = $state(false);
  let accepted = false; // closing is not a cancellation
  let base = $derived(`/api/stacks/${encodeURIComponent(name)}`);
  let settings = $derived(stack?.findings.filter((f) => f.level === 'unsafe') ?? []);

  $effect(() => {
    if (open) load();
  });

  async function load() {
    stack = null;
    error = '';
    accepted = false;
    try {
      stack = await get(base);
    } catch (err) {
      error = describe(err);
    }
  }

  async function accept() {
    busy = true;
    error = '';
    try {
      await post(`${base}/accept`, {
        version: stack.version,
        settings: settings.map(({ service = '', setting, value }) => ({ service, setting, value })),
      });
      accepted = true;
      open = false;
      onaccepted();
    } catch (err) {
      const changed = err.code === 'stack_changed';
      if (changed) await load();
      error = changed ? 'The stack changed since this list was shown, and nothing was accepted. Here is what it contains now.' : describe(err);
    } finally {
      busy = false;
    }
  }

</script>

<Modal bind:open title="Accept unsafe settings" wide onclose={() => accepted || oncancel()}>
  {#if error}<div class="alert error">{error}</div>{/if}
  {#if stack}
    <p>
      The stack <strong>{name}</strong> has settings that can give its containers control of the server. Accept them only if you trust its images
      and know why it needs them. If one is added or changes later, the stack waits for you again.
    </p>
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
  {:else if !error}
    <p class="muted">Loading…</p>
  {/if}
  {#snippet actions()}
    <button onclick={() => (open = false)}>Cancel</button>
    <button class="primary" disabled={busy || !settings.length} onclick={accept} title="Accept these settings, after confirming your identity">{deploys ? 'Accept and deploy' : 'Accept'}</button>
  {/snippet}
</Modal>

<style>
  .value {
    overflow-wrap: anywhere;
  }
</style>
