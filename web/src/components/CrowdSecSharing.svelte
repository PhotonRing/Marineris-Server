<script>
  // Whether the attacks CrowdSec detects are shared with its community. The
  // choice is saved at once, and applied by a restart of CrowdSec's container.
  import { post, describe } from '../lib/api.js';
  import { isOldCompose } from '../lib/oldcompose.js';
  import { toast } from '../lib/state.svelte.js';

  let { status } = $props();

  // What the status says, until a choice is made here.
  let shared = $derived(status.sharing);
  let applied = $derived(status.sharing_applied);
  // CrowdSec's container cannot be given the choice: a restart is no use.
  const old = $derived(isOldCompose(status.problem));
  let error = $state('');
  let busy = $state(false);

  async function choose(enabled) {
    const before = shared;
    shared = enabled;
    busy = true;
    error = '';
    try {
      const now = await post('/api/crowdsec/sharing', { enabled });
      shared = now.sharing;
      applied = now.sharing_applied;
      if (applied) toast(`Detected attacks are ${shared ? 'shared' : 'no longer shared'}. CrowdSec is starting again: this page may miss it for a minute.`);
    } catch (err) {
      shared = before;
      error = describe(err);
    } finally {
      busy = false;
    }
  }
</script>

<section class="card" aria-labelledby="sharing-title">
  <h2 id="sharing-title">Sharing</h2>
  <label class="check">
    <input type="checkbox" checked={shared} disabled={busy} aria-describedby="sharing-help" onchange={(e) => choose(e.currentTarget.checked)} />
    Share detected attacks with CrowdSec
  </label>
  <div id="sharing-help" class="small muted">
    <p>
      For each attack detected here, CrowdSec receives the attacker's address, what they did and when. It builds the
      Community list from what its users share. The Bans you make by hand are not sent.
    </p>
    <p>
      When this is off, no attack is sent (CrowdSec still receives usage figures, such as its version), and the Community
      list you receive may be shorter. Changing it restarts CrowdSec; the Bans in force stay enforced meanwhile.
    </p>
  </div>
  {#if busy}<p class="small" role="status">{old ? 'Saving…' : 'Restarting CrowdSec…'}</p>{/if}
  {#if error}<div class="alert error" role="alert">{error}</div>{/if}
  {#if !applied && !busy}
    <div class="alert warning waiting" role="status">
      <strong>Waiting</strong>: your choice is saved, but CrowdSec does not run with it yet.
      {#if old}
        It takes it once compose.yml is updated.
      {:else}
        It takes it when its container restarts.
        <button class="small" type="button" onclick={() => choose(shared)}>Restart CrowdSec</button>
      {/if}
    </div>
  {/if}
</section>

<style>
  #sharing-help p {
    margin: 0.5rem 0 0;
  }
  .waiting {
    margin-top: 0.75rem;
    white-space: normal;
  }
</style>
