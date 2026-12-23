<script>
  // A new version of Marineris exists: the API tells the Administrators, with
  // the session, until one of them hides it or it is installed.
  import { post, describe } from '../lib/api.js';
  import { app, toast } from '../lib/state.svelte.js';

  const news = $derived(app.session?.new_version);
  let busy = $state(false);

  async function hide() {
    busy = true;
    try {
      // The session is read again after any change: the notice and the dot go.
      await post('/api/new-version/hide', { version: news.version });
      toast('Hidden for every Administrator, until the next version');
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
    }
  }
</script>

{#if news}
  <section class="alert new-version" aria-label="New version of Marineris">
    <p>
      <strong>Marineris {news.version} is available.</strong> This server runs {news.installed}. Marineris does not install it by
      itself: read the release notes, then follow the runbook.
    </p>
    <div class="row">
      <a href={news.release_notes} target="_blank" rel="noopener noreferrer">Release notes</a>
      <a href={news.upgrade_runbook} target="_blank" rel="noopener noreferrer">Upgrade runbook</a>
      <button class="small" onclick={hide} disabled={busy}>Hide until the next version</button>
    </div>
  </section>
{/if}

<style>
  .new-version {
    white-space: normal;
    border-color: color-mix(in srgb, var(--accent) 60%, transparent);
  }
  p {
    margin: 0 0 0.6rem;
  }
</style>
