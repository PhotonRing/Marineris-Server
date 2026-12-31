<script>
  // The fields of a Network share (lib/shares.js), new or declared in the stack.
  // about: the attributes of a field, by its name and the id of its help
  // (MountsEditor), which also shows what the server refused.
  // envFileReaders: the services that receive the whole .env.
  import { untrack } from 'svelte';
  import SMBFields from './SMBFields.svelte';
  import { SHARE_KINDS, nfsVersions } from '../lib/shares.js';
  let { share = $bindable(), name, id, envFileReaders = [], about, disabled = false } = $props();
  let versions = untrack(() => nfsVersions(share.version)); // the one of the file stays in the list
</script>

<div class="share-form" {id} role="group" aria-label={`${SHARE_KINDS[share.kind]} ${name}`.trim()}>
  <div class="field">
    <label for={about('share-server').id}>Server</label>
    <input class="mono" {...about('share-server', `${id}-server-help`)} bind:value={share.server} placeholder="192.168.1.10" autocomplete="off" spellcheck="false" {disabled} />
    <div class="help" id={`${id}-server-help`}>Its name or address, without the folder.</div>
  </div>
  {#if share.kind === 'SMB'}
    <SMBFields bind:share {id} {envFileReaders} {about} {disabled} />
  {:else}
    <div class="field">
      <label for={about('share-folder').id}>Exported folder</label>
      <input class="mono" {...about('share-folder', `${id}-folder-help`)} bind:value={share.folder} placeholder="/volume1/films" autocomplete="off" spellcheck="false" {disabled} />
      <div class="help" id={`${id}-folder-help`}>The full path, as the NFS server gives it.</div>
    </div>
    <div class="field">
      <label for={about('share-version').id}>NFS version</label>
      <select {...about('share-version')} bind:value={share.version} {disabled}>
        {#each versions as [value, text] (value)}<option {value}>{text}</option>{/each}
      </select>
    </div>
  {/if}
  <div class="field">
    <label for={about('share-options').id}>Other options</label>
    <input class="mono" {...about('share-options', `${id}-options-help`)} bind:value={share.options} placeholder={share.kind === 'SMB' ? 'vers=3.0' : 'soft,timeo=50'} autocomplete="off" spellcheck="false" {disabled} />
    <div class="help" id={`${id}-options-help`}>Optional, separated by commas. Marineris adds <code>nosuid</code> and <code>nodev</code>{#if share.kind === 'NFS' && share.version === '3'}, and <code>nolock</code>, which version 3 needs here{/if}.</div>
  </div>
  <label class="check"><input type="checkbox" {...about('share-read_only')} bind:checked={share.read_only} {disabled} />Read-only: no app of this stack can change its files</label>
</div>
