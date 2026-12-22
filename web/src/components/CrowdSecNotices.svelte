<script>
  // What an Administrator must know before reading the CrowdSec page: Bans are
  // off, or CrowdSec cannot be asked.
  import { link } from '../lib/router.js';

  let { status } = $props();

  const problems = {
    crowdsec_not_answering: ['CrowdSec does not answer.', 'See whether its container runs, and its logs.'],
    crowdsec_refused: ["CrowdSec refuses Marineris's account.", 'Restart its container, which registers the account again.'],
  };
  const problem = $derived(status.answering ? null : (problems[status.problem] ?? ['CrowdSec answers with an error.', 'See the log of Marineris.']));
</script>

{#if !status.enabled}
  <div class="alert warning notice" role="status">
    <strong>Bans are not enforced</strong>: CrowdSec is off, and a banned address reaches your server like any other.
    <a href="/settings" use:link>Turn it on in the Settings</a>
  </div>
{/if}
{#if problem}
  <div class="alert error notice" role="status">
    <strong>{problem[0]}</strong> Your routes still work, but Bans cannot be seen or lifted here until this is repaired. {problem[1]}
    <a href="/containers" use:link>Open Containers</a>
  </div>
{/if}

<style>
  .notice {
    white-space: normal;
  }
</style>
