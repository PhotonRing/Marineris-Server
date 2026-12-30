<script>
  // What of a live log can be saved: all that Docker keeps of its container, when it has
  // only one, or else the lines on screen, whatever the filter. The server downloads one
  // container at a time, and no longer has the lines of one that was replaced.
  import Download from '@lucide/svelte/icons/download';
  import { describe, download } from '../lib/api.js';
  import { downloadsOf, fileName, fileText } from '../lib/logtools.js';
  import { saveText } from '../lib/savefile.js';

  let { view, name, who, container } = $props();

  let can = $derived(downloadsOf(view, container));
  let asking = $state(false);
  let error = $state('');
  $effect(() => {
    container;
    error = '';
  });
  // On a phone, it comes below what is in sight.
  const inSight = (alert) => alert.scrollIntoView({ block: 'nearest' });

  async function whole() {
    if (asking) return;
    asking = true;
    error = '';
    try {
      await download(`/api/containers/${encodeURIComponent(container)}/logs/download`);
    } catch (err) {
      error = describe(err);
    } finally {
      asking = false;
    }
  }
</script>

{#if can.whole || can.shown}
  <div class="row downloads">
    {#if can.whole}<button class="small" type="button" aria-disabled={asking} onclick={whole}><Download size={14} aria-hidden="true" /> Download the whole log</button>{/if}
    {#if can.shown}<button class="small" type="button" onclick={() => saveText(fileName(name), fileText(view.rows, who))}><Download size={14} aria-hidden="true" /> Download the lines shown here</button>{/if}
    <span class="muted small">May contain secrets: read it before sharing it.</span>
  </div>
{/if}
{#if error}<div class="alert error" role="alert" {@attach inSight}>{error}</div>{/if}

<style>
  .downloads {
    margin-top: 0.5rem;
  }
</style>
