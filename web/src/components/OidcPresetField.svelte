<script>
  // The app a new OIDC client is for, when Marineris knows it, or none.

  // presets: those of the server; preset: the one that is chosen; onchoose
  // receives another one, or null.
  let { presets, preset, error, onchoose } = $props();
</script>

<div class="field">
  <label for="oc-preset">Preset</label>
  <select id="oc-preset" bind:value={() => preset?.id ?? '', (id) => onchoose(presets.find((p) => p.id === id) ?? null)} aria-describedby="oc-preset-help" aria-invalid={!!error.of('preset')}>
    <option value="">None (any other app)</option>
    {#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
  </select>
  <div class="help" id="oc-preset-help">
    {#if preset}{preset.about} The steps to follow in the app are shown once the client is created.
    {:else}It fills in the Callback addresses and the options, and gives the steps to follow in the app.{/if}
  </div>
  {#if error.of('preset')}<div class="field-error" role="alert">{error.of('preset')}</div>{/if}
</div>
{#if preset?.needs_email}
  <div class="alert note">{preset.name} needs an e-mail address for each User, which no other User has. Once the client is created, those without one are listed.</div>
{/if}

<style>
  .note {
    margin-bottom: 1rem;
  }
</style>
