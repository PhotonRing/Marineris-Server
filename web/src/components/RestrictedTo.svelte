<script>
  // That a route or OIDC client is Restricted, and to whom; flagged when its
  // Allow-list is empty.
  import { allowText } from '../lib/access.js';

  let { list } = $props();
  let names = $derived(allowText(list));
</script>

<span class="badge ok" title="Only the Users and Groups on its Allow-list, with two factors">Restricted</span>
{#if names}<span class="small">{names}</span>{:else}<span class="badge warn" title="Authelia refuses everyone until an Allow-list is set">empty Allow-list</span>{/if}
