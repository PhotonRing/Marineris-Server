<script>
  // What an Administrator must know before reading the CrowdSec page: Bans are
  // off, CrowdSec cannot be asked, or compose.yml is too old for this page.
  import { isOldCompose } from '../lib/oldcompose.js';
  import { link } from '../lib/router.js';

  let { status } = $props();

  const problems = {
    crowdsec_not_answering: ['CrowdSec does not answer.', 'See whether its container runs, and its logs.'],
    crowdsec_slow: ['CrowdSec takes too long to answer.', 'It may be starting, or the server may be overloaded: see its logs.'],
    crowdsec_refused: ["CrowdSec refuses Marineris's account.", 'Restart its container, which registers the account again.'],
  };
  const old = $derived(isOldCompose(status.problem));
  const problem = $derived(status.answering || old ? null : (problems[status.problem] ?? ['CrowdSec answers with an error.', 'See the log of Marineris.']));
</script>

{#if !status.enabled}
  <div class="alert warning notice" role="status">
    <strong>Bans are not enforced</strong>: CrowdSec is off, and a banned address reaches your server like any other.
  </div>
{/if}
{#if old}
  <div class="alert notice" role="status">
    <strong>Update compose.yml to use this page.</strong> The one your server runs is older than this version of Marineris.
    {status.enabled ? 'Bans are enforced as before, and' : 'Bans can be enforced as before:'} CrowdSec can be turned on and off below. The
    rest needs the new file:
    <ol>
      <li>On the server, replace <code>compose.yml</code> with the one of this version, as in the upgrade steps of its release notes.</li>
      <li>In its folder, run <code>docker compose up -d</code>.</li>
      <li>Reload this page.</li>
    </ol>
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
  ol {
    margin: 0.5rem 0 0;
    padding-left: 1.4rem;
  }
</style>
