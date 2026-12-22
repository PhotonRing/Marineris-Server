<script>
  // Where the app of a new OIDC client is, when no route serves it: its preset
  // works the Callback addresses out from it. It is not stored.
  let { address, onchoose } = $props();
</script>

<div class="field">
  <label for="oc-address">Address of the app</label>
  <input id="oc-address" class="mono" bind:value={() => address, onchoose} placeholder="https://app.example.com" autocomplete="off" spellcheck="false" aria-describedby="oc-address-help" />
  <div class="help" id="oc-address-help">The one its Users open. It fills in the Callback addresses below, which you can still change.</div>
</div>
