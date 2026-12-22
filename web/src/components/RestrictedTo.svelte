<script>
  // That a route or OIDC client is Restricted, and to whom; flagged when its
  // Allow-list is empty. empty: what the API says of it, for a client.
  import { allowText } from '../lib/access.js';

  let { list, empty } = $props();
  let names = $derived(allowText(list));
  let nobody = $derived(empty ?? !names);
</script>

<span class="badge ok" title="Only the Users and Groups on its Allow-list, with two factors">Restricted</span>
{#if !nobody}<span class="small">{names}</span>{:else}<span class="badge warn" title="Authelia refuses everyone until an Allow-list is set">empty Allow-list</span>{/if}
