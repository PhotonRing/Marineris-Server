<script>
  // What to paste into the app of an OIDC client: the steps of its preset, or
  // the values that any app asks for. Mounted while it is open.
  import { warningValues } from '../lib/clientwarnings.js';
  import CopyField from './CopyField.svelte';
  import Modal from './Modal.svelte';
  import OidcEmailNote from './OidcEmailNote.svelte';
  import OidcPortalNote from './OidcPortalNote.svelte';
  import OidcPresetSteps from './OidcPresetSteps.svelte';

  // preset: the one the client came from, if there is one still. secret: only
  // right after it was made. onreplace replaces it.
  let { client, preset, secret = '', busy = false, onreplace, onclose } = $props();
  let open = $state(true);
  // Without an issuer, there is nothing to set up.
  let guided = $derived(preset && client.issuer);
  let withoutEmail = $derived(warningValues(client, 'no_email'));
</script>

{#snippet lostSecret()}
  <div class="field">
    <p class="small muted">The Client secret was shown when it was made and cannot be shown again. If it is lost or leaked, replace it.</p>
    <button type="button" onclick={onreplace} disabled={busy}>{busy ? 'Applying…' : 'Replace the secret'}</button>
  </div>
{/snippet}

{#snippet values()}
  <div>
    {#if client.issuer}
      <CopyField label="Issuer" value={client.issuer} help="Some apps call it the provider's address" />
    {/if}
    <CopyField label="Client ID" value={client.client_id} />
    {#if client.public}
      <p class="small muted">A Public client has no Client secret: leave it empty in the app.</p>
    {:else if secret}
      <CopyField label="Client secret" value={secret} />
    {:else if !guided}
      {@render lostSecret()}
    {/if}
    {#if client.issuer}
      <CopyField label="Discovery address" value="{client.issuer}/.well-known/openid-configuration" help="Only for apps that ask for it instead of the issuer" />
    {/if}
    <CopyField label="Scopes" value="openid profile email groups{client.refresh_tokens ? ' offline_access' : ''}" />
  </div>
  <p class="small muted">
    {#if client.public}
      The app must use PKCE (S256).
    {:else}
      The app must {client.pkce ? 'use PKCE (S256) and send' : 'send'} its secret with the <code>{client.secret_method}</code> method.
    {/if}
    {#if client.id_token_claims}It finds the User's name, e-mail and Groups in the ID token.{/if}
  </p>
  <h3>Callback addresses</h3>
  <ul class="mono small addresses">
    {#each client.callback_addresses as a (a)}<li>{a}</li>{/each}
  </ul>
{/snippet}

<Modal bind:open title="Set up {client.name}" wide {onclose}>
  {#if guided}
    <p class="muted">Follow these steps in {preset.name}. You can open them again from the list of clients.</p>
  {:else if client.issuer}
    <p class="muted">Paste these values into the single sign-on (OpenID Connect) settings of the app.</p>
  {:else}
    <div class="alert error">The domain of this client was removed: it has no issuer, and the app cannot be set up with it. Edit the client to choose another domain.</div>
  {/if}
  {#if secret}
    <div class="alert warning">Copy the Client secret now: it will not be shown again.</div>
  {/if}
  {#if withoutEmail}<OidcEmailNote users={withoutEmail} />{/if}
  {#if guided}
    {#if !secret}{@render lostSecret()}{/if}
    <OidcPresetSteps {client} {preset} {secret} />
    <details class="field">
      <summary>All the values of this client</summary>
      <div class="inside">{@render values()}</div>
    </details>
  {:else}
    {@render values()}
  {/if}
  {#if warningValues(client, 'route_access')}<OidcPortalNote />{/if}
  <p class="small muted">
    {#if client.refresh_tokens}
      At each sign-in to the app, the portal asks its Users for their Consent to give it their name, e-mail and Groups, and to
      keep them signed in. It cannot be remembered, because of “Keep Users signed in”.
    {:else}
      At each sign-in to the app, the portal asks its Users for their Consent to give it their name, e-mail and Groups, unless
      they turn on “Remember Consent” on that page, which remembers it for a year.
    {/if}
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
  summary {
    cursor: pointer;
    font-size: 0.88rem;
    font-weight: 600;
  }
  .inside {
    margin-top: 0.75rem;
  }
</style>
