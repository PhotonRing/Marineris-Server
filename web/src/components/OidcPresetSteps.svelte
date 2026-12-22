<script>
  // What to do in the app of an OIDC client, from its preset.
  import { NO_SECRET, presetSteps } from '../lib/oidcpreset.js';
  import CopyField from './CopyField.svelte';

  // secret: only right after it was made.
  let { client, preset, secret = '' } = $props();
  let steps = $derived(presetSteps(preset, client, secret));
</script>

<ol>
  {#each steps as step (step.title)}
    <li>
      <h3>{step.title}</h3>
      {#if step.text}<p class="small">{step.text}</p>{/if}
      {#each step.fields as f (f.label)}
        {#if f.secret}
          <div class="field">
            <span class="label">{f.label}</span>
            <p class="small muted">The Client secret, which cannot be shown again.</p>
          </div>
        {:else}
          <CopyField label={f.label} value={f.value} help={f.partial ? `Put the Client secret in place of ${NO_SECRET}. ${f.help}` : f.help} />
        {/if}
      {/each}
    </li>
  {/each}
</ol>

<style>
  ol {
    margin: 1rem 0;
    padding-left: 1.4rem;
  }
  li + li {
    margin-top: 1.25rem;
  }
  li::marker {
    font-weight: 600;
  }
  h3 {
    margin: 0 0 0.35rem;
  }
  p {
    margin: 0 0 0.75rem;
  }
</style>
