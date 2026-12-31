<script>
  // Mounts of a service: a named volume (declared in the stack, an existing
  // Docker volume, or a new one), an anonymous volume, a host folder, or a folder kept in memory. One with
  // more than that is shown as it is: it can only be removed here. A volume can be a
  // Network share (MountShare).
  import X from '@lucide/svelte/icons/x';
  import MemoryOptions from './MemoryOptions.svelte';
  import MemorySize from './MemorySize.svelte';
  import { newMemory } from '../lib/memory.js';
  import { MOUNT_TYPES, newMount } from '../lib/mounts.js';
  import MountShare from './MountShare.svelte';
  import MountParts from './MountParts.svelte';
  import { describeVolumeChange } from '../lib/volumechanges.js';
  // error: what the server refused (mountError).
  // shares: the Network shares of the stack; service, user: the one with these mounts and the "user" it runs as.
  // volumeChanges: the volumes that Docker has otherwise than the file says.
  let { volumeChanges = [], shares = $bindable([]), service = '', user = '', mounts = $bindable([]), error = $bindable(null), declared = [], dockerVolumes = [], bindRoots = [], disabled = false } = $props();
  const rootsId = `roots-${Math.random().toString(36).slice(2)}`;

  // The volume picker's value: declared:<name>, docker:<name>, new or anonymous.
  function pickValue(m) {
    if (m.type !== 'volume') return '';
    if (m.newVolume) return 'new';
    if (!m.source) return 'anonymous';
    if (declared.includes(m.source)) return `declared:${m.source}`;
    return `docker:${m.source}`;
  }
  function pick(m, value) {
    m.newVolume = value === 'new';
    m.external = value.startsWith('docker:');
    m.source = value.includes(':') ? value.slice(value.indexOf(':') + 1) : '';
    if (value === 'anonymous') [m.read_only, m.sub_folder] = [false, ''];
  }
  function setType(m, type) {
    m.type = type;
    m.source = type === 'bind' ? './' : declared[0] || '';
    m.external = false;
    [m.later_disks, m.sub_folder] = [false, ''];
    m.newVolume = type === 'volume' && !declared.length;
    if (type === 'tmpfs') Object.assign(m, newMemory());
  }
  const add = () => (mounts = [...mounts, newMount(declared)]);
  function remove(i) {
    mounts = mounts.filter((_, j) => j !== i);
    error = null;
  }
  const wrong = (i, field) => error?.row === i && error.field === field;
  // help: the id of the text that explains the field, if there is one.
  const about = (i, field, help) => ({ id: `mount-${i}-${field}`, 'aria-invalid': wrong(i, field), 'aria-describedby': [wrong(i, field) && `mount-${i}-error`, help].filter(Boolean).join(' ') || undefined });
  $effect(() => {
    if (error) document.getElementById(`mount-${error.row}-${error.field || 'remove'}`)?.focus();
  });
  const changeOf = (m) => (m.type === 'volume' && !m.newVolume && !m.external ? volumeChanges.find((c) => c.name === m.source) : undefined);
  let others = $derived(dockerVolumes.filter((v) => !declared.includes(v)));
</script>

<div class="mounts">
  {#if mounts.length}
    <div class="mount-row mount-head muted small" aria-hidden="true"><span>Type</span><span>Source</span><span>Path in the container</span><span>Read-only</span><span></span></div>
  {/if}
  {#each mounts as m, i (i)}
    {@const change = changeOf(m)}
    <div class="mount-row" role="group" aria-label={`Mount ${i + 1}`} aria-describedby={m.editable ? undefined : `mount-${i}-note`}>
      {#if m.editable}
        <select {...about(i, 'type')} value={m.type} onchange={(e) => setType(m, e.currentTarget.value)} aria-label={`Mount ${i + 1} type`} {disabled}>
          <option value="volume">Volume</option>
          <option value="bind">Host folder</option>
          <option value="tmpfs">Memory</option>
        </select>
        {#if m.type === 'volume'}
          <div class="mount-volume">
            <select {...about(i, m.newVolume ? 'volume' : 'source')} value={pickValue(m)} onchange={(e) => pick(m, e.currentTarget.value)} aria-label={`Mount ${i + 1} volume`} {disabled}>
              {#if declared.length}
                <optgroup label="This stack">
                  {#each declared as v (v)}<option value={`declared:${v}`}>{v}</option>{/each}
                </optgroup>
              {/if}
              {#if others.length}
                <optgroup label="Other Docker volumes">
                  {#each others as v (v)}<option value={`docker:${v}`}>{v}</option>{/each}
                </optgroup>
              {/if}
              {#if m.source && !declared.includes(m.source) && !others.includes(m.source) && !m.newVolume}<option value={`docker:${m.source}`}>{m.source}</option>{/if}
              <option value="new">New volume…</option>
              <option value="anonymous">Anonymous (deleted with the container)</option>
            </select>
            {#if m.newVolume}
              <input class="mono" {...about(i, 'source')} bind:value={m.source} placeholder="volume name" aria-label={`Mount ${i + 1} new volume name`} {disabled} />
            {/if}
          </div>
        {:else if m.type === 'tmpfs'}
          <MemorySize bind:mount={mounts[i]} name={`Mount ${i + 1}`} attributes={about(i, 'size', `mount-${i}-memory mount-${i}-no-size`)} {disabled} />
        {:else}
          <input class="mono" {...about(i, 'source')} bind:value={m.source} placeholder="./data or /srv/…" list={rootsId} aria-label={`Mount ${i + 1} host folder`} {disabled} />
        {/if}
        <input class="mono" {...about(i, 'target')} bind:value={m.target} placeholder="/data" aria-label={`Mount ${i + 1} path in the container`} {disabled} />
        {#if m.type === 'tmpfs'}<span class="mount-none"></span>{:else}<label class="check" title="The container cannot write to it"><input type="checkbox" {...about(i, 'read_only')} bind:checked={m.read_only} disabled={disabled || (m.type === 'volume' && !m.source && !m.newVolume)} aria-label={`Mount ${i + 1} read-only`} /><span class="mount-ro" aria-hidden="true">Read-only</span></label>{/if}
      {:else}
        <span>{MOUNT_TYPES[m.type] ?? m.type}</span>
        <span class="mono mount-text">{m.source}</span>
        <span class="mono mount-text">{m.target}</span>
        <span class="small">{m.read_only ? 'Read-only' : ''}</span>
      {/if}
      <button type="button" class="ghost small" id={`mount-${i}-remove`} aria-label={`Remove mount ${i + 1}`} title="Remove" {disabled} onclick={() => remove(i)}><X size={16} aria-hidden="true" /></button>
      {#if !m.editable}
        <div class="mount-note small muted" id={`mount-${i}-note`}><code>{m.text}</code> Edit it in compose.yaml: this page does not know all of it.</div>
      {/if}
      <MountShare bind:m={mounts[i]} row={i} bind:shares {service} {user} about={(field, help) => about(i, field, help)} wrong={error?.row === i ? error.field : ''} {disabled} />
      {#if change}<div class="mount-note alert warning">{describeVolumeChange(change)}</div>{/if}
      {#if m.type === 'tmpfs' && m.editable}
        <MemoryOptions bind:mount={mounts[i]} name={`Mount ${i + 1}`} attributes={about(i, 'mode', `mount-${i}-memory-mode`)} helpId={`mount-${i}-memory`} {disabled} />
      {/if}
      {#if m.no_size && !m.amount}
        <div class="mount-note alert warning" id={`mount-${i}-no-size`}>No size limit: Linux allows at least half of the server's memory.</div>
      {/if}
      {#if m.editable}<MountParts bind:m={mounts[i]} row={i} about={(field, help) => about(i, field, help)} {disabled} />{/if}
      {#if error?.row === i}<div class="mount-note field-error" id={`mount-${i}-error`} role="alert">{error.text}</div>{/if}
    </div>
  {/each}
  <button type="button" class="small" {disabled} onclick={add}>+ Add mount</button>
  <datalist id={rootsId}>
    <option value="./">the stack's folder</option>
    {#each bindRoots as r (r)}<option value={`${r}/`}></option>{/each}
  </datalist>
  <p class="help small muted">
    Host folders must be inside the stack's folder (<code>./…</code>){#if bindRoots.length}{' or '}{bindRoots.map((r) => r + '/…').join(', ')}{/if}. A new volume is added to the stack;
    another stack's volume is used as an external volume.
  </p>
</div>
