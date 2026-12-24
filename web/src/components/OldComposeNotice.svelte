<script>
  // compose.yml is older than this version of Marineris: which file to replace.
  // The content says what waits for it. bare: without a frame, in a list.
  let { children, bare = false } = $props();
</script>

<div class={['notice', !bare && 'alert']} role="status">
  {@render children()}
  <ol>
    <li>
      On the server, replace <code>compose.yml</code> with the one of this version, as in the
      <a href="https://github.com/PhotonRing/Marineris-Server/blob/main/docs/runbooks/upgrade.md" target="_blank" rel="noopener noreferrer">upgrade runbook</a>.
    </li>
    <li>In its folder, run <code>docker compose up -d</code>.</li>
    <li>Reload this page.</li>
  </ol>
</div>

<style>
  .notice {
    white-space: normal;
  }
  ol {
    margin: 0.5rem 0 0;
    padding-left: 1.4rem;
  }
</style>
