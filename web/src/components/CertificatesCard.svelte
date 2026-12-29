<script>
  // On the Status dashboard: how many hosts have a certificate that is fine,
  // then those to look at. The server asks Caddy for each of them, which takes time.
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import { certificatesToWatch, hasEnd } from '../lib/certificates.js';
  import { fromNow } from '../lib/fromnow.js';
  import { partOf } from '../lib/part.svelte.js';
  import { link } from '../lib/router.js';
  import Part from './Part.svelte';

  const certificates = partOf('/api/certificates');
</script>

<section class="card" aria-labelledby="certificates-title">
  <div class="spread head">
    <h2 id="certificates-title">Certificates</h2>
    <a href="/domains" use:link class="row tight inline" aria-label="Open Domains & certificates">open<ArrowRight size={14} aria-hidden="true" /></a>
  </div>
  <Part part={certificates} what="The certificates">
    {#snippet children(list)}
      {@const { fine, watched } = certificatesToWatch(list)}
      {#if list.length}
        <p class="stat">
          <span class="value">{fine}{' '}<span class="muted small">/ {list.length}</span></span>
          <span class="label">{list.length === 1 ? 'host' : 'hosts'} with a certificate that is fine</span>
        </p>
      {:else}
        <p class="muted">No host is served yet.</p>
      {/if}
      {#if watched.length}
        <ul>
          {#each watched as c (c.host)}
            <li>
              <div class="spread">
                <span class="mono small host">{c.host}</span>
                <span class="badge {c.ok ? 'warn' : 'error'}">{c.ok ? 'renewal late' : 'problem'}</span>
              </div>
              {#if c.error}<div class="small">{c.error}</div>{/if}
              {#if hasEnd(c)}
                <div class="small muted">
                  {new Date(c.not_after) > new Date() ? 'Ends' : 'Ended'} {fromNow(c.not_after)}, {new Date(c.not_after).toLocaleDateString()}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    {/snippet}
  </Part>
</section>

<style>
  .head {
    align-items: baseline;
  }
  p {
    margin: 0;
  }
  ul {
    list-style: none;
    margin: 0.8rem 0 0;
    padding: 0;
  }
  li {
    padding: 0.6rem 0;
    border-top: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  li:last-child {
    padding-bottom: 0;
  }
  li .spread {
    flex-wrap: nowrap;
  }
  .host {
    min-width: 0;
  }
</style>
