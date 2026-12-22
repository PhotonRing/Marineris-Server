<script>
  // "Ban an address" in the Bans tab.
  import BanDialog from './BanDialog.svelte';

  let { onbanned = () => {} } = $props();
  let open = $state(false);
</script>

<div class="row end">
  <button class="primary" type="button" onclick={() => (open = true)}>Ban an address</button>
</div>

<BanDialog bind:open {onbanned} />
