<script>
  // What the app of an OIDC client can do: the client's type, chosen when it is
  // created, and its options. Folded: the usual ones suit most apps, and the
  // summary says what is chosen.

  // form: { public, pkce, id_token_claims, refresh_tokens, secret_method };
  // error: formError(); existing: the client is being changed, and keeps its type.
  let { form, error, existing = false } = $props();

  let chosen = $derived([
    form.public ? 'Public client' : 'with a secret',
    form.public || form.pkce ? 'PKCE' : 'no PKCE',
    ...(form.id_token_claims ? ['claims in the ID token'] : []),
    ...(form.refresh_tokens ? ['Users kept signed in'] : []),
    ...(!form.public && form.secret_method !== 'client_secret_basic' ? [form.secret_method] : []),
  ]);

  const TYPES = [
    [false, 'With a secret', 'For an app that runs on a server, like most self-hosted apps.'],
    [true, 'Public client', 'For a mobile or browser app, which cannot keep a secret. Unrelated to Public routes.'],
  ];
</script>

<details class="field">
  <summary>Type and options <span class="small muted">{chosen.join(', ')}</span></summary>
  <div class="inside">
    {#if existing}
      <div class="field">
        <span class="label">Type</span>
        <p class="small muted">{form.public ? 'Public client, without a secret.' : 'With a secret.'} It cannot be changed.</p>
      </div>
    {:else}
      <fieldset class="field">
        <legend>Type</legend>
        {#each TYPES as [value, label, help], i (label)}
          <label class="check"><input type="radio" name="oc-type" {value} bind:group={form.public} aria-describedby="oc-type-{i}" /> {label}</label>
          <div class="help" id="oc-type-{i}">{help}</div>
        {/each}
        <div class="help">It cannot be changed afterwards.</div>
      </fieldset>
    {/if}

    <fieldset class="field">
      <legend>Options</legend>
      {#if form.public}
        <label class="check"><input type="checkbox" checked disabled aria-describedby="oc-pkce-help" /> Require PKCE (S256)</label>
        <div class="help" id="oc-pkce-help">Always required from a Public client.</div>
      {:else}
        <label class="check"><input type="checkbox" bind:checked={form.pkce} aria-describedby="oc-pkce-help" /> Require PKCE (S256)</label>
        <div class="help" id="oc-pkce-help">It makes a stolen sign-in code useless. Turn it off only for an app that does not support it.</div>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={form.id_token_claims} aria-describedby="oc-claims-help" /> Include name, e-mail and Groups in the ID token</label>
      <div class="help" id="oc-claims-help">For an app that only reads the ID token and gets none of them otherwise.</div>
      <label class="check"><input type="checkbox" bind:checked={form.refresh_tokens} aria-describedby="oc-refresh-help" /> Keep Users signed in</label>
      <div class="help" id="oc-refresh-help">For an app that needs refresh tokens (<code>offline_access</code>). The portal then asks Users for their Consent at each sign-in to the app: it cannot be remembered.</div>
    </fieldset>

    {#if !form.public}
      <div class="field">
        <label for="oc-method">How the app sends its secret</label>
        <select id="oc-method" bind:value={form.secret_method} aria-describedby="oc-method-help" aria-invalid={!!error.of('secret_method')}>
          <option value="client_secret_basic">In a header (client_secret_basic)</option>
          <option value="client_secret_post">In the request (client_secret_post)</option>
        </select>
        <div class="help" id="oc-method-help">Only this one is accepted. Most apps use the header; change it if the app is refused as an invalid client.</div>
        {#if error.of('secret_method')}<div class="field-error" role="alert">{error.of('secret_method')}</div>{/if}
      </div>
    {/if}
  </div>
</details>

<style>
  summary {
    cursor: pointer;
    font-size: 0.88rem;
    font-weight: 600;
  }
  summary span {
    font-weight: 400;
    margin-left: 0.4rem;
  }
  .inside {
    margin-top: 0.75rem;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin-inline: 0;
  }
  legend {
    padding: 0;
    font-size: 0.88rem;
    font-weight: 600;
    margin-bottom: 0.3rem;
  }
  .check + .help {
    margin: 0 0 0.5rem 1.6rem;
  }
</style>
