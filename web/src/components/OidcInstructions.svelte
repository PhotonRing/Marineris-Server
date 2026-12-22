<script>
  // What to paste into the app of an OIDC client. Mounted while it is open.
  import CopyField from './CopyField.svelte';
  import Modal from './Modal.svelte';
  import OidcPortalNote from './OidcPortalNote.svelte';

  // secret: only right after it was made. onreplace replaces it.
  let { client, secret = '', busy = false, onreplace, onclose } = $props();
  let open = $state(true);
</script>

<Modal bind:open title="Set up {client.name}" wide {onclose}>
  {#if client.issuer}
    <p class="muted">Paste these values into the single sign-on (OpenID Connect) settings of the app.</p>
  {:else}
    <div class="alert error">The domain of this client was removed: it has no issuer, and the app cannot be set up with it. Edit the client to choose another domain.</div>
  {/if}
  {#if secret}
    <div class="alert warning">Copy the Client secret now: it will not be shown again.</div>
  {/if}
  <div>
    {#if client.issuer}
      <CopyField label="Issuer" value={client.issuer} help="Some apps call it the provider's address" />
    {/if}
    <CopyField label="Client ID" value={client.client_id} />
    {#if secret}
      <CopyField label="Client secret" value={secret} />
    {:else}
      <div class="field">
        <p class="small muted">The Client secret was shown when it was made and cannot be shown again. If it is lost or leaked, replace it.</p>
        <button type="button" onclick={onreplace} disabled={busy}>{busy ? 'Applying…' : 'Replace the secret'}</button>
      </div>
    {/if}
    {#if client.issuer}
      <CopyField label="Discovery address" value="{client.issuer}/.well-known/openid-configuration" help="Only for apps that ask for it instead of the issuer" />
    {/if}
    <CopyField label="Scopes" value="openid profile email groups" />
  </div>
  <p class="small muted">
    The app must use PKCE (S256) and send its secret with the <code>client_secret_basic</code> method.
  </p>
  <h3>Callback addresses</h3>
  <ul class="mono small addresses">
    {#each client.callback_addresses as a (a)}<li>{a}</li>{/each}
  </ul>
  {#if client.warnings.some((w) => w.code === 'route_access')}<OidcPortalNote />{/if}
  <p class="small muted">
    At each sign-in to the app, the portal asks its Users for their Consent to give it their name, e-mail and Groups, unless
    they turn on “Remember Consent” on that page, which remembers it for a year.
  </p>
  {#snippet actions()}
    <button class="primary" type="button" onclick={() => (open = false)}>Done</button>
  {/snippet}
</Modal>

<style>
  .addresses {
    margin: 0;
    padding-left: 1.2rem;
    overflow-wrap: anywhere;
  }
</style>
