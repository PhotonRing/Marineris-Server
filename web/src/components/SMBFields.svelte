<script>
  // What an SMB share has besides its server, in ShareForm: its name, its account
  // and whose the files are. The password is only ever typed: the server tells
  // whether there is one, never which.
  // envFileReaders: the services that receive the whole .env.
  import { alsoReceive } from '../lib/shares.js';
  let { share = $bindable(), id, envFileReaders = [], about, disabled = false } = $props();
  let kept = $derived(share.has_password ? 'Leave empty to keep the one there is.' : '');
</script>

<div class="field">
  <label for={about('share-folder').id}>Share</label>
  <input class="mono" {...about('share-folder', `${id}-folder-help`)} bind:value={share.folder} placeholder="films" autocomplete="off" spellcheck="false" {disabled} />
  <div class="help" id={`${id}-folder-help`}>Its name on the server, or one of its folders: <code>films/series</code>.</div>
</div>
<div class="field">
  <label for={about('share-user').id}>User</label>
  <input class="mono" {...about('share-user', `${id}-user-help`)} bind:value={share.user} autocomplete="off" autocapitalize="none" spellcheck="false" {disabled} />
  <div class="help" id={`${id}-user-help`}>An account of the server, best one for this use only.</div>
</div>
<div class="field">
  <label for={about('share-password').id}>Password</label>
  <input type="password" {...about('share-password', `${id}-password-help${envFileReaders.length ? ` ${id}-password-readers` : ''}`)} bind:value={share.password} placeholder={share.has_password ? 'unchanged' : ''} autocomplete="new-password" {disabled} />
  <div class="help" id={`${id}-password-help`}>
    {#if share.password_in_file}There is one, written in compose.yaml. {kept} A new one goes to the stack's .env, encrypted at rest.{:else}Kept in the stack's .env, encrypted at rest. {kept}{/if}
    This form never shows it, but the compose.yaml page still shows .env to those who may see it.
  </div>
  {#if envFileReaders.length}
    <div class="help" id={`${id}-password-readers`}>
      {alsoReceive(envFileReaders, share.password_in_file)} the whole .env (<code>env_file</code>): <a href="https://github.com/PhotonRing/Marineris-Server/blob/main/docs/storage.md#where-the-password-can-be-read" target="_blank" rel="noopener noreferrer">how to avoid it</a>.
    </div>
  {/if}
</div>
<div class="field">
  <label for={about('share-uid').id}>UID of the files</label>
  <input class="mono" inputmode="numeric" {...about('share-uid', `${id}-ids-help`)} bind:value={share.uid} placeholder="1000" autocomplete="off" {disabled} />
</div>
<div class="field">
  <label for={about('share-gid').id}>GID of the files</label>
  <input class="mono" inputmode="numeric" {...about('share-gid', `${id}-ids-help`)} bind:value={share.gid} placeholder="1000" autocomplete="off" {disabled} />
  <div class="help" id={`${id}-ids-help`}>The user and group the app runs as, so that it may write: its <code>user</code>, or often its <code>PUID</code> and <code>PGID</code> variables.</div>
</div>
