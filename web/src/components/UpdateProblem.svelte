<script>
  // Why no stack can be updated (update_problem of the API); nothing when they can.
  import { isOldCompose } from '../lib/oldcompose.js';
  import OldComposeNotice from './OldComposeNotice.svelte';

  let { problem } = $props();
</script>

{#if isOldCompose(problem)}
  <OldComposeNotice>
    <strong>Update compose.yml to update your stacks.</strong> The one your server runs is older than this version of Marineris, which could
    not bring the previous image back if an update failed. Your stacks run as before; their updates need the new file:
  </OldComposeNotice>
{/if}
