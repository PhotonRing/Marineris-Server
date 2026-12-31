<script>
  // Under a mount of a volume: the kind of a new one, or the Network share it is,
  // whose form opens here.
  import { SHARE_KINDS, newShare, otherUsers, shareAddress } from '../lib/shares.js';
  import ShareForm from './ShareForm.svelte';
  // wrong: the field of this mount that the server refused, if any.
  // service, user: the one with this mount, and the "user" it runs as.
  // envFileReaders: the services that receive the whole .env.
  let { m = $bindable(), row, shares = $bindable([]), envFileReaders = [], service = '', user = '', about, wrong = '', disabled = false } = $props();
  let at = $derived(m.type === 'volume' && !m.newVolume && m.source ? shares.findIndex((s) => s.name === m.source) : -1);
  let share = $derived(shares[at]);
  let others = $derived(share ? otherUsers(share, service) : []);
  let opened = $state(''); // the name of the share whose form is open
  let open = $derived(!!share?.editable && opened === share.name);
  $effect.pre(() => {
    if (share && wrong.startsWith('share-')) opened = share.name;
  });
  const formId = $derived(`mount-${row}-share`);
</script>

{#if m.type === 'volume' && m.newVolume}
  <div class="mount-share">
    <label class="mount-kind"><span>Kind</span>
      <select {...about('share-kind')} value={m.share?.kind ?? ''} onchange={(e) => (m.share = e.currentTarget.value ? newShare(e.currentTarget.value, user) : null)} aria-label={`Mount ${row + 1} kind of volume`} {disabled}>
        <option value="">Ordinary volume, on this server</option>
        <option value="NFS">NFS share, on another machine</option>
        <option value="SMB">SMB share (Windows, NAS), on another machine</option>
      </select>
    </label>
    {#if m.share}{#key m.share.kind}<ShareForm bind:share={m.share} name={m.source} id={formId} {envFileReaders} {about} {disabled} />{/key}{/if}
  </div>
{:else if share}
  <div class="mount-share">
    <div class="row small">
      <span>{SHARE_KINDS[share.kind]}{#if share.editable}{' '}<code>{shareAddress(share)}</code>{/if}{#if others.length}, also used by {others.join(', ')}{/if}.{#if !share.editable}{' '}Edit it in compose.yaml: this page does not know all of it.{/if}</span>
      {#if share.editable}
        <button type="button" class="small" aria-expanded={open} aria-controls={open ? formId : undefined} aria-label={`${disabled ? 'View' : 'Edit'} share ${share.name} (mount ${row + 1})`} onclick={() => (opened = open ? '' : share.name)}>{open ? 'Close' : disabled ? 'View' : 'Edit'}</button>
      {/if}
    </div>
    {#if open}<ShareForm bind:share={shares[at]} name={share.name} id={formId} {envFileReaders} {about} {disabled} />{/if}
  </div>
{/if}
