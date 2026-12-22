<script>
  // The Callback addresses of an OIDC client.
  import ListEditor from './ListEditor.svelte';

  // form: { callback_addresses }; error: formError().
  let { form, error } = $props();
  let why = $derived(error.of('callback_addresses'));
</script>

<div class="field" role="group" aria-labelledby="oc-callbacks" aria-describedby="oc-callbacks-help">
  <span id="oc-callbacks" class="label">Callback addresses</span>
  <p class="small muted" id="oc-callbacks-help">
    Where the app takes Users back after signing in; any other address is refused. Copy them exactly from the app's settings
    or documentation, which may call them redirect URIs. They start with <code>https://</code>, with the app's own scheme
    (<code>app.immich:///…</code>), or with <code>http://</code> for localhost only.
  </p>
  <ListEditor bind:items={form.callback_addresses} placeholder="https://app.example.com/callback" itemLabel="Callback address" addLabel="Add an address" />
  {#if why}<div class="field-error" role="alert">{why}</div>{/if}
</div>
