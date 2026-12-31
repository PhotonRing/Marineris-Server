<script>
  // Under a mount: what it shows of its source. A host folder can follow the disks
  // mounted later in it, a volume can be mounted by one of its folders only.
  // about: the attributes of a field (MountsEditor), by its name and its help.
  let { m = $bindable(), row, about, disabled = false } = $props();
  let help = $derived(`mount-${row}-parts-help`);
</script>

{#if m.type === 'bind'}
  <div class="mount-parts">
    <label class="check"><input type="checkbox" {...about('later_disks', help)} bind:checked={m.later_disks} {disabled} aria-label={`Mount ${row + 1}: follow disks mounted later in this folder`} />Follow disks mounted later in this folder</label>
    <span class="small muted" id={help}>Without it, the app does not see a disk that is mounted there once it runs, until it starts again.</span>
  </div>
{:else if m.type === 'volume' && (m.source || m.newVolume)}
  <div class="mount-parts">
    <label class="mount-folder"><span>Sub-folder</span><input class="mono" {...about('sub_folder', help)} bind:value={m.sub_folder} placeholder="optional" aria-label={`Mount ${row + 1} sub-folder`} {disabled} /></label>
    <span class="small muted" id={help}>Mounts only this folder of the volume. It must exist already: Docker does not create it.</span>
  </div>
{/if}
