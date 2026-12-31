<script>
  // Under a mount kept in memory: what it means, and its permissions.
  let { mount = $bindable(), name, attributes, helpId, disabled = false } = $props();
  let shown = $state(false);
  const modeHelp = $derived(`${helpId}-mode`);
  let described = $derived([attributes['aria-describedby'], modeHelp].filter(Boolean).join(' '));
</script>

<div class="mount-note small muted" id={helpId}>
  Erased when the container stops: keep nothing there that you need. What is stored there counts in the memory limit of the service.
</div>
<details class="mount-note small" open={shown || attributes['aria-invalid']} ontoggle={(e) => (shown = e.currentTarget.open)}>
  <summary>Advanced options {#if mount.mode}<span class="muted">permissions {mount.mode}</span>{/if}</summary>
  <div class="memory-mode">
    <label for={attributes.id}>Permissions</label>
    <input class="mono" {...attributes} aria-describedby={described} bind:value={mount.mode} inputmode="numeric" autocomplete="off" placeholder="1777" aria-label={`${name} permissions`} {disabled} />
    <span class="muted" id={modeHelp}>In octal. Empty, everyone in the container may write there (1777); 0700 keeps it to root.</span>
  </div>
</details>
